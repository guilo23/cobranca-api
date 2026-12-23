// Package aprovacao cuida da venda entre a compra e o 1º pagamento: aprovar
// ou rejeitar, o formulário dos titulares, o reenvio do link e a expiração.
//
// Toda ação trava a linha do evento antes da venda (evento.Bloquear), na mesma
// ordem da compra. Assim as duas não passam uma por cima da outra, e o CPF de
// um titular não é aceito em dois formulários ao mesmo tempo.
package aprovacao

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// Validade do link do formulário. Conta do envio efetivo do e-mail.
const Validade = email.ValidadeDoFormulario

var ErrNaoEncontrada = errors.New("venda não encontrada")

// Recusa explica por que a ação não foi feita. Pode ser mostrada no painel.
type Recusa = venda.Recusa

type Servico struct {
	pool    *pgxpool.Pool
	eventos *evento.Servico
	agora   func() time.Time
}

// Novo recebe o relógio para os testes poderem controlar o tempo.
func Novo(pool *pgxpool.Pool, agora func() time.Time) *Servico {
	return &Servico{pool, evento.Novo(pool, agora), agora}
}

// travar trava o evento e, depois, a venda.
func travar(ctx context.Context, tx pgx.Tx, vendaID int64) (evento.Evento, venda.Status, error) {
	var eventoID int64
	err := tx.QueryRow(ctx, "SELECT evento_id FROM vendas WHERE id = $1", vendaID).Scan(&eventoID)
	if errors.Is(err, pgx.ErrNoRows) {
		return evento.Evento{}, "", ErrNaoEncontrada
	}
	if err != nil {
		return evento.Evento{}, "", err
	}
	e, err := evento.Bloquear(ctx, tx, eventoID)
	if err != nil {
		return evento.Evento{}, "", err
	}
	var st venda.Status
	err = tx.QueryRow(ctx, "SELECT status FROM vendas WHERE id = $1 FOR UPDATE", vendaID).Scan(&st)
	return e, st, err
}

func jaEsta(st venda.Status) error {
	return Recusa(fmt.Sprintf("Nada foi feito: a venda está %s.", st.Texto()))
}

// Aprovar libera a venda para o formulário dos titulares, enfileira o e-mail
// com o link e devolve o token. Uma segunda aprovação não tem efeito e
// devolve Recusa.
func (s *Servico) Aprovar(ctx context.Context, vendaID int64) (token string, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		e, st, err := travar(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		if st != venda.Pendente {
			return jaEsta(st)
		}
		if e.Status != evento.Publicado {
			return Recusa("O evento está em rascunho. Publique-o para aprovar vendas.")
		}
		token, err = novoFormulario(ctx, tx, vendaID, email.PrioridadeFormulario)
		return err
	})
	return token, err
}

// Rejeitar encerra uma venda pendente, com motivo. Libera as vagas.
func (s *Servico) Rejeitar(ctx context.Context, vendaID int64, motivo string) error {
	motivo = strings.TrimSpace(motivo)
	if motivo == "" {
		return Recusa("Informe o motivo da rejeição.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, st, err := travar(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		if st != venda.Pendente {
			return jaEsta(st)
		}
		_, err = tx.Exec(ctx, `UPDATE vendas SET status = 'rejeitada', motivo_rejeicao = $2,
			atualizado_em = now() WHERE id = $1`, vendaID, motivo)
		return err
	})
}

// ReenviarFormulario gera um token novo, o que invalida o anterior, e
// enfileira o e-mail de novo. Um e-mail anterior ainda na fila é cancelado.
func (s *Servico) ReenviarFormulario(ctx context.Context, vendaID int64) (token string, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, st, err := travar(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		if st != venda.AguardandoTitulares {
			return jaEsta(st)
		}
		token, err = novoFormulario(ctx, tx, vendaID, email.PrioridadeReenvio)
		return err
	})
	return token, err
}

