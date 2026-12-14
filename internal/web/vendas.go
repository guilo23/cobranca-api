package web

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// recados são as mensagens que uma ação deixa para a próxima tela.
type recados struct {
	Aviso, Recusa, Link string
}

func (s *Servidor) lerRecados(r *http.Request) recados {
	ctx := r.Context()
	return recados{
		Aviso:  s.sessoes.PopString(ctx, chaveAviso),
		Recusa: s.sessoes.PopString(ctx, chaveRecusa),
		Link:   s.sessoes.PopString(ctx, chaveLink),
	}
}

// voltar trata o resultado de uma ação sobre a venda e redireciona.
func (s *Servidor) voltar(w http.ResponseWriter, r *http.Request, destino string, err error, aviso string) {
	if recusa, ok := errors.AsType[venda.Recusa](err); ok {
		s.sessoes.Put(r.Context(), chaveRecusa, recusa.Error())
	} else if err != nil {
		falha(w, r, err)
		return
	} else {
		s.sessoes.Put(r.Context(), chaveAviso, aviso)
	}
	http.Redirect(w, r, destino, http.StatusSeeOther)
}

// guardarLink mostra o link também no painel, só no ambiente local.
func (s *Servidor) guardarLink(r *http.Request, vendaID int64, link string) {
	if !s.links {
		return
	}
	slog.Info("link para o comprador", "venda", vendaID, "link", link)
	s.sessoes.Put(r.Context(), chaveLink, link)
}

// destino é para onde voltar depois de uma ação: a própria venda, se o botão
// estava no detalhe dela, ou a lista de onde ele foi apertado.
func destino(r *http.Request, vendaID int64, lista string) string {
	if r.PostFormValue("voltar") == "venda" {
		return rotaVenda(vendaID, "")
	}
	return lista
}

func vendaDaRota(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

func (s *Servidor) telaAprovacoes(w http.ResponseWriter, r *http.Request) {
	pendentes, err := s.vendas.Listar(r.Context(), venda.Pendente)
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaAprovacoes(pendentes, s.lerRecados(r)))
}

func (s *Servidor) aprovarVenda(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	token, err := s.vendas.Aprovar(r.Context(), id)
	if err == nil {
		s.guardarLink(r, id, "/formulario/"+token)
	}
	s.voltar(w, r, destino(r, id, "/aprovacoes"), err, "Venda aprovada. O e-mail com o formulário dos titulares está na fila de envio.")
}

func (s *Servidor) rejeitarVenda(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	err := s.vendas.Rejeitar(r.Context(), id, r.PostFormValue("motivo"))
	s.voltar(w, r, destino(r, id, "/aprovacoes"), err, "Venda rejeitada.")
}

func (s *Servidor) telaCobrancas(w http.ResponseWriter, r *http.Request) {
	semTitulares, err := s.vendas.Listar(r.Context(), venda.AguardandoTitulares)
	if err != nil {
		falha(w, r, err)
		return
	}
	semPagamento, err := s.vendas.Listar(r.Context(), venda.AguardandoPagamento)
	if err != nil {
		falha(w, r, err)
		return
	}
	bloqueadas, err := s.vendas.ListarBloqueadas(r.Context())
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaCobrancas(semTitulares, semPagamento, bloqueadas, s.lerRecados(r)))
}

func (s *Servidor) reenviarFormulario(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	token, err := s.vendas.ReenviarFormulario(r.Context(), id)
	if err == nil {
		s.guardarLink(r, id, "/formulario/"+token)
	}
	s.voltar(w, r, destino(r, id, "/cobrancas"), err, "Link novo gerado e na fila de envio. O anterior deixou de valer.")
}

func (s *Servidor) telaExpirar(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	v, err := s.vendas.Obter(r.Context(), id)
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaExpirar(v))
}

