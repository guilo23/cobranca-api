package cobranca

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/dinheiro"
	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/venda"
)

var (
	ErrCorpo              = errors.New("corpo do webhook ilegível")
	ErrPedidoDesconhecido = errors.New("o PagBank não conhece o pedido do webhook")
)

// Por quanto tempo depois da validade um QR ainda é consultado, para pegar
// pagamento atrasado ou webhook perdido.
const consultaAposValidade = 24 * time.Hour

// ReceberWebhook guarda o aviso e concilia o pedido que ele cita. O aviso
// não é assinado (ADR 0013): do corpo sai só o id do pedido, e o estado vem
// da consulta ao PagBank, feita com o nosso token. Um aviso forjado no
// máximo provoca uma consulta.
func (s *Servico) ReceberWebhook(ctx context.Context, corpo []byte) error {
	if s.pb == nil {
		return ErrIndisponivel
	}
	var id int64
	if err := s.pool.QueryRow(ctx, "INSERT INTO webhooks_recebidos (corpo) VALUES ($1) RETURNING id",
		string(corpo)).Scan(&id); err != nil {
		return err
	}
	err := s.conciliarAviso(ctx, corpo)
	if errors.Is(err, errAvisoAntigo) {
		// Pede o reenvio à toa se recusado; o estado vem pela consulta do pedido.
		slog.Info("aviso do PagBank no formato antigo, ignorado", "webhook", id)
	}
	if err != nil {
		if _, e := s.pool.Exec(context.WithoutCancel(ctx),
			"UPDATE webhooks_recebidos SET erro = $2 WHERE id = $1", id, err.Error()); e != nil {
			slog.Error("registrar erro do webhook", "erro", e)
		}
	}
	if errors.Is(err, errAvisoAntigo) {
		return nil
	}
	return err
}

// errAvisoAntigo marca o aviso no formato antigo do PagBank
// (notificationCode=...&notificationType=transaction), que não traz o pedido.
var errAvisoAntigo = errors.New("aviso no formato antigo (notificationCode): ignorado")

func (s *Servico) conciliarAviso(ctx context.Context, corpo []byte) error {
	var aviso struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(corpo, &aviso); err != nil || aviso.ID == "" {
		if v, e := url.ParseQuery(string(corpo)); e == nil && v.Get("notificationCode") != "" {
			return errAvisoAntigo
		}
		return ErrCorpo
	}
	p, err := s.pb.ConsultarPedido(ctx, aviso.ID)
	var recusa pagbank.Erro
	if errors.As(err, &recusa) {
		return fmt.Errorf("%w: %s (%v)", ErrPedidoDesconhecido, aviso.ID, err)
	}
	if err != nil {
		return err
	}
	return s.Conciliar(ctx, p)
}

// Conciliar aplica o estado de um pedido do PagBank. Depende só do estado
// atual de cada transação, não do evento que o trouxe: aviso repetido não
// tem efeito, e um aviso antigo que chega depois de um novo não desfaz nada.
func (s *Servico) Conciliar(ctx context.Context, p pagbank.Pedido) error {
	var erros []error
	for _, t := range p.Transacoes {
		if t.ReferenceID == "" {
			t.ReferenceID = p.ReferenceID
		}
		if err := s.conciliarTransacao(ctx, p, t); err != nil {
			erros = append(erros, fmt.Errorf("transação %s: %w", t.ID, err))
		}
	}
	return errors.Join(erros...)
}

type tentativa struct {
	id, parcelaID, vendaID int64
	tipo                   string
	pagbankID              *string
	valor                  int64
	validoAte              time.Time
}

