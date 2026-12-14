package visao

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/evento"
)

// Resumo é a ocupação e o dinheiro de um evento. Os ingressos contam só as
// vendas ativas, pelo status da venda.
type Resumo struct {
	EventoID   int64
	Nome       string
	Data       *time.Time
	Local      string
	Capacidade int // 0 no rascunho sem capacidade

	Pendentes     int
	Aguardando    int // titulares ou 1º pagamento
	Parcelando    int
	Inadimplentes int
	Pagos         int

	// Recebido sem os juros do cartão e sem o devolvido. Inclui o que ficou de
	// vendas encerradas.
	RecebidoCentavos int64
	// Parcelas abertas de vendas aprovadas e ativas, pelo valor nominal.
	AReceberCentavos int64
	// Total das vendas ainda sem aprovação.
	PendenteCentavos int64
}

// Ocupados são os ingressos que contam na capacidade.
func (r Resumo) Ocupados() int {
	return r.Pendentes + r.Aguardando + r.Parcelando + r.Inadimplentes + r.Pagos
}

// Livres são as vagas que ainda cabem.
func (r Resumo) Livres() int { return max(r.Capacidade-r.Ocupados(), 0) }

const consultaResumo = `SELECT e.id, e.nome, e.data, e.local, coalesce(e.capacidade, 0),
	v.pendentes, v.aguardando, v.parcelando, v.inadimplentes, v.pagos,
	d.recebido, v.aprovadas - q.quitado, v.sem_aprovacao
	FROM eventos e
	CROSS JOIN LATERAL (SELECT
		coalesce(sum(quantidade) FILTER (WHERE status = 'pendente'), 0) AS pendentes,
		coalesce(sum(quantidade) FILTER (WHERE status IN ('aguardando_titulares', 'aguardando_pagamento')), 0) AS aguardando,
		coalesce(sum(quantidade) FILTER (WHERE status = 'parcelando'), 0) AS parcelando,
		coalesce(sum(quantidade) FILTER (WHERE status = 'inadimplente'), 0) AS inadimplentes,
		coalesce(sum(quantidade) FILTER (WHERE status = 'paga'), 0) AS pagos,
		coalesce(sum(valor_total_centavos) FILTER (WHERE status IN ('aguardando_titulares', 'aguardando_pagamento',
			'parcelando', 'inadimplente', 'paga')), 0)::bigint AS aprovadas,
		coalesce(sum(valor_total_centavos) FILTER (WHERE status = 'pendente'), 0)::bigint AS sem_aprovacao
		FROM vendas WHERE evento_id = e.id) v
	CROSS JOIN LATERAL (SELECT coalesce(sum(p.valor_centavos), 0)::bigint AS quitado
		FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id JOIN vendas w ON w.id = c.venda_id
		WHERE w.evento_id = e.id AND p.quitada_em IS NOT NULL
			AND w.status NOT IN ('rejeitada', 'expirada', 'cancelada')) q
	CROSS JOIN LATERAL (SELECT coalesce(sum(` + recebido + `), 0)::bigint AS recebido
		FROM pagamentos pg JOIN parcelas p ON p.id = pg.parcela_id JOIN cobrancas c ON c.id = p.cobranca_id
		JOIN vendas w ON w.id = c.venda_id WHERE w.evento_id = e.id) d `

// ResumirEvento devolve o resumo de um evento.
func (s *Servico) ResumirEvento(ctx context.Context, eventoID int64) (Resumo, error) {
	r, err := listar[Resumo](ctx, s, "resumir evento", consultaResumo+"WHERE e.id = $1", eventoID)
	if err != nil {
		return Resumo{}, err
	}
	if len(r) == 0 {
		return Resumo{}, evento.ErrNaoEncontrado
	}
	return r[0], nil
}

// aindaProximo mantém na visão geral o evento que começou há pouco.
const aindaProximo = 24 * time.Hour

// ProximosEventos resume os eventos publicados por vir, e os que começaram há
// menos de um dia, do mais próximo ao mais distante.
func (s *Servico) ProximosEventos(ctx context.Context, agora time.Time) ([]Resumo, error) {
	return listar[Resumo](ctx, s, "próximos eventos",
		consultaResumo+"WHERE e.status = 'publicado' AND e.data > $1 ORDER BY e.data, e.id", agora.Add(-aindaProximo))
}

// Pendencias conta o que espera uma ação do admin.
type Pendencias struct {
	Aprovacoes          int
	AguardandoTitulares int
	AguardandoPagamento int
	Inadimplentes       int
	Bloqueadas          int // entrada bloqueada por devolução
	Alertas             int // ainda não resolvidos
}

