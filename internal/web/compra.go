package web

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/guilo23/cobranca-api/internal/compra"
	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/venda"
	"github.com/guilo23/cobranca-api/internal/visao"
)

// telaLinks é o histórico de links de compra e de extras do evento.
type telaLinks struct {
	Links []compra.Link
	Base  string // endereço até /comprar/
	Agora time.Time
}

func rotaLinks(eventoID int64) string { return caminho(eventoID, "/links") }

func (s *Servidor) telaHistoricoDeLinks(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	links, err := s.compra.ListarLinks(r.Context(), e.ID)
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaHistoricoDeLinks(e, telaLinks{links, s.baseDosLinks(r), time.Now()}, s.lerRecados(r)))
}

// telaNovoLink gera links de compra. Com ?link=, mostra o link recém-gerado
// pronto para copiar, se ainda estiver aberto.
func (s *Servidor) telaNovoLink(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	var gerado *compra.Link
	if id, err := strconv.ParseInt(r.URL.Query().Get("link"), 10, 64); err == nil {
		l, err := s.compra.ObterLink(r.Context(), id)
		switch {
		case err == nil && l.EventoID == e.ID && l.Situacao(time.Now()) == "aberto":
			gerado = &l
		case err != nil && !errors.Is(err, compra.ErrNaoEncontrado):
			falha(w, r, err)
			return
		}
	}
	render(w, r, http.StatusOK, paginaNovoLink(e, gerado, s.baseDosLinks(r), s.lerRecados(r)))
}

// baseDosLinks usa URL_PUBLICA; sem ela (ambiente local), o próprio host.
func (s *Servidor) baseDosLinks(r *http.Request) string {
	if s.publica != "" {
		return s.publica + "/comprar/"
	}
	esquema := "http"
	if r.TLS != nil {
		esquema = "https"
	}
	return esquema + "://" + r.Host + "/comprar/"
}

func (s *Servidor) gerarLinkDeCompra(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	l, err := s.compra.GerarLink(r.Context(), id, r.PostFormValue("apelido"), r.PostFormValue("dias_iniciais") == "sim")
	destino := caminho(id, "/links/novo")
	if err == nil {
		destino += "?link=" + strconv.FormatInt(l.ID, 10)
	}
	s.voltar(w, r, destino, err, "Link de compra gerado. Copie e envie ao comprador.")
}

// gerarLinkDeExtras gera o link a partir da venda do pacote e leva ao quadro
// de links do evento, onde ele pode ser copiado.
func (s *Servidor) gerarLinkDeExtras(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	l, err := s.compra.GerarLinkDeExtras(r.Context(), id, r.PostFormValue("dias_iniciais") == "sim")
	switch {
	case errors.Is(err, compra.ErrNaoEncontrado):
		http.NotFound(w, r)
	case err != nil:
		s.voltar(w, r, destino(r, id, "/vendas"), err, "")
	default:
		s.voltar(w, r, rotaLinks(l.EventoID), nil, "Link de extras gerado. Copie e envie ao comprador.")
	}
}

func (s *Servidor) revogarLinkDeCompra(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	eventoID, err := s.compra.RevogarLink(r.Context(), id)
	if errors.Is(err, compra.ErrNaoEncontrado) {
		http.NotFound(w, r)
		return
	}
	s.voltar(w, r, rotaLinks(eventoID), err, "Link revogado.")
}

// telaDeCompra é o estado do formulário de compra.
type telaDeCompra struct {
	Token     string
	Evento    evento.Evento
	DiaMinimo int
	Extras    bool   // link de extras
	Comprador string // primeiro nome, no link de extras
	Form      compra.Formulario
	Erros     compra.Erros
}

func novaTelaDeCompra(token string, ab compra.Abertura, f compra.Formulario, erros compra.Erros) telaDeCompra {
	return telaDeCompra{Token: token, Evento: ab.Evento, DiaMinimo: ab.DiaMinimo, Extras: ab.Extras,
		Comprador: ab.Comprador, Form: f, Erros: erros}
}

func (s *Servidor) telaCompra(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := r.PathValue("token")
	ab, err := s.compra.Abrir(r.Context(), token)
	if s.respostaDoLink(w, r, err) {
		return
	}
	f := compra.Formulario{}
	if ab.Extras {
		f.Extras = "1"
	}
	render(w, r, http.StatusOK, paginaCompra(novaTelaDeCompra(token, ab, f, nil)))
}

// respostaDoLink trata os erros do link; devolve true se já respondeu.
func (s *Servidor) respostaDoLink(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, compra.ErrLinkUsado):
		render(w, r, http.StatusOK, paginaCompraJaRegistrada())
	case errors.Is(err, compra.ErrLinkInvalido):
		render(w, r, http.StatusNotFound, paginaCompraIndisponivel())
	default:
		falha(w, r, err)
	}
	return true
}

