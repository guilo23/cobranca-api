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
	"net/mail"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tipo é o assunto do e-mail.
type Tipo string

const (
	Formulario   Tipo = "formulario"   // link do formulário dos titulares
	Pagamento    Tipo = "pagamento"    // link de pagamento de uma parcela
	Cancelamento Tipo = "cancelamento" // aviso de venda cancelada, sem link
	Ingresso     Tipo = "ingresso"     // PDF de um ingresso, em anexo
	Extras       Tipo = "extras"       // link de extras da liberação do limite (ADR 0018)
)

// Prioridade: menor sai antes. A ordem vem do roadmap.
type Prioridade int

const (
	PrioridadeParcela    Prioridade = 1
	PrioridadeFormulario Prioridade = 2
	PrioridadeIngresso   Prioridade = 3
	PrioridadeReenvio    Prioridade = 4
	// O aviso de cancelamento não tem prazo: sai junto dos reenvios.
	PrioridadeAviso Prioridade = 4
	// A liberação dos extras manda muitos de uma vez: não atrasa os outros.
	PrioridadeLiberacao Prioridade = 5
)

// ValidadeDoFormulario conta do envio efetivo do e-mail.
const ValidadeDoFormulario = 24 * time.Hour

// maxEndereco limita o endereço digitado.
const maxEndereco = 200

// EnderecoValido confere o formato do endereço, sem nome nem espaços em volta.
func EnderecoValido(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && len(s) <= maxEndereco
}

// Pedido é um e-mail a enfileirar.
type Pedido struct {
	VendaID    int64
	Tipo       Tipo
	Parcela    int // só no Pagamento
	Prioridade Prioridade
	IngressoID int64  // só no Ingresso
	Token      string // vazio no Cancelamento e no Ingresso
}

// Enfileirar põe o e-mail na fila, na transação de quem gerou o link, que já
// travou a venda. Um e-mail do mesmo assunto ainda na fila é cancelado: o
// link dele deixou de valer.
func Enfileirar(ctx context.Context, tx pgx.Tx, p Pedido) error {
	var parcela *int
	var ingresso *int64
	semLink := p.Tipo == Cancelamento || p.Tipo == Ingresso
	switch {
	case p.Tipo == Pagamento && p.Parcela >= 1:
		parcela = &p.Parcela
	case p.Tipo == Ingresso && p.IngressoID > 0:
		ingresso = &p.IngressoID
	case p.Tipo != Formulario && p.Tipo != Cancelamento && p.Tipo != Extras:
		return fmt.Errorf("e-mail inválido: %+v", p)
	}
	var token *string
	switch {
	case semLink && p.Token != "":
		return errors.New("e-mail de " + string(p.Tipo) + " não leva link")
	case !semLink && p.Token == "":
		return errors.New("e-mail sem token")
	case p.Token != "":
		token = &p.Token
	}
	if _, err := tx.Exec(ctx, `UPDATE emails SET status = 'cancelado', token = NULL
		WHERE venda_id = $1 AND tipo = $2 AND parcela IS NOT DISTINCT FROM $3
			AND ingresso_id IS NOT DISTINCT FROM $4 AND status = 'pendente'`,
		p.VendaID, p.Tipo, parcela, ingresso); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO emails (venda_id, tipo, parcela, prioridade, para, token, ingresso_id)
		SELECT id, $2, $3, $4, email, $5, $6 FROM vendas WHERE id = $1`,
		p.VendaID, p.Tipo, parcela, p.Prioridade, token, ingresso)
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
