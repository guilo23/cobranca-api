package visao

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// Detalhe é o que a tela da venda mostra além do resumo e dos titulares.
type Detalhe struct {
	Venda      Dados
	Parcelas   []Parcela
	Pagamentos []Pagamento
	Reembolsos []Reembolso
	Ligadas    []Ligada // vendas de extras deste pacote
	Emails     []Email
	Desfeitos  []CheckInDesfeito
	Alertas    []Alerta
}

// Dados são os da própria venda que não estão nas listas.
type Dados struct {
	CriadoEm           time.Time
	DiaPagamento       *int
	MotivoRejeicao     *string
	CanceladaEm        *time.Time
	MotivoCancelamento *string
	BloqueadaEm        *time.Time
	LinkApelido        string // do link de compra de origem; vazio se não tem
}

// Parcela é uma parcela da cobrança da venda.
type Parcela struct {
	Numero        int
	ValorCentavos int64
	Vencimento    *time.Time // data civil (encargos.Data)
	QuitadaEm     *time.Time
	TemLink       bool
	Regra         encargos.Regra
}

// Atraso conta os dias de atraso em `agora`; 0 se quitada ou em dia.
func (p Parcela) Atraso(agora time.Time) int {
	if p.QuitadaEm != nil {
		return 0
	}
	return encargos.DiasDeAtraso(p.paraEncargos(), agora)
}

// ValorDoDia é quanto se paga em `agora`, com multa e juros se em atraso.
func (p Parcela) ValorDoDia(agora time.Time) int64 {
	return encargos.ValorDoDia(p.paraEncargos(), p.Regra, agora)
}

func (p Parcela) paraEncargos() encargos.Parcela {
	return encargos.Parcela{ValorCentavos: p.ValorCentavos, Vencimento: p.Vencimento}
}

// Pagamento é dinheiro recebido pelo PagBank; nem sempre quita a parcela.
type Pagamento struct {
	ID                int64
	Parcela           int
	ValorCentavos     int64 // tudo o que o comprador pagou
	JurosCentavos     int64 // parte que é juros do cartão
	DevolvidoCentavos int64
	PagoEm            time.Time
	Quitou            bool
	Motivo            string // por que não quitou
	TransacaoID       string
	// O admin quitou a parcela com ele, perdoando a diferença (ADR 0002).
	AceitoEm             *time.Time
	AceitoPor            *string
	ReembolsadoCentavos  int64 // registrado pelo admin
	CobradoCentavos      int64 // valor do QR ou do Checkout
	ParcelaAindaEmAberto bool
}

// LiquidoCentavos é o que ficou do pagamento, sem os juros e o devolvido.
func (p Pagamento) LiquidoCentavos() int64 {
	return max(p.ValorCentavos-p.JurosCentavos-max(p.DevolvidoCentavos, p.ReembolsadoCentavos), 0)
}

// FaltouCentavos é quanto o pagamento ficou abaixo do valor cobrado.
func (p Pagamento) FaltouCentavos() int64 {
	return max(p.CobradoCentavos-(p.ValorCentavos-p.JurosCentavos), 0)
}

// PodeAceitar diz se o pagamento pode quitar a parcela por decisão do admin.
func (p Pagamento) PodeAceitar(st venda.Status) bool {
	return !p.Quitou && p.AceitoEm == nil && p.ParcelaAindaEmAberto && st.Cobravel() && p.LiquidoCentavos() > 0
}

// PodeReembolsar diz se ainda cabe registrar uma devolução.
func (p Pagamento) PodeReembolsar() bool { return p.ReembolsadoCentavos < p.ValorCentavos }

// Reembolso é uma devolução registrada pelo admin.
type Reembolso struct {
	PagamentoID   int64
	Parcela       int
	ValorCentavos int64
	FeitoEm       time.Time // data civil
	Motivo        string
	RegistradoPor string
	RegistradoEm  time.Time
}

// Ligada é uma venda de extras do mesmo pacote.
type Ligada struct {
	ID            int64
	Ingressos     int
	TotalCentavos int64
	Status        venda.Status
}

// Email é um e-mail da venda, enviado ou na fila.
type Email struct {
	Tipo       string
	Parcela    *int
	Para       string
	Status     string
	CriadoEm   time.Time
	EnviadoEm  *time.Time
	UltimoErro *string
}

// CheckInDesfeito é uma entrada que o admin desfez.
type CheckInDesfeito struct {
	Titular     string
	UsadoEm     time.Time
	UsadoPor    string
	UsadoVia    ingresso.Via
	DesfeitoEm  time.Time
	DesfeitoPor string
	Motivo      string
}

// ErrNaoEncontrada: a venda não existe.
var ErrNaoEncontrada = errors.New("venda não encontrada")

