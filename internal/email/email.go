// Package email cuida da fila de e-mails e do envio pelo Gmail.
//
// Quem gera um link enfileira o e-mail na mesma transação (Enfileirar). A
// fila (Fila) envia um por vez, por prioridade e ordem de chegada. O e-mail
// guarda o token só até o envio, para um reenvio levar o mesmo link (ADR 0005).
//
// Ordem das travas: a venda antes do e-mail, como nas ações sobre a venda.
package email

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tipo é o assunto do e-mail.
type Tipo string

const (
	Formulario Tipo = "formulario" // link do formulário dos titulares
	Pagamento  Tipo = "pagamento"  // link de pagamento de uma parcela
)

// Prioridade: menor sai antes. A ordem vem do roadmap.
type Prioridade int

const (
	PrioridadeParcela    Prioridade = 1
	PrioridadeFormulario Prioridade = 2
	PrioridadeIngresso   Prioridade = 3
	PrioridadeReenvio    Prioridade = 4
)

// ValidadeDoFormulario conta do envio efetivo do e-mail.
const ValidadeDoFormulario = 24 * time.Hour

// Pedido é um e-mail a enfileirar.
type Pedido struct {
	VendaID    int64
	Tipo       Tipo
	Parcela    int // só no Pagamento
	Prioridade Prioridade
	Token      string
}

// Enfileirar põe o e-mail na fila, na transação de quem gerou o link, que já
// travou a venda. Um e-mail do mesmo assunto ainda na fila é cancelado: o
// link dele deixou de valer.
func Enfileirar(ctx context.Context, tx pgx.Tx, p Pedido) error {
	var parcela *int
	switch {
	case p.Tipo == Pagamento && p.Parcela >= 1:
		parcela = &p.Parcela
	case p.Tipo != Formulario:
		return fmt.Errorf("e-mail inválido: %+v", p)
	}
	if p.Token == "" {
		return errors.New("e-mail sem token")
	}
	if _, err := tx.Exec(ctx, `UPDATE emails SET status = 'cancelado', token = NULL
		WHERE venda_id = $1 AND tipo = $2 AND parcela IS NOT DISTINCT FROM $3 AND status = 'pendente'`,
		p.VendaID, p.Tipo, parcela); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO emails (venda_id, tipo, parcela, prioridade, para, token)
		SELECT id, $2, $3, $4, email, $5 FROM vendas WHERE id = $1`,
		p.VendaID, p.Tipo, parcela, p.Prioridade, p.Token)
	if err == nil && tag.RowsAffected() != 1 {
		err = fmt.Errorf("enfileirar e-mail: venda %d não encontrada", p.VendaID)
	}
	return err
}

// Cancelar tira da fila os e-mails da venda que ainda não saíram. Um e-mail
// já em envio não é interrompido.
func Cancelar(ctx context.Context, tx pgx.Tx, vendaID int64) error {
	_, err := tx.Exec(ctx, `UPDATE emails SET status = 'cancelado', token = NULL
		WHERE venda_id = $1 AND status = 'pendente'`, vendaID)
	return err
}
