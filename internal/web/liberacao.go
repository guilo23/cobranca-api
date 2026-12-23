package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/guilo23/cobranca-api/internal/compra"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/visao"
)

// podeLiberar diz se a página do evento leva à liberação dos extras: quando
// ela é possível agora ou já está programada, para mudar ou cancelar.
func podeLiberar(e evento.Evento, r visao.Resumo) bool {
	return e.LiberarExtrasDias != nil || compra.ImpedimentoDaLiberacao(e, r.Livres(), time.Now()) == ""
}

// telaDaLiberacao é o que a confirmação mostra antes de liberar.
type telaDaLiberacao struct {
	Vagas       int
	Compradores int    // quantos recebem o e-mail
	Impedimento string // por que não dá para liberar agora; vazio se dá
}

func (s *Servidor) telaLiberarExtras(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	resumo, err := s.visao.ResumirEvento(r.Context(), e.ID)
	if err != nil {
		falha(w, r, err)
		return
	}
	n, err := s.compra.CompradoresDaLiberacao(r.Context(), e.ID)
	if err != nil {
		falha(w, r, err)
		return
	}
	t := telaDaLiberacao{resumo.Livres(), n, compra.ImpedimentoDaLiberacao(e, resumo.Livres(), time.Now())}
	render(w, r, http.StatusOK, paginaLiberarExtras(e, t, s.lerRecados(r)))
}

func (s *Servidor) liberarExtras(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	n, err := s.compra.LiberarExtras(r.Context(), e.ID)
	aviso := "Extras liberados. Nenhum e-mail foi enviado: ainda não há comprador com o 1º pagamento feito."
	if n > 0 {
		aviso = "Extras liberados. Na fila de envio: " + emailsTexto(n) + " com o link de extras."
	}
	s.voltar(w, r, caminho(e.ID, ""), err, aviso)
}

func (s *Servidor) programarLiberacao(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	// Texto que não é número vira 0, que o serviço recusa com a explicação.
	dias, _ := strconv.Atoi(strings.TrimSpace(r.PostFormValue("dias")))
	if err := s.compra.ProgramarLiberacao(r.Context(), e.ID, dias); err != nil {
		s.voltar(w, r, caminho(e.ID, "/extras"), err, "")
		return
	}
	s.voltar(w, r, caminho(e.ID, ""), nil, "Liberação dos extras programada.")
}

func (s *Servidor) cancelarLiberacao(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	s.voltar(w, r, caminho(e.ID, ""), s.compra.CancelarLiberacao(r.Context(), e.ID), "Programação cancelada. O limite de extras continua valendo.")
}

func emailsTexto(n int) string {
	if n == 1 {
		return "1 e-mail"
	}
	return strconv.Itoa(n) + " e-mails"
}

func vagasTexto(n int) string {
	if n == 1 {
		return "1 vaga"
	}
	return strconv.Itoa(n) + " vagas"
}

func diasDaProgramacao(e evento.Evento) string {
	if e.LiberarExtrasDias == nil {
		return ""
	}
	return strconv.Itoa(*e.LiberarExtrasDias)
}