// Detalhar reúne tudo o que aconteceu numa venda.
func (s *Servico) Detalhar(ctx context.Context, vendaID int64) (d Detalhe, err error) {
	err = s.pool.QueryRow(ctx, `SELECT v.criado_em, v.dia_pagamento, v.motivo_rejeicao, v.cancelada_em,
		v.motivo_cancelamento, v.entrada_bloqueada_em, coalesce(l.apelido, '')
		FROM vendas v LEFT JOIN links_de_compra l ON l.id = v.link_de_compra_id WHERE v.id = $1`, vendaID).Scan(
		&d.Venda.CriadoEm, &d.Venda.DiaPagamento, &d.Venda.MotivoRejeicao, &d.Venda.CanceladaEm,
		&d.Venda.MotivoCancelamento, &d.Venda.BloqueadaEm, &d.Venda.LinkApelido)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNaoEncontrada
	}
	if err != nil {
		return d, fmt.Errorf("detalhar venda: %w", err)
	}
	if d.Parcelas, err = s.parcelas(ctx, vendaID); err != nil {
		return d, err
	}
	if d.Pagamentos, err = listar[Pagamento](ctx, s, "pagamentos da venda", `SELECT pg.id, p.numero, pg.valor_centavos,
		pg.juros_centavos, pg.devolvido_centavos, pg.pago_em, pg.quitou, pg.motivo, pg.transacao_id,
		pg.aceito_em, u.nome,
		(SELECT coalesce(sum(r.valor_centavos), 0)::bigint FROM reembolsos r WHERE r.pagamento_id = pg.id),
		pp.valor_centavos, p.quitada_em IS NULL
		FROM pagamentos pg JOIN parcelas p ON p.id = pg.parcela_id JOIN cobrancas c ON c.id = p.cobranca_id
		JOIN pedidos_pagbank pp ON pp.id = pg.pedido_id LEFT JOIN usuarios u ON u.id = pg.aceito_por
		WHERE c.venda_id = $1 ORDER BY pg.pago_em, pg.id`, vendaID); err != nil {
		return d, err
	}
	if d.Reembolsos, err = listar[Reembolso](ctx, s, "reembolsos da venda", `SELECT r.pagamento_id, p.numero,
		r.valor_centavos, r.feito_em, r.motivo, u.nome, r.registrado_em
		FROM reembolsos r JOIN pagamentos pg ON pg.id = r.pagamento_id JOIN parcelas p ON p.id = pg.parcela_id
		JOIN cobrancas c ON c.id = p.cobranca_id JOIN usuarios u ON u.id = r.registrado_por
		WHERE c.venda_id = $1 ORDER BY r.id`, vendaID); err != nil {
		return d, err
	}
	if d.Ligadas, err = listar[Ligada](ctx, s, "vendas ligadas", `SELECT id, quantidade, valor_total_centavos, status
		FROM vendas WHERE venda_pacote_id = $1 ORDER BY id`, vendaID); err != nil {
		return d, err
	}
	if d.Emails, err = listar[Email](ctx, s, "e-mails da venda", `SELECT tipo, parcela, para, status, criado_em,
		enviado_em, ultimo_erro FROM emails WHERE venda_id = $1 ORDER BY id DESC`, vendaID); err != nil {
		return d, err
	}
	if d.Desfeitos, err = listar[CheckInDesfeito](ctx, s, "check-ins desfeitos", `SELECT t.nome, d.usado_em, u.nome,
		d.usado_via, d.desfeito_em, a.nome, d.motivo
		FROM check_ins_desfeitos d JOIN ingressos i ON i.id = d.ingresso_id JOIN titulares t ON t.id = i.titular_id
		JOIN usuarios u ON u.id = d.usado_por JOIN usuarios a ON a.id = d.desfeito_por
		WHERE i.venda_id = $1 ORDER BY d.id DESC`, vendaID); err != nil {
		return d, err
	}
	d.Alertas, err = listar[Alerta](ctx, s, "alertas da venda", consultaAlertas+"WHERE a.venda_id = $1 ORDER BY a.id DESC", vendaID)
	return d, err
}

// PagamentoDaVenda devolve um pagamento e a venda dele.
func (s *Servico) PagamentoDaVenda(ctx context.Context, pagamentoID int64) (vendaID int64, p Pagamento, err error) {
	err = s.pool.QueryRow(ctx, `SELECT c.venda_id FROM pagamentos pg JOIN parcelas p ON p.id = pg.parcela_id
		JOIN cobrancas c ON c.id = p.cobranca_id WHERE pg.id = $1`, pagamentoID).Scan(&vendaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, p, ErrNaoEncontrada
	}
	if err != nil {
		return 0, p, fmt.Errorf("achar pagamento: %w", err)
	}
	d, err := s.Detalhar(ctx, vendaID)
	if err != nil {
		return 0, p, err
	}
	for _, p := range d.Pagamentos {
		if p.ID == pagamentoID {
			return vendaID, p, nil
		}
	}
	return 0, p, ErrNaoEncontrada
}

func (s *Servico) parcelas(ctx context.Context, vendaID int64) ([]Parcela, error) {
	linhas, err := s.pool.Query(ctx, `SELECT p.numero, p.valor_centavos, p.vencimento, p.quitada_em,
		p.link_token_hash IS NOT NULL, c.multa_bp, c.juros_mes_bp, c.dias_no_mes
		FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id WHERE c.venda_id = $1 ORDER BY p.numero`, vendaID)
	if err != nil {
		return nil, fmt.Errorf("parcelas da venda: %w", err)
	}
	return pgx.CollectRows(linhas, func(l pgx.CollectableRow) (p Parcela, err error) {
		err = l.Scan(&p.Numero, &p.ValorCentavos, &p.Vencimento, &p.QuitadaEm, &p.TemLink,
			&p.Regra.MultaBP, &p.Regra.JurosMesBP, &p.Regra.DiasNoMes)
		return p, err
	})
}
