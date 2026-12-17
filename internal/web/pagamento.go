package web

import (
	"errors"
	"io"
	"log/slog"
	"net/http"

	"rsc.io/qr"

	"github.com/guilo23/cobranca-api/internal/cobranca"
)

func (s *Servidor) telaPagar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := r.PathValue("token")
	d, err := s.cobranca.Pagar(r.Context(), token)
	switch {
	case errors.Is(err, cobranca.ErrLinkInvalido):
		render(w, r, http.StatusNotFound, paginaPagamentoInvalido())
	case errors.Is(err, cobranca.ErrIndisponivel):
		render(w, r, http.StatusServiceUnavailable, paginaPagamentoIndisponivel())
	case errors.Is(err, cobranca.ErrRecusado):
		// O motivo vai para o alerta do painel, não para o comprador.
		render(w, r, http.StatusBadGateway, paginaPagamentoRecusado())
	case err != nil:
		slog.Error("link de pagamento", "erro", err)
		render(w, r, http.StatusBadGateway, paginaPagamentoIndisponivel())
	case d.Quitada:
		render(w, r, http.StatusOK, paginaParcelaQuitada(d))
	case d.URLCheckout != "":
		http.Redirect(w, r, d.URLCheckout, http.StatusSeeOther)
	default:
		render(w, r, http.StatusOK, paginaPix(token, d))
	}
}

func (s *Servidor) imagemQR(w http.ResponseWriter, r *http.Request) {
	texto, err := s.cobranca.QRTexto(r.Context(), r.PathValue("token"))
	if errors.Is(err, cobranca.ErrLinkInvalido) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		falha(w, r, err)
		return
	}
	code, err := qr.Encode(texto, qr.M)
	if err != nil {
		falha(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(code.PNG())
}

// webhookPagBank responde 2xx só quando o aviso foi tratado; nos demais
// casos o PagBank tenta de novo.
func (s *Servidor) webhookPagBank(w http.ResponseWriter, r *http.Request) {
	corpo, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "corpo grande demais", http.StatusRequestEntityTooLarge)
		return
	}
	err = s.cobranca.ReceberWebhook(r.Context(), corpo)
	switch {
	case errors.Is(err, cobranca.ErrPedidoDesconhecido):
		slog.Warn("webhook do PagBank", "erro", err)
		http.Error(w, "pedido desconhecido", http.StatusBadRequest)
	case errors.Is(err, cobranca.ErrCorpo):
		http.Error(w, "corpo inválido", http.StatusBadRequest)
	case errors.Is(err, cobranca.ErrIndisponivel):
		http.Error(w, "pagamento desligado", http.StatusServiceUnavailable)
	case err != nil:
		slog.Error("webhook do PagBank", "erro", err)
		http.Error(w, "erro ao processar", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
