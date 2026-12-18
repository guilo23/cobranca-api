package web

import (
	"net/http"
	"time"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
	"github.com/guilo23/cobranca-api/internal/auth"
	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/visao"
)

// telaDaVenda é o estado do detalhe de uma venda.
type telaDaVenda struct {
	Venda     aprovacao.Resumo
	Titulares []ingresso.Linha
	Detalhe   visao.Detalhe
	Agora     time.Time
}

// telaVenda reúne a venda inteira num só lugar, com as ações que valem agora.
func (s *Servidor) telaVenda(w http.ResponseWriter, r *http.Request) {
	id, ok := vendaDaRota(w, r)
	if !ok {
		return
	}
	t := telaDaVenda{Agora: time.Now()}
	var err error
	if t.Venda, err = s.vendas.Obter(r.Context(), id); err != nil {
		falha(w, r, err)
		return
	}
	if t.Titulares, err = s.ingressos.Listar(r.Context(), id); err != nil {
		falha(w, r, err)
		return
	}
	if t.Detalhe, err = s.visao.Detalhar(r.Context(), id); err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaVenda(t, s.lerRecados(r)))
}

// alertasNoInicio são quantos alertas recentes a visão geral mostra, só em aberto.
const alertasNoInicio = 5

// telaGeral é o estado da visão geral.
type telaGeral struct {
	Pendencias visao.Pendencias
	Eventos    []visao.Resumo
	Alertas    []visao.Alerta
	Fila       email.Situacao
	Agora      time.Time
	Recebido   periodo
}

// telaInicial é a visão geral do admin; a portaria vai para o leitor.
func (s *Servidor) telaInicial(w http.ResponseWriter, r *http.Request) {
	if us := usuarioDe(r); us.Papel != auth.Admin {
		http.Redirect(w, r, inicio(us.Papel), http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	t := telaGeral{Agora: time.Now()}
	var err error
	if t.Pendencias, err = s.visao.ContarPendencias(ctx, t.Agora); err != nil {
		falha(w, r, err)
		return
	}
	if t.Eventos, err = s.visao.ProximosEventos(ctx, t.Agora); err != nil {
		falha(w, r, err)
		return
	}
	if t.Alertas, err = s.visao.Alertas(ctx, false, alertasNoInicio); err != nil {
		falha(w, r, err)
		return
	}
	if t.Fila, err = email.ConsultarSituacao(ctx, s.pool); err != nil {
		falha(w, r, err)
		return
	}
	t.Recebido = lerPeriodo(r, t.Agora)
	t.Recebido.Acao = "/"
	if err = t.Recebido.carregar(ctx, s.visao, 0); err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaGeral(t))
}

func (s *Servidor) telaInadimplentes(w http.ResponseWriter, r *http.Request) {
	lista, err := s.visao.Inadimplentes(r.Context(), time.Now())
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaInadimplentes(lista))
}