func (s *Servidor) expirarVenda(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	err := s.vendas.Expirar(r.Context(), id)
	if err == nil {
		// Se falhar, a consulta periódica tenta de novo.
		if e := s.cobranca.InativarCheckouts(r.Context()); e != nil {
			slog.Warn("inativar checkouts", "erro", e)
		}
	}
	s.voltar(w, r, rotaVenda(id, ""), err, "Venda expirada. As vagas foram liberadas.")
}

func (s *Servidor) telaCancelar(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	v, err := s.vendas.Obter(r.Context(), id)
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaCancelar(v))
}

func (s *Servidor) cancelarVenda(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	err := s.cobranca.Cancelar(r.Context(), id, r.PostFormValue("motivo"))
	if err == nil {
		// Se falhar, a consulta periódica tenta de novo.
		if e := s.cobranca.InativarCheckouts(r.Context()); e != nil {
			slog.Warn("inativar checkouts", "erro", e)
		}
	}
	s.voltar(w, r, rotaVenda(id, ""), err, "Venda cancelada. As vagas foram liberadas e o comprador será avisado por e-mail.")
}

func (s *Servidor) novoLinkPagamento(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	numero, err := strconv.Atoi(r.PostFormValue("parcela"))
	if err != nil { // a lista de cobranças só tem vendas à espera da 1ª
		numero = 1
	}
	token, err := s.cobranca.NovoLink(r.Context(), id, numero)
	if err == nil {
		s.guardarLink(r, id, "/pagar/"+token)
	}
	s.voltar(w, r, destino(r, id, "/cobrancas"), err, "Link de pagamento novo gerado e na fila de envio. O anterior deixou de valer.")
}

func (s *Servidor) liberarEntrada(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	s.voltar(w, r, destino(r, id, "/cobrancas"), s.cobranca.LiberarEntrada(r.Context(), id), "Entrada liberada.")
}

// telaTitulares é o estado da tela do formulário do comprador.
type telaTitulares struct {
	Form    aprovacao.Formulario
	Valores []aprovacao.Titular
	Erros   aprovacao.Erros
}

func (t telaTitulares) valor(i int) aprovacao.Titular {
	if i < len(t.Valores) {
		return t.Valores[i]
	}
	return aprovacao.Titular{}
}

func (s *Servidor) telaFormulario(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	f, err := s.vendas.AbrirFormulario(r.Context(), r.PathValue("token"))
	if errors.Is(err, aprovacao.ErrLinkInvalido) {
		render(w, r, http.StatusNotFound, paginaLinkInvalido())
		return
	}
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaFormulario(r.PathValue("token"), telaTitulares{Form: f}))
}

func (s *Servidor) enviarFormulario(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := r.PathValue("token")
	if err := r.ParseForm(); err != nil {
		http.Error(w, "formulário inválido", http.StatusBadRequest)
		return
	}
	nomes, cpfs := r.PostForm["nome"], r.PostForm["cpf"]
	titulares := make([]aprovacao.Titular, max(len(nomes), len(cpfs)))
	for i := range titulares {
		if i < len(nomes) {
			titulares[i].Nome = nomes[i]
		}
		if i < len(cpfs) {
			titulares[i].CPF = cpfs[i]
		}
	}
	link, err := s.vendas.EnviarTitulares(r.Context(), token, titulares)
	if erros, ok := errors.AsType[aprovacao.Erros](err); ok {
		var f aprovacao.Formulario
		if f, err = s.vendas.AbrirFormulario(r.Context(), token); err == nil {
			render(w, r, http.StatusUnprocessableEntity, paginaFormulario(token, telaTitulares{f, titulares, erros}))
			return
		}
	}
	if errors.Is(err, aprovacao.ErrLinkInvalido) {
		render(w, r, http.StatusNotFound, paginaLinkInvalido())
		return
	}
	if err != nil {
		falha(w, r, err)
		return
	}
	if s.links {
		slog.Info("link de pagamento", "link", "/pagar/"+link)
	} else {
		link = ""
	}
	render(w, r, http.StatusOK, paginaTitularesRecebidos(link))
}
