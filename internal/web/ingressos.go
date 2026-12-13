package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/ingresso/pdf"
)

// telaIngressos lista os titulares da venda e os ingressos deles.
func (s *Servidor) telaIngressos(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	v, err := s.vendas.Obter(r.Context(), id)
	if err != nil {
		falha(w, r, err)
		return
	}
	linhas, err := s.ingressos.Listar(r.Context(), id)
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaIngressos(v, linhas, s.lerRecados(r)))
}

func (s *Servidor) reenviarIngressos(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	n, err := s.ingressos.Reenviar(r.Context(), id)
	s.voltar(w, r, rotaVenda(id, "/ingressos"), err, naFilaDeEnvio(n))
}

// reenviarDesatualizados reenvia os PDFs com a data ou o local antigos.
func (s *Servidor) reenviarDesatualizados(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	n, err := s.ingressos.ReenviarDesatualizados(r.Context(), e.ID)
	s.voltar(w, r, caminho(e.ID, ""), err, naFilaDeEnvio(n))
}

func naFilaDeEnvio(n int) string {
	if n == 1 {
		return "1 ingresso na fila de envio. O QR continua o mesmo."
	}
	return fmt.Sprintf("%d ingressos na fila de envio. Os QRs continuam os mesmos.", n)
}

// baixarIngresso entrega o PDF com os dados atuais.
func (s *Servidor) baixarIngresso(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r) // o {id} aqui é o do ingresso
	if !ok {
		return
	}
	d, err := pdf.Ler(r.Context(), s.pool, id)
	if errors.Is(err, pdf.ErrInvalido) {
		http.NotFound(w, r)
		return
	}
	var arquivo []byte
	if err == nil {
		arquivo, err = pdf.Montar(d)
	}
	if err != nil {
		falha(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="ingresso-%d.pdf"`, id))
	_, _ = w.Write(arquivo)
}

// titularDaRota carrega o titular da URL; responde 404 se não existir.
func (s *Servidor) titularDaRota(w http.ResponseWriter, r *http.Request) (vendaID int64, t ingresso.Titular, ok bool) {
	vendaID, ok = vendaDaRota(w, r)
	if !ok {
		return 0, t, false
	}
	id, err := strconv.ParseInt(r.PathValue("titular"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return 0, t, false
	}
	t, err = s.ingressos.ObterTitular(r.Context(), vendaID, id)
	if err != nil {
		falha(w, r, err)
		return 0, t, false
	}
	return vendaID, t, true
}

func (s *Servidor) telaCorrigirTitular(w http.ResponseWriter, r *http.Request) {
	vendaID, t, ok := s.titularDaRota(w, r)
	if !ok {
		return
	}
	render(w, r, http.StatusOK, paginaCorrigirTitular(vendaID, t, t.Nome, cpfBR(t.CPF), nil))
}

func (s *Servidor) corrigirTitular(w http.ResponseWriter, r *http.Request) {
	vendaID, t, ok := s.titularDaRota(w, r)
	if !ok {
		return
	}
	nome, doc := r.PostFormValue("nome"), r.PostFormValue("cpf")
	if t.Comprador { // o campo nem aparece
		doc = t.CPF
	}
	err := s.ingressos.CorrigirTitular(r.Context(), vendaID, t.ID, nome, doc)
	if erros, ok := errors.AsType[ingresso.Erros](err); ok {
		render(w, r, http.StatusUnprocessableEntity, paginaCorrigirTitular(vendaID, t, nome, doc, erros))
		return
	}
	s.voltar(w, r, rotaVenda(vendaID, "/ingressos"), err,
		"Titular corrigido. Se o ingresso já tinha sido emitido, o QR antigo deixou de valer e o PDF novo está na fila de envio.")
}
