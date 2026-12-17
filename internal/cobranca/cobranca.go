// Package cobranca cuida das parcelas de uma venda e do pagamento delas pelo
// PagBank: o link fixo por parcela (ADR 0001), o registro dos pagamentos
// (ADR 0002) e o bloqueio de entrada por devolução (ADR 0004).
//
// Ordem das travas, a mesma das outras ações sobre a venda: evento, venda,
// parcela. A página do link trava só a venda (compartilhada) e a parcela.
package cobranca

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/venda"
)

var (
	// ErrLinkInvalido cobre token desconhecido, trocado ou de venda encerrada.
	ErrLinkInvalido = errors.New("link de pagamento inválido")
	// ErrIndisponivel: o PagBank não está configurado.
	ErrIndisponivel = errors.New("pagamento indisponível")
	// ErrRecusado: o PagBank recusou criar o pagamento; tentar de novo não
	// resolve, e o painel recebe um alerta.
	ErrRecusado = errors.New("o PagBank recusou o pagamento")
)

type Servico struct {
	pool  *pgxpool.Pool
	pb    pagbank.Cliente // nil sem PAGBANK_TOKEN
	agora func() time.Time
	url   string // URL pública; vazia desliga webhook e retorno do Checkout
}

// Novo recebe o cliente do PagBank (nil se não configurado), o relógio e a
// URL pública do sistema.
func Novo(pool *pgxpool.Pool, pb pagbank.Cliente, agora func() time.Time, urlPublica string) *Servico {
	return &Servico{pool, pb, agora, urlPublica}
}

func hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Dividir reparte o total em n parcelas; os centavos restantes ficam na 1ª.
func Dividir(total int64, n int) []int64 {
	valores := make([]int64, n)
	for i := range valores {
		valores[i] = total / int64(n)
	}
	valores[0] += total % int64(n)
	return valores
}

// Criar monta a cobrança da venda, com a regra de encargos vigente, enfileira
// o e-mail com o link da 1ª parcela e devolve o token. Roda na transação de quem chama, que já
// travou a venda.
func Criar(ctx context.Context, tx pgx.Tx, vendaID int64) (token string, err error) {
	var metodo string
	var parcelas *int
	var total int64
	if err := tx.QueryRow(ctx, "SELECT metodo, parcelas, valor_total_centavos FROM vendas WHERE id = $1",
		vendaID).Scan(&metodo, &parcelas, &total); err != nil {
		return "", err
	}
	n := 1
	if metodo == "pix" && parcelas != nil {
		n = *parcelas
	}
	r := encargos.Vigente
	var cobrancaID int64
	if err := tx.QueryRow(ctx, `INSERT INTO cobrancas (venda_id, multa_bp, juros_mes_bp, dias_no_mes)
		VALUES ($1, $2, $3, $4) RETURNING id`, vendaID, r.MultaBP, r.JurosMesBP, r.DiasNoMes).Scan(&cobrancaID); err != nil {
		return "", err
	}
	token = rand.Text()
	for i, v := range Dividir(total, n) {
		var h []byte
		if i == 0 { // as demais ganham link na Fase 6
			h = hash(token)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO parcelas (cobranca_id, numero, valor_centavos, link_token_hash)
			VALUES ($1, $2, $3, $4)`, cobrancaID, i+1, v, h); err != nil {
			return "", err
		}
	}
	err = email.Enfileirar(ctx, tx, email.Pedido{VendaID: vendaID, Tipo: email.Pagamento, Parcela: 1,
		Prioridade: email.PrioridadeParcela, Token: token})
	return token, err
}

// travarVenda trava o evento e a venda, nessa ordem.
func travarVenda(ctx context.Context, tx pgx.Tx, vendaID int64) (venda.Status, *time.Time, error) {
	var eventoID int64
	err := tx.QueryRow(ctx, "SELECT evento_id FROM vendas WHERE id = $1", vendaID).Scan(&eventoID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, venda.Recusa("Venda não encontrada.")
	}
	if err != nil {
		return "", nil, err
	}
	if _, err := evento.Bloquear(ctx, tx, eventoID); err != nil {
		return "", nil, err
	}
	var st venda.Status
	var bloqueada *time.Time
	err = tx.QueryRow(ctx, "SELECT status, entrada_bloqueada_em FROM vendas WHERE id = $1 FOR UPDATE",
		vendaID).Scan(&st, &bloqueada)
	return st, bloqueada, err
}

// NovoLink gera outro token para uma parcela aberta que já tenha link; o
// anterior deixa de valer. O e-mail sai como reenvio; um anterior ainda na fila
// é cancelado. Parcela que ainda não tem link recebe o dela 7 dias antes do
// vencimento (ADR 0008).
func (s *Servico) NovoLink(ctx context.Context, vendaID int64, numero int) (token string, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		st, _, err := travarVenda(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		if !st.Cobravel() {
			return venda.Recusa(fmt.Sprintf("Nada foi feito: a venda está %s.", st.Texto()))
		}
		var pode bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
			WHERE c.venda_id = $1 AND p.numero = $2 AND `+comLinkAberto+`)`, vendaID, numero).Scan(&pode); err != nil {
			return err
		}
		if !pode {
			return venda.Recusa("Nada foi feito: a parcela já está quitada ou ainda não tem link.")
		}
		token, err = trocarLink(ctx, tx, vendaID, numero)
		return err
	})
	return token, err
}