func (s *Servico) conciliarTransacao(ctx context.Context, p pagbank.Pedido, t pagbank.Transacao) error {
	var tt tentativa
	err := s.pool.QueryRow(ctx, `SELECT pp.id, pp.parcela_id, c.venda_id, pp.tipo, pp.pagbank_id,
			pp.valor_centavos, pp.valido_ate
		FROM pedidos_pagbank pp JOIN parcelas pa ON pa.id = pp.parcela_id
		JOIN cobrancas c ON c.id = pa.cobranca_id WHERE pp.reference_id = $1`, t.ReferenceID).Scan(
		&tt.id, &tt.parcelaID, &tt.vendaID, &tt.tipo, &tt.pagbankID, &tt.valor, &tt.validoAte)
	if errors.Is(err, pgx.ErrNoRows) {
		// Não é nosso (ou é de outro sistema na mesma conta): nada a fazer.
		slog.Warn("pedido do PagBank desconhecido", "pedido", p.ID, "reference_id", t.ReferenceID)
		return nil
	}
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		st, bloqueada, err := travarVenda(ctx, tx, tt.vendaID)
		if err != nil {
			return err
		}
		var parcela struct {
			numero  int
			quitada *time.Time
		}
		if err := tx.QueryRow(ctx, "SELECT numero, quitada_em FROM parcelas WHERE id = $1 FOR UPDATE",
			tt.parcelaID).Scan(&parcela.numero, &parcela.quitada); err != nil {
			return err
		}
		// Pedido Pix criado sem resposta: agora sabemos o id.
		if tt.tipo == "pix" && tt.pagbankID == nil {
			if _, err := tx.Exec(ctx, "UPDATE pedidos_pagbank SET pagbank_id = $2 WHERE id = $1", tt.id, p.ID); err != nil {
				return err
			}
		}
		if !t.Paga() {
			if t.Status == "CANCELED" || t.Status == "DECLINED" {
				_, err = tx.Exec(ctx, "UPDATE pedidos_pagbank SET encerrado_em = coalesce(encerrado_em, $2) WHERE id = $1",
					tt.id, s.agora())
			}
			return err
		}

		var pagamentoID, devolvido int64
		err = tx.QueryRow(ctx, "SELECT id, devolvido_centavos FROM pagamentos WHERE transacao_id = $1",
			t.ID).Scan(&pagamentoID, &devolvido)
		if errors.Is(err, pgx.ErrNoRows) {
			pagamentoID, err = s.registrarPagamento(ctx, tx, tt, t, st, parcela.numero, parcela.quitada != nil)
		}
		if err != nil {
			return err
		}

		// Devolução: só cresce. Total cancela a transação no PagBank.
		total := t.Devolvido
		if t.Status == "CANCELED" && total == 0 {
			total = t.ValorCentavos
		}
		if total <= devolvido {
			return nil
		}
		if _, err := tx.Exec(ctx, "UPDATE pagamentos SET devolvido_centavos = $2 WHERE id = $1", pagamentoID, total); err != nil {
			return err
		}
		// Já registrada pelo admin: era esperada, não bloqueia nem alerta.
		registrado, err := reembolsado(ctx, tx, pagamentoID)
		if err != nil || total <= registrado {
			return err
		}
		msg := fmt.Sprintf("O PagBank devolveu %s ao comprador, da parcela %d: o comprador pediu o dinheiro de volta "+
			"ao banco ou à operadora do cartão.", dinheiro.Reais(total), parcela.numero)
		if st.Ativa() && bloqueada == nil {
			msg += " Por segurança, a entrada desta venda foi bloqueada na portaria. O que fazer: fale com o comprador; " +
				"se a compra não vale mais, use \"Cancelar venda\"; se estiver tudo certo, use \"Liberar entrada\"."
			if _, err := tx.Exec(ctx, `UPDATE vendas SET entrada_bloqueada_em = $2, bloqueio_motivo = $3,
				atualizado_em = now() WHERE id = $1`, tt.vendaID, s.agora(), msg); err != nil {
				return err
			}
		}
		return alertar(ctx, tx, tt.vendaID, msg)
	})
}