func (s *Servidor) enviarCompra(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := strings.ToLower(r.PathValue("token"))
	if !s.envios.permitir("ip:"+ipDoVisitante(r, s.proxy), "link:"+token) {
		w.Header().Set("Retry-After", "3600")
		render(w, r, http.StatusTooManyRequests, paginaMuitasTentativas())
		return
	}
	v := r.PostFormValue
	f := compra.Formulario{
		Nome: v("nome"), CPF: v("cpf"), Email: v("email"), Telefone: v("telefone"),
		QuerExtras: v("quer_extras") == "sim", Extras: v("extras"), Forma: compra.Forma(v("forma")),
		Parcelas: v("parcelas"), DiaPagamento: v("dia_pagamento"),
	}
	_, err := s.compra.Comprar(r.Context(), token, f)
	if erros, ok := errors.AsType[compra.Erros](err); ok {
		ab, err := s.compra.Abrir(r.Context(), token)
		if s.respostaDoLink(w, r, err) {
			return
		}
		render(w, r, http.StatusUnprocessableEntity, paginaCompra(novaTelaDeCompra(token, ab, f, erros)))
		return
	}
	if s.respostaDoLink(w, r, err) {
		return
	}
	render(w, r, http.StatusOK, paginaCompraRecebida())
}

// filtroDaURL lê os filtros da lista de vendas; valores estranhos são ignorados.
func filtroDaURL(r *http.Request) visao.Filtro {
	q := r.URL.Query()
	f := visao.Filtro{Busca: strings.TrimSpace(q.Get("busca"))}
	if id, err := strconv.ParseInt(q.Get("evento"), 10, 64); err == nil {
		f.EventoID = id
	}
	if st := venda.Status(q.Get("status")); slices.Contains(statusDaLista, st) {
		f.Status = st
	}
	switch q.Get("forma") {
	case visao.Cartao, visao.PixAVista, visao.PixParcelado:
		f.Forma = q.Get("forma")
	}
	return f
}

var statusDaLista = []venda.Status{venda.Pendente, venda.AguardandoTitulares, venda.AguardandoPagamento,
	venda.Parcelando, venda.Paga, venda.Inadimplente, venda.Rejeitada, venda.Expirada, venda.Cancelada}

func (s *Servidor) telaVendas(w http.ResponseWriter, r *http.Request) {
	f := filtroDaURL(r)
	vendas, err := s.visao.Vendas(r.Context(), f)
	if err != nil {
		falha(w, r, err)
		return
	}
	eventos, err := s.eventos.Listar(r.Context())
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaVendas(f, eventos, vendas, r.URL.RawQuery, s.lerRecados(r)))
}

// celulaSegura impede que um nome digitado no formulário público vire
// fórmula ao abrir o CSV numa planilha.
func celulaSegura(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func idOuVazio(id *int64) string {
	if id == nil {
		return ""
	}
	return strconv.FormatInt(*id, 10)
}

func valorCSV(centavos int64) string {
	return fmt.Sprintf("%d,%02d", centavos/100, centavos%100)
}

func (s *Servidor) exportarVendas(w http.ResponseWriter, r *http.Request) {
	vendas, err := s.visao.Vendas(r.Context(), filtroDaURL(r))
	if err != nil {
		falha(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="vendas.csv"`)
	// BOM e ponto e vírgula: o Excel em português abre direto, com acentos.
	fmt.Fprint(w, "\xef\xbb\xbf")
	c := csv.NewWriter(w)
	c.Comma = ';'
	c.Write([]string{"venda", "evento", "comprador", "cpf", "email", "telefone", "tipo", "venda_do_pacote",
		"ingressos", "extras", "total", "forma", "status", "pago", "em_aberto", "criada_em"})
	for _, v := range vendas {
		c.Write([]string{
			strconv.FormatInt(v.ID, 10), celulaSegura(v.Evento), celulaSegura(v.Comprador), v.CPF,
			celulaSegura(v.Email), celulaSegura(v.Telefone), v.Tipo.Texto(), idOuVazio(v.VendaPacoteID),
			strconv.Itoa(v.Quantidade), strconv.Itoa(v.Extras),
			valorCSV(v.TotalCentavos), v.Forma(), v.Status.Texto(), valorCSV(v.PagoCentavos),
			valorCSV(v.EmAbertoCentavos), quando(v.CriadoEm),
		})
	}
	c.Flush()
}

func (s *Servidor) telaAlertas(w http.ResponseWriter, r *http.Request) {
	resolvidos := r.URL.Query().Get("resolvidos") == "sim"
	alertas, err := s.visao.Alertas(r.Context(), resolvidos, 500)
	if err != nil {
		falha(w, r, err)
		return
	}
	fila, err := email.ConsultarSituacao(r.Context(), s.pool)
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaAlertas(alertas, resolvidos, fila, time.Now(), s.lerRecados(r)))
}