// comLinkAberto é a condição SQL da parcela p que pode ter o link trocado.
const comLinkAberto = "p.quitada_em IS NULL AND p.link_token_hash IS NOT NULL"

// trocarLink grava um token novo na parcela e enfileira o e-mail. Chame com a
// venda travada.
func trocarLink(ctx context.Context, tx pgx.Tx, vendaID int64, numero int) (string, error) {
	token := rand.Text()
	if _, err := tx.Exec(ctx, `UPDATE parcelas p SET link_token_hash = $3 FROM cobrancas c
		WHERE c.id = p.cobranca_id AND c.venda_id = $1 AND p.numero = $2`, vendaID, numero, hash(token)); err != nil {
		return "", err
	}
	return token, email.Enfileirar(ctx, tx, email.Pedido{VendaID: vendaID, Tipo: email.Pagamento, Parcela: numero,
		Prioridade: email.PrioridadeReenvio, Token: token})
}

// TrocarLinks troca o link de todas as parcelas abertas que já tenham um, para
// a correção do e-mail do comprador. Chame com a venda travada.
func TrocarLinks(ctx context.Context, tx pgx.Tx, vendaID int64) error {
	linhas, err := tx.Query(ctx, `SELECT p.numero FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE c.venda_id = $1 AND `+comLinkAberto+` ORDER BY p.numero`, vendaID)
	if err != nil {
		return err
	}
	numeros, err := pgx.CollectRows(linhas, pgx.RowTo[int])
	if err != nil {
		return err
	}
	for _, n := range numeros {
		if _, err := trocarLink(ctx, tx, vendaID, n); err != nil {
			return err
		}
	}
	return nil
}

// LiberarEntrada desfaz o bloqueio por devolução, por decisão do admin.
func (s *Servico) LiberarEntrada(ctx context.Context, vendaID int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, bloqueada, err := travarVenda(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		if bloqueada == nil {
			return venda.Recusa("A entrada desta venda não está bloqueada.")
		}
		_, err = tx.Exec(ctx, `UPDATE vendas SET entrada_bloqueada_em = NULL, bloqueio_motivo = NULL,
			atualizado_em = now() WHERE id = $1`, vendaID)
		return err
	})
}

// Agendar consulta os pedidos em aberto e inativa Checkouts de vendas
// encerradas, ao iniciar e a cada intervalo, até o contexto acabar.
func (s *Servico) Agendar(ctx context.Context, intervalo time.Duration) {
	relogio := time.NewTicker(intervalo)
	defer relogio.Stop()
	for {
		if err := errors.Join(s.ConsultarAbertos(ctx), s.InativarCheckouts(ctx)); err != nil && ctx.Err() == nil {
			slog.Error("consulta ao PagBank", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-relogio.C:
		}
	}
}
