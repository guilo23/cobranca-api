package web

import (
	"errors"
	"net/http"
	"time"

	"github.com/guilo23/cobranca-api/internal/alerta"
	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/venda"
	"github.com/guilo23/cobranca-api/internal/visao"
)

func (s *Servidor) telaCorrigirEmail(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	v, err := s.vendas.Obter(r.Context(), id)
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaCorrigirEmail(v, v.Email, ""))
}

func (s *Servidor) corrigirEmail(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	novo := r.PostFormValue("email")
	n, err := s.vendas.CorrigirEmail(r.Context(), id, novo)
	if recusa, ok := errors.AsType[venda.Recusa](err); ok {
		v, err := s.vendas.Obter(r.Context(), id)
		if err != nil {
			falha(w, r, err)
			return
		}
		render(w, r, http.StatusUnprocessableEntity, paginaCorrigirEmail(v, novo, recusa.Error()))
		return
	}
	aviso := "E-mail corrigido. Os links e os QRs não usados que já tinham saído deixaram de valer; os novos estão na fila de envio."
	if n == 0 {
		aviso = "E-mail corrigido. Nada foi enviado: não há link aberto nem ingresso por usar."
	}
	s.voltar(w, r, rotaVenda(id, ""), err, aviso)
}

// pagamentoDaRota carrega o pagamento do {id} e a venda dele.
func (s *Servidor) pagamentoDaRota(w http.ResponseWriter, r *http.Request) (vendaID int64, p visao.Pagamento, ok bool) {
	id, ok := vendaDaRota(w, r) // o {id} aqui é o do pagamento
	if !ok {
		return 0, p, false
	}
	vendaID, p, err := s.visao.PagamentoDaVenda(r.Context(), id)
	if err != nil {
		falha(w, r, err)
		return 0, p, false
	}
	return vendaID, p, true
}

func (s *Servidor) telaReembolso(w http.ResponseWriter, r *http.Request) {
	vendaID, p, ok := s.pagamentoDaRota(w, r)
	if !ok {
		return
	}
	f := cobranca.Reembolso{Valor: valorCSV(p.ValorCentavos - p.ReembolsadoCentavos),
		Data: encargos.Data(time.Now()).Format(time.DateOnly)}
	render(w, r, http.StatusOK, paginaReembolso(vendaID, p, f, nil))
}

func (s *Servidor) registrarReembolso(w http.ResponseWriter, r *http.Request) {
	vendaID, p, ok := s.pagamentoDaRota(w, r)
	if !ok {
		return
	}
	f := cobranca.Reembolso{Valor: r.PostFormValue("valor"), Data: r.PostFormValue("data"), Motivo: r.PostFormValue("motivo")}
	_, err := s.cobranca.RegistrarReembolso(r.Context(), p.ID, f, usuarioDe(r).ID)
	if erros, ok := errors.AsType[cobranca.Erros](err); ok {
		render(w, r, http.StatusUnprocessableEntity, paginaReembolso(vendaID, p, f, erros))
		return
	}
	s.voltar(w, r, rotaVenda(vendaID, ""), err, "Reembolso registrado.")
}

func (s *Servidor) telaAceitar(w http.ResponseWriter, r *http.Request) {
	vendaID, p, ok := s.pagamentoDaRota(w, r)
	if !ok {
		return
	}
	render(w, r, http.StatusOK, paginaAceitar(vendaID, p))
}

func (s *Servidor) aceitarPagamento(w http.ResponseWriter, r *http.Request) {
	vendaID, p, ok := s.pagamentoDaRota(w, r)
	if !ok {
		return
	}
	_, err := s.cobranca.Aceitar(r.Context(), p.ID, usuarioDe(r).ID)
	s.voltar(w, r, rotaVenda(vendaID, ""), err, "Parcela quitada com este pagamento.")
}

func (s *Servidor) resolverAlerta(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r) // o {id} aqui é o do alerta
	if !ok {
		return
	}
	vendaID, err := alerta.Resolver(r.Context(), s.pool, id, usuarioDe(r).ID, time.Now())
	para := "/alertas"
	if vendaID != nil {
		para = destino(r, *vendaID, para)
	}
	s.voltar(w, r, para, err, "Alerta resolvido.")
}