// registrarPagamento grava o pagamento e quita a parcela se tudo confere;
// senão, registra o motivo e alerta o admin (ADR 0002).
func (s *Servico) registrarPagamento(ctx context.Context, tx pgx.Tx, tt tentativa, t pagbank.Transacao,
	st venda.Status, numero int, quitada bool) (int64, error) {
	pagoEm := s.agora()
	if t.PagoEm != nil {
		pagoEm = *t.PagoEm
	}
	valor := t.Pago
	if valor == 0 {
		valor = t.ValorCentavos
	}
	var motivo string
	switch {
	case quitada:
		motivo = "a parcela já estava paga"
	case !st.Cobravel():
		motivo = fmt.Sprintf("a venda está %s", st.Texto())
	case tt.tipo == "pix" && pagoEm.After(tt.validoAte):
		motivo = "o comprador pagou o código Pix depois de ele vencer"
	// Os juros do parcelamento no cartão são do comprador e vão para o PagBank.
	case valor-t.JurosComprador != tt.valor:
		motivo = fmt.Sprintf("o valor pago é diferente do cobrado, que era %s", dinheiro.Reais(tt.valor))
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO pagamentos (parcela_id, pedido_id, transacao_id, valor_centavos,
		pago_em, quitou, motivo, juros_centavos) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		tt.parcelaID, tt.id, t.ID, valor, pagoEm, motivo == "", motivo, t.JurosComprador).Scan(&id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, "UPDATE pedidos_pagbank SET encerrado_em = coalesce(encerrado_em, $2) WHERE id = $1",
		tt.id, s.agora()); err != nil {
		return 0, err
	}
	if motivo != "" {
		return id, alertar(ctx, tx, tt.vendaID, fmt.Sprintf(
			"Chegou um pagamento de %s para a parcela %d, mas ele não foi aceito automaticamente porque %s. O que fazer: abra a venda e "+
				"escolha entre aceitar o pagamento como está (\"Aceitar pagamento\") ou devolver o dinheiro ao comprador pelo "+
				"PagBank e depois usar \"Registrar reembolso\".",
			dinheiro.Reais(valor), numero, motivo))
	}
	return id, s.quitar(ctx, tx, tt.vendaID, tt.parcelaID, numero, pagoEm)
}

// quitar marca a parcela como paga em pagoEm e atualiza a venda, que já está
// travada.
func (s *Servico) quitar(ctx context.Context, tx pgx.Tx, vendaID, parcelaID int64, numero int, pagoEm time.Time) error {
	if _, err := tx.Exec(ctx, "UPDATE parcelas SET quitada_em = $2 WHERE id = $1", parcelaID, pagoEm); err != nil {
		return err
	}
	// A 1ª parcela quitada define o calendário das demais (ADR 0006 e 0011) e
	// emite os ingressos.
	if numero == 1 {
		if err := definirVencimentos(ctx, tx, vendaID); err != nil {
			return err
		}
		if err := ingresso.Emitir(ctx, tx, vendaID, s.agora()); err != nil {
			return err
		}
	}
	// Tudo quitado: paga. Senão, o 1º pagamento leva a parcelando, e a
	// inadimplente volta a parcelando quando nenhuma parcela fica em atraso.
	_, err := tx.Exec(ctx, `UPDATE vendas v SET atualizado_em = now(), status = CASE
			WHEN NOT EXISTS (SELECT 1 FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
				WHERE c.venda_id = v.id AND p.quitada_em IS NULL) THEN 'paga'
			WHEN v.status = 'aguardando_pagamento' THEN 'parcelando'
			WHEN v.status = 'inadimplente' AND NOT `+emAtraso+` THEN 'parcelando'
			ELSE v.status END
		WHERE v.id = $2`, encargos.Data(s.agora()), vendaID)
	return err
}

func alertar(ctx context.Context, tx pgx.Tx, vendaID int64, msg string) error {
	_, err := tx.Exec(ctx, "INSERT INTO alertas (venda_id, mensagem) VALUES ($1, $2)", vendaID, msg)
	return err
}