// ContarPendencias conta as vendas à espera de cada coisa, em todos os eventos.
func (s *Servico) ContarPendencias(ctx context.Context, agora time.Time) (p Pendencias, err error) {
	err = s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE v.status = 'pendente'),
		count(*) FILTER (WHERE v.status = 'aguardando_titulares'),
		count(*) FILTER (WHERE v.status = 'aguardando_pagamento'),
		count(*) FILTER (WHERE `+comAtraso+`),
		count(*) FILTER (WHERE v.entrada_bloqueada_em IS NOT NULL
			AND v.status NOT IN ('rejeitada', 'expirada', 'cancelada')),
		(SELECT count(*) FROM alertas WHERE resolvido_em IS NULL)
		FROM vendas v`, encargos.Data(agora)).Scan(&p.Aprovacoes, &p.AguardandoTitulares, &p.AguardandoPagamento,
		&p.Inadimplentes, &p.Bloqueadas, &p.Alertas)
	if err != nil {
		err = fmt.Errorf("contar pendências: %w", err)
	}
	return p, err
}

// comAtraso é a condição de inadimplência da venda v no dia $1, calculada na
// hora, como na portaria: não espera o agendador mudar o status.
const comAtraso = `v.status IN ('parcelando', 'inadimplente') AND EXISTS (
	SELECT 1 FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
	WHERE c.venda_id = v.id AND p.quitada_em IS NULL AND p.vencimento < $1)`

// Inadimplente é uma venda com parcela em atraso.
type Inadimplente struct {
	VendaID, EventoID int64
	Evento            string
	Comprador         string
	Email, Telefone   string
	// Da mais antiga em atraso.
	Numero     int
	Vencimento time.Time
	Dias       int
	// Quantas em atraso e quanto custa pagar todas hoje, com multa e juros.
	Parcelas        int
	DevidoCentavos  int64
	CancelaEm       time.Time
	nominalCentavos int64
}

// EncargosCentavos é a parte de multa e juros do valor devido.
func (i Inadimplente) EncargosCentavos() int64 { return i.DevidoCentavos - i.nominalCentavos }

// Inadimplentes lista as vendas com parcela em atraso, da mais atrasada para a
// menos.
func (s *Servico) Inadimplentes(ctx context.Context, agora time.Time) ([]Inadimplente, error) {
	linhas, err := s.pool.Query(ctx, `SELECT v.id, v.evento_id, e.nome, v.nome, v.email, v.telefone,
		p.numero, p.vencimento, p.valor_centavos, c.multa_bp, c.juros_mes_bp, c.dias_no_mes
		FROM vendas v JOIN eventos e ON e.id = v.evento_id JOIN cobrancas c ON c.venda_id = v.id
		JOIN parcelas p ON p.cobranca_id = c.id
		WHERE v.status IN ('parcelando', 'inadimplente') AND p.quitada_em IS NULL AND p.vencimento < $1
		ORDER BY v.id, p.vencimento, p.numero`, encargos.Data(agora))
	if err != nil {
		return nil, fmt.Errorf("listar inadimplentes: %w", err)
	}
	defer linhas.Close()
	var lista []Inadimplente
	for linhas.Next() {
		var i Inadimplente
		var r encargos.Regra
		if err := linhas.Scan(&i.VendaID, &i.EventoID, &i.Evento, &i.Comprador, &i.Email, &i.Telefone,
			&i.Numero, &i.Vencimento, &i.nominalCentavos, &r.MultaBP, &r.JurosMesBP, &r.DiasNoMes); err != nil {
			return nil, fmt.Errorf("listar inadimplentes: %w", err)
		}
		p := encargos.Parcela{ValorCentavos: i.nominalCentavos, Vencimento: &i.Vencimento}
		devido := encargos.ValorDoDia(p, r, agora)
		if n := len(lista); n > 0 && lista[n-1].VendaID == i.VendaID {
			u := &lista[n-1]
			u.Parcelas++
			u.DevidoCentavos += devido
			u.nominalCentavos += i.nominalCentavos
			continue
		}
		i.Dias, i.Parcelas, i.DevidoCentavos = encargos.DiasDeAtraso(p, agora), 1, devido
		i.CancelaEm = cobranca.CancelaEm(i.Vencimento)
		lista = append(lista, i)
	}
	if err := linhas.Err(); err != nil {
		return nil, fmt.Errorf("listar inadimplentes: %w", err)
	}
	slices.SortStableFunc(lista, func(a, b Inadimplente) int { return cmp.Compare(b.Dias, a.Dias) })
	return lista, nil
}
