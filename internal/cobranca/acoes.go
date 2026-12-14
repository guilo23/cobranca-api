package cobranca

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/dinheiro"
	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// ErrNaoEncontrado: o pagamento não existe.
var ErrNaoEncontrado = errors.New("pagamento não encontrado")

// Erros associa o campo do formulário à mensagem. Implementa error.
type Erros map[string]string

func (e Erros) Error() string { return "dados inválidos" }

// Reembolso são os textos digitados ao registrar uma devolução.
type Reembolso struct {
	Valor, Data, Motivo string // Data no formato do campo date: 2006-01-02
}

// pagamentoTravado é um pagamento com a venda dele travada.
type pagamentoTravado struct {
	vendaID, parcelaID int64
	status             venda.Status
	numero             int
	parcelaQuitada     bool
	valor, juros       int64
	devolvido          int64 // avisado pelo PagBank
	reembolsado        int64 // registrado pelo admin
	pagoEm             time.Time
	quitou, aceito     bool
}

// travarPagamento trava evento, venda e parcela, nessa ordem, e lê o pagamento.
func travarPagamento(ctx context.Context, tx pgx.Tx, id int64) (p pagamentoTravado, err error) {
	err = tx.QueryRow(ctx, `SELECT c.venda_id, pg.parcela_id FROM pagamentos pg
		JOIN parcelas p ON p.id = pg.parcela_id JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE pg.id = $1`, id).Scan(&p.vendaID, &p.parcelaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNaoEncontrado
	}
	if err != nil {
		return p, err
	}
	if p.status, _, err = travarVenda(ctx, tx, p.vendaID); err != nil {
		return p, err
	}
	if err = tx.QueryRow(ctx, "SELECT numero, quitada_em IS NOT NULL FROM parcelas WHERE id = $1 FOR UPDATE",
		p.parcelaID).Scan(&p.numero, &p.parcelaQuitada); err != nil {
		return p, err
	}
	if err = tx.QueryRow(ctx, `SELECT valor_centavos, juros_centavos, devolvido_centavos, pago_em, quitou,
		aceito_em IS NOT NULL FROM pagamentos WHERE id = $1`, id).Scan(
		&p.valor, &p.juros, &p.devolvido, &p.pagoEm, &p.quitou, &p.aceito); err != nil {
		return p, err
	}
	p.reembolsado, err = reembolsado(ctx, tx, id)
	return p, err
}

// reembolsado soma as devoluções que o admin registrou para o pagamento.
func reembolsado(ctx context.Context, tx pgx.Tx, pagamentoID int64) (total int64, err error) {
	err = tx.QueryRow(ctx, "SELECT coalesce(sum(valor_centavos), 0)::bigint FROM reembolsos WHERE pagamento_id = $1",
		pagamentoID).Scan(&total)
	return total, err
}

// RegistrarReembolso anota uma devolução feita no painel do PagBank, parcial
// ou total, até o valor pago. Não cancela a venda nem libera uma entrada já
// bloqueada; o aviso do PagBank que chegar depois, até o valor registrado, não
// bloqueia (ADR 0004). Vale também para venda encerrada.
func (s *Servico) RegistrarReembolso(ctx context.Context, pagamentoID int64, f Reembolso, usuarioID int64) (vendaID int64, err error) {
	erros := Erros{}
	valor, err := dinheiro.Interpretar(strings.TrimSpace(f.Valor))
	if err != nil {
		erros["valor"] = "Use o formato 1.234,56."
	} else if valor <= 0 {
		erros["valor"] = "O valor precisa ser maior que zero."
	}
	feitoEm, err := time.Parse(time.DateOnly, strings.TrimSpace(f.Data))
	if err != nil {
		erros["data"] = "Informe a data da devolução."
	} else if feitoEm.After(encargos.Data(s.agora())) {
		erros["data"] = "A data não pode ser futura."
	}
	motivo := strings.Join(strings.Fields(f.Motivo), " ")
	switch {
	case motivo == "":
		erros["motivo"] = "Informe o motivo."
	case len(motivo) > maxMotivo:
		erros["motivo"] = "Motivo muito longo."
	}
	if len(erros) > 0 {
		return 0, erros
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := travarPagamento(ctx, tx, pagamentoID)
		if err != nil {
			return err
		}
		vendaID = p.vendaID
		if resta := p.valor - p.reembolsado; valor > resta {
			erros["valor"] = fmt.Sprintf("O pagamento foi de %s e ainda pode ter %s de reembolso.",
				dinheiro.Reais(p.valor), dinheiro.Reais(resta))
		}
		if feitoEm.Before(encargos.Data(p.pagoEm)) {
			erros["data"] = "A devolução não pode ser anterior ao pagamento."
		}
		if len(erros) > 0 {
			return erros
		}
		_, err = tx.Exec(ctx, `INSERT INTO reembolsos (pagamento_id, valor_centavos, feito_em, motivo, registrado_em,
			registrado_por) VALUES ($1, $2, $3, $4, $5, $6)`, pagamentoID, valor, feitoEm, motivo, s.agora(), usuarioID)
		return err
	})
	return vendaID, err
}

// Aceitar quita a parcela com um pagamento que não a quitou sozinho, perdoando
// a diferença, por decisão do admin (ADR 0002). Conta da data do pagamento,
// como se tivesse quitado na hora: define o calendário e emite os ingressos.
func (s *Servico) Aceitar(ctx context.Context, pagamentoID, usuarioID int64) (vendaID int64, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		p, err := travarPagamento(ctx, tx, pagamentoID)
		if err != nil {
			return err
		}
		vendaID = p.vendaID
		switch {
		case p.parcelaQuitada || p.quitou || p.aceito:
			return venda.Recusa("Nada foi feito: a parcela já está quitada.")
		case !p.status.Cobravel():
			return venda.Recusa(fmt.Sprintf("Nada foi feito: a venda está %s.", p.status.Texto()))
		case p.valor-p.juros-max(p.devolvido, p.reembolsado) <= 0:
			return venda.Recusa("Nada foi feito: este pagamento já foi devolvido.")
		}
		if _, err := tx.Exec(ctx, "UPDATE pagamentos SET aceito_em = $2, aceito_por = $3 WHERE id = $1",
			pagamentoID, s.agora(), usuarioID); err != nil {
			return err
		}
		return s.quitar(ctx, tx, p.vendaID, p.parcelaID, p.numero, p.pagoEm)
	})
	return vendaID, err
}