// ConsultarAbertos recupera webhooks perdidos: consulta os pedidos Pix ainda
// abertos até um dia depois da validade do QR.
func (s *Servico) ConsultarAbertos(ctx context.Context) error {
	return s.consultarAbertos(ctx, nil)
}

// consultarVenda faz o mesmo só com os pedidos de uma venda.
func (s *Servico) consultarVenda(ctx context.Context, vendaID int64) error {
	return s.consultarAbertos(ctx, &vendaID)
}

// consultarAbertos consulta os pedidos da venda ou, com nil, de todas.
func (s *Servico) consultarAbertos(ctx context.Context, vendaID *int64) error {
	if s.pb == nil {
		return nil
	}
	linhas, err := s.pool.Query(ctx, `SELECT pp.id, pp.pagbank_id, pp.valido_ate FROM pedidos_pagbank pp
		JOIN parcelas pa ON pa.id = pp.parcela_id JOIN cobrancas c ON c.id = pa.cobranca_id
		WHERE pp.tipo = 'pix' AND pp.pagbank_id IS NOT NULL AND pp.encerrado_em IS NULL
			AND ($1::bigint IS NULL OR c.venda_id = $1) ORDER BY pp.id`, vendaID)
	if err != nil {
		return err
	}
	type aberto struct {
		ID        int64
		PagbankID string
		ValidoAte time.Time
	}
	abertos, err := pgx.CollectRows(linhas, pgx.RowToStructByPos[aberto])
	if err != nil {
		return err
	}
	var erros []error
	for _, a := range abertos {
		p, err := s.pb.ConsultarPedido(ctx, a.PagbankID)
		if err == nil {
			err = s.Conciliar(ctx, p)
		}
		if err != nil {
			erros = append(erros, fmt.Errorf("pedido %s: %w", a.PagbankID, err))
			continue
		}
		if s.agora().After(a.ValidoAte.Add(consultaAposValidade)) {
			if _, err := s.pool.Exec(ctx, "UPDATE pedidos_pagbank SET encerrado_em = coalesce(encerrado_em, $2) WHERE id = $1",
				a.ID, s.agora()); err != nil {
				erros = append(erros, err)
			}
		}
	}
	return errors.Join(erros...)
}

// InativarCheckouts desliga no PagBank os Checkouts ainda válidos de vendas
// que não recebem mais pagamento (expiradas ou canceladas).
func (s *Servico) InativarCheckouts(ctx context.Context) error {
	if s.pb == nil {
		return nil
	}
	linhas, err := s.pool.Query(ctx, `SELECT pp.id, pp.pagbank_id FROM pedidos_pagbank pp
		JOIN parcelas pa ON pa.id = pp.parcela_id JOIN cobrancas c ON c.id = pa.cobranca_id
		JOIN vendas v ON v.id = c.venda_id
		WHERE pp.tipo = 'checkout' AND pp.pagbank_id IS NOT NULL AND pp.inativado_em IS NULL
			AND pp.valido_ate > $1 AND v.status IN ('expirada', 'cancelada')`, s.agora())
	if err != nil {
		return err
	}
	type aberto struct {
		ID        int64
		PagbankID string
	}
	abertos, err := pgx.CollectRows(linhas, pgx.RowToStructByPos[aberto])
	if err != nil {
		return err
	}
	var erros []error
	for _, a := range abertos {
		if err := s.pb.InativarCheckout(ctx, a.PagbankID); err != nil {
			erros = append(erros, fmt.Errorf("checkout %s: %w", a.PagbankID, err))
			continue
		}
		if _, err := s.pool.Exec(ctx, "UPDATE pedidos_pagbank SET inativado_em = $2 WHERE id = $1", a.ID, s.agora()); err != nil {
			erros = append(erros, err)
		}
	}
	return errors.Join(erros...)
}