// Expirar encerra, por decisão do admin, uma venda sem nenhum pagamento.
// Libera as vagas e o CPF dos titulares, e desliga o link do formulário.
// A venda nunca expira sozinha.
func (s *Servico) Expirar(ctx context.Context, vendaID int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, st, err := travar(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		if st != venda.AguardandoTitulares && st != venda.AguardandoPagamento {
			return jaEsta(st)
		}
		// Expirar é só para quem nunca pagou; com pagamento, cancela-se.
		var pagou bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pagamentos pg
			JOIN parcelas p ON p.id = pg.parcela_id JOIN cobrancas c ON c.id = p.cobranca_id
			WHERE c.venda_id = $1)`, vendaID).Scan(&pagou); err != nil {
			return err
		}
		if pagou {
			return Recusa("A venda já tem pagamento registrado e não pode ser expirada.")
		}
		_, err = tx.Exec(ctx, `UPDATE vendas SET status = 'expirada', formulario_token_hash = NULL,
			formulario_valido_ate = NULL, atualizado_em = now() WHERE id = $1`, vendaID)
		if err != nil {
			return err
		}
		return email.Cancelar(ctx, tx, vendaID)
	})
}

// novoFormulario grava o hash de um token novo e enfileira o e-mail. A
// validade fica vazia até o e-mail sair (o link não abre antes); o token
// fica só no e-mail da fila, até o envio.
func novoFormulario(ctx context.Context, tx pgx.Tx, vendaID int64, p email.Prioridade) (string, error) {
	token := rand.Text()
	_, err := tx.Exec(ctx, `UPDATE vendas SET status = 'aguardando_titulares', formulario_token_hash = $2,
		formulario_valido_ate = NULL, atualizado_em = now() WHERE id = $1`, vendaID, hash(token))
	if err != nil {
		return "", err
	}
	err = email.Enfileirar(ctx, tx, email.Pedido{VendaID: vendaID, Tipo: email.Formulario, Prioridade: p, Token: token})
	return token, err
}

func hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Resumo é a venda como aparece nas listas do painel.
type Resumo struct {
	ID                 int64
	EventoID           int64
	Evento             string
	Comprador, CPF     string
	Email, Telefone    string
	Quantidade         int
	ValorTotalCentavos int64
	Metodo             string
	Parcelas           *int
	Status             venda.Status
	FormularioValido   *time.Time
	AtualizadoEm       time.Time
	BloqueioMotivo     *string // entrada bloqueada por devolução
	Tipo               venda.Tipo
	Extras             int    // ingressos extras da venda
	VendaPacoteID      *int64 // só na venda de extras
	ExtrasLiberados    bool   // o evento já não tem limite de extras (ADR 0018)
}

const consultaResumo = `SELECT v.id, v.evento_id, e.nome, v.nome, c.cpf,
	v.email, v.telefone, v.quantidade, v.valor_total_centavos, v.metodo, v.parcelas, v.status,
	v.formulario_valido_ate, v.atualizado_em, v.bloqueio_motivo, v.tipo, v.quantidade_extras, v.venda_pacote_id,
	e.extras_liberados_em IS NOT NULL
	FROM vendas v JOIN eventos e ON e.id = v.evento_id JOIN clientes c ON c.id = v.cliente_id
	WHERE `

// Listar devolve as vendas com o status pedido, das mais antigas para as mais novas.
func (s *Servico) Listar(ctx context.Context, st venda.Status) ([]Resumo, error) {
	linhas, err := s.pool.Query(ctx, consultaResumo+`v.status = $1 ORDER BY v.id`, st)
	if err != nil {
		return nil, fmt.Errorf("listar vendas: %w", err)
	}
	return pgx.CollectRows(linhas, pgx.RowToStructByPos[Resumo])
}

// ListarBloqueadas devolve as vendas ativas com a entrada bloqueada. Na
// encerrada não há o que decidir: os ingressos já não valem.
func (s *Servico) ListarBloqueadas(ctx context.Context) ([]Resumo, error) {
	linhas, err := s.pool.Query(ctx, consultaResumo+`v.entrada_bloqueada_em IS NOT NULL
		AND v.status NOT IN ('rejeitada', 'expirada', 'cancelada') ORDER BY v.entrada_bloqueada_em`)
	if err != nil {
		return nil, fmt.Errorf("listar bloqueadas: %w", err)
	}
	return pgx.CollectRows(linhas, pgx.RowToStructByPos[Resumo])
}

// Obter devolve uma venda pelo id.
func (s *Servico) Obter(ctx context.Context, vendaID int64) (Resumo, error) {
	linhas, err := s.pool.Query(ctx, consultaResumo+`v.id = $1`, vendaID)
	if err != nil {
		return Resumo{}, err
	}
	r, err := pgx.CollectExactlyOneRow(linhas, pgx.RowToStructByPos[Resumo])
	if errors.Is(err, pgx.ErrNoRows) {
		return Resumo{}, ErrNaoEncontrada
	}
	return r, err
}
