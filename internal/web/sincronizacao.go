package web

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/guilo23/cobranca-api/internal/sincronizacao"
)

// gatilho atende o Apps Script. O corpo só diz qual planilha mudou; os dados
// são sempre relidos pela API.
func (s *Servidor) gatilho(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || s.token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) != 1 {
		http.Error(w, "não autorizado", http.StatusUnauthorized)
		return
	}
	var corpo struct {
		PlanilhaID string `json:"planilha_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&corpo); err != nil || corpo.PlanilhaID == "" {
		http.Error(w, "informe planilha_id", http.StatusBadRequest)
		return
	}
	if s.sinc == nil {
		http.Error(w, "sincronização desligada", http.StatusServiceUnavailable)
		return
	}
	resumo, err := s.sinc.SincronizarPlanilha(r.Context(), corpo.PlanilhaID)
	switch {
	case errors.Is(err, sincronizacao.ErrNaoSincroniza):
		http.Error(w, err.Error(), http.StatusNotFound)
	case err != nil:
		http.Error(w, "a sincronização falhou; veja o painel", http.StatusBadGateway)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resumo)
	}
}

func (s *Servidor) telaSincronizacao(w http.ResponseWriter, r *http.Request) {
	situacoes, err := sincronizacao.Painel(r.Context(), s.pool)
	if err != nil {
		falha(w, r, err)
		return
	}
	aviso := s.sessoes.PopString(r.Context(), chaveAviso)
	render(w, r, http.StatusOK, paginaSincronizacao(situacoes, s.sinc != nil, aviso))
}

func (s *Servidor) sincronizarAgora(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || s.sinc == nil {
		http.NotFound(w, r)
		return
	}
	_, err = s.sinc.SincronizarEvento(r.Context(), id, sincronizacao.Manual)
	if errors.Is(err, sincronizacao.ErrNaoSincroniza) {
		http.NotFound(w, r)
		return
	}
	// A falha já fica registrada e aparece na tela.
	aviso := "Sincronização concluída."
	if err != nil {
		aviso = "A sincronização falhou. Veja o motivo no evento."
	}
	s.sessoes.Put(r.Context(), chaveAviso, aviso)
	http.Redirect(w, r, "/sincronizacao", http.StatusSeeOther)
}
