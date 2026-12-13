package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/guilo23/cobranca-api/internal/auth"
	"github.com/guilo23/cobranca-api/internal/cpf"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/ingresso/pdf"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// telaPortaria escolhe o evento; com um só, abre o leitor direto.
func (s *Servidor) telaPortaria(w http.ResponseWriter, r *http.Request) {
	eventos, err := s.ingressos.EventosDaPortaria(r.Context())
	if err != nil {
		falha(w, r, err)
		return
	}
	if len(eventos) == 1 {
		http.Redirect(w, r, rotaPortaria(eventos[0].ID, ""), http.StatusSeeOther)
		return
	}
	render(w, r, http.StatusOK, paginaPortaria(eventos, ehAdmin(r)))
}

func ehAdmin(r *http.Request) bool { return usuarioDe(r).Papel == auth.Admin }

func rotaPortaria(eventoID int64, sufixo string) string {
	return "/portaria/" + strconv.FormatInt(eventoID, 10) + sufixo
}

// eventoDaPortaria carrega o evento do {id}; responde 404 se ele não aceita check-in.
func (s *Servidor) eventoDaPortaria(w http.ResponseWriter, r *http.Request) (e ingresso.EventoDaPortaria, ok bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return e, false
	}
	if e, err = s.ingressos.EventoDaPortaria(r.Context(), id); err != nil {
		falha(w, r, err)
		return e, false
	}
	return e, true
}

func (s *Servidor) telaLeitor(w http.ResponseWriter, r *http.Request) {
	if e, ok := s.eventoDaPortaria(w, r); ok {
		render(w, r, http.StatusOK, paginaLeitor(e, ehAdmin(r), nil))
	}
}

// consultarEntrada procura pelo QR ou pelo CPF, sem registrar nada. É POST
// para o token e o CPF não ficarem no endereço nem nos logs.
func (s *Servidor) consultarEntrada(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaPortaria(w, r)
	if !ok {
		return
	}
	resp := resposta{Via: ingresso.PorQR}
	var err error
	if doc := r.PostFormValue("cpf"); r.PostForm.Has("cpf") {
		resp.Via = ingresso.PorCPF
		if !cpf.Valido(cpf.Limpar(doc)) {
			resp.CPFErrado = true
			render(w, r, http.StatusUnprocessableEntity, paginaLeitor(e, ehAdmin(r), &resp))
			return
		}
		resp.Entrada, err = s.ingressos.ConsultarCPF(r.Context(), e.ID, doc)
	} else {
		resp.Entrada, err = s.ingressos.ConsultarQR(r.Context(), e.ID, r.PostFormValue("token"))
	}
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaLeitor(e, ehAdmin(r), &resp))
}

// registrarEntrada faz o check-in. Recarregar a página mostra "já usado", sem
// registrar de novo.
func (s *Servidor) registrarEntrada(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaPortaria(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PostFormValue("ingresso"), 10, 64)
	via := ingresso.Via(r.PostFormValue("via"))
	if err != nil || (via != ingresso.PorQR && via != ingresso.PorCPF) {
		http.Error(w, "Pedido inválido.", http.StatusBadRequest)
		return
	}
	resp := resposta{Via: via}
	resp.Entrada, err = s.ingressos.RegistrarEntrada(r.Context(), e.ID, id, usuarioDe(r).ID, via)
	if err != nil {
		falha(w, r, err)
		return
	}
	resp.Registrada = resp.Entrada.Situacao == ingresso.Liberado && resp.Entrada.NoPeriodo
	render(w, r, http.StatusOK, paginaLeitor(e, ehAdmin(r), &resp))
}

// baixarListaDaPortaria entrega a lista para imprimir, para o caso de faltar internet.
func (s *Servidor) baixarListaDaPortaria(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	linhas, err := s.ingressos.ListaDaPortaria(r.Context(), e.ID)
	if err != nil {
		falha(w, r, err)
		return
	}
	l := pdf.Lista{Evento: e.Nome, Local: e.Local, Data: e.Data, GeradaEm: time.Now()}
	for _, li := range linhas {
		obs := ""
		switch li.Situacao {
		case ingresso.Bloqueado:
			obs = "Entrada bloqueada"
		case ingresso.Usado:
			obs = "Já entrou"
		}
		l.Linhas = append(l.Linhas, pdf.LinhaDaLista{Nome: li.Nome, CPF: li.CPF, Obs: obs})
	}
	arquivo, err := pdf.MontarLista(l)
	if err != nil {
		falha(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="lista-da-portaria-%d.pdf"`, e.ID))
	_, _ = w.Write(arquivo)
}

// checkInDaRota carrega o check-in do ingresso {id}; responde 404 se não houver.
func (s *Servidor) checkInDaRota(w http.ResponseWriter, r *http.Request) (c ingresso.CheckIn, ok bool) {
	id, ok := vendaDaRota(w, r) // o {id} aqui é o do ingresso
	if !ok {
		return c, false
	}
	c, err := s.ingressos.ObterCheckIn(r.Context(), id)
	if err != nil {
		falha(w, r, err)
		return c, false
	}
	return c, true
}

func (s *Servidor) telaDesfazerEntrada(w http.ResponseWriter, r *http.Request) {
	if c, ok := s.checkInDaRota(w, r); ok {
		render(w, r, http.StatusOK, paginaDesfazerEntrada(c, "", ""))
	}
}

func (s *Servidor) desfazerEntrada(w http.ResponseWriter, r *http.Request) {
	c, ok := s.checkInDaRota(w, r)
	if !ok {
		return
	}
	motivo := r.PostFormValue("motivo")
	err := s.ingressos.DesfazerEntrada(r.Context(), c.IngressoID, usuarioDe(r).ID, motivo)
	if recusa, ok := errors.AsType[venda.Recusa](err); ok {
		render(w, r, http.StatusUnprocessableEntity, paginaDesfazerEntrada(c, motivo, recusa.Error()))
		return
	}
	s.voltar(w, r, rotaVenda(c.VendaID, "/ingressos"), err, "Check-in desfeito. O mesmo QR volta a valer uma entrada.")
}
