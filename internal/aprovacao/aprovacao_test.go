package aprovacao_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/email/falso"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

var inicio = time.Date(2030, 1, 15, 12, 0, 0, 0, evento.Fuso)

const (
	cpfA = "52998224725"
	cpfB = "11144477735"
	cpfC = "01234567890"
	cpfD = "39053344705"
)

type ambiente struct {
	t      *testing.T
	pool   *pgxpool.Pool
	svc    *aprovacao.Servico
	ev     *evento.Servico
	fila   *email.Fila
	caixa  *falso.Enviador
	agora  time.Time
	vendas map[[2]any]int64 // (evento, rótulo) -> venda
}

func montar(t *testing.T) *ambiente {
	t.Helper()
	a := &ambiente{t: t, pool: testebanco.Migrado(t), agora: inicio, vendas: map[[2]any]int64{}}
	relogio := func() time.Time { return a.agora }
	a.ev = evento.Novo(a.pool, relogio)
	a.svc = aprovacao.Novo(a.pool, relogio)
	a.caixa = &falso.Enviador{}
	a.fila = email.NovaFila(a.pool, a.caixa, "https://ingressos.exemplo", relogio)
	return a
}

// entregar envia os e-mails da fila: as 24h do formulário contam daqui.
func (a *ambiente) entregar() {
	a.t.Helper()
	if err := a.fila.Processar(context.Background()); err != nil {
		a.t.Fatal(err)
	}
}

// evento publica um evento de R$ 100,00 e cria as vendas pendentes, cada uma
// dada por rótulo, CPF do comprador e quantidade, todas no Pix à vista.
func (a *ambiente) evento(nome string, vendas ...[3]string) int64 {
	a.t.Helper()
	ctx := context.Background()
	id, err := a.ev.Criar(ctx, evento.Formulario{
		Nome: "Festa " + nome, Data: "2030-06-10T20:00", Local: "Salão",
		PrecoPacote: "100,00", IngressosNoPacote: "1", PrecoExtra: "100,00",
		Capacidade: "100", LimitePorComprador: "10",
		VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-01T00:00",
	})
	if err != nil {
		a.t.Fatal(err)
	}
	if err := a.ev.Publicar(ctx, id); err != nil {
		a.t.Fatal(err)
	}
	for _, v := range vendas {
		var vendaID int64
		err := a.pool.QueryRow(ctx, `WITH c AS (
				INSERT INTO clientes (cpf, nome, email, telefone) VALUES ($2, $3, 'p@exemplo.com', '11999990000')
				ON CONFLICT (cpf) DO UPDATE SET nome = excluded.nome RETURNING id)
			INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo,
				preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos, quantidade_extras,
				valor_total_centavos, metodo, parcelas)
			SELECT $1, c.id, $3, 'p@exemplo.com', '11999990000', $4::int, 'pacote',
				10000, 1, 10000, $4::int - 1, 10000 * $4::int, 'pix', 1 FROM c
			RETURNING id`, id, v[1], "Pessoa "+v[0], v[2]).Scan(&vendaID)
		if err != nil {
			a.t.Fatal(err)
		}
		a.vendas[[2]any{id, v[0]}] = vendaID
	}
	return id
}

// venda devolve o id da venda pelo rótulo.
func (a *ambiente) venda(eventoID int64, rotulo string) int64 {
	a.t.Helper()
	id, ok := a.vendas[[2]any{eventoID, rotulo}]
	if !ok {
		a.t.Fatalf("venda %q do evento %d não existe", rotulo, eventoID)
	}
	return id
}

func (a *ambiente) status(vendaID int64) (s string) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(),
		"SELECT status FROM vendas WHERE id = $1", vendaID).Scan(&s); err != nil {
		a.t.Fatal(err)
	}
	return s
}

func (a *ambiente) aprovar(vendaID int64) string {
	a.t.Helper()
	token, err := a.svc.Aprovar(context.Background(), vendaID)
	if err != nil {
		a.t.Fatal(err)
	}
	a.entregar()
	return token
}

func recusa(t *testing.T, err error) {
	t.Helper()
	var r aprovacao.Recusa
	if !errors.As(err, &r) {
		t.Fatalf("erro = %v; quer Recusa", err)
	}
}

func TestAprovacaoDuplaGeraUmEfeito(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "2"})
	id := a.venda(ev, "1")

	var mu sync.Mutex
	var tokens []string
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			token, err := a.svc.Aprovar(context.Background(), id)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				tokens = append(tokens, token)
			} else if _, ok := errors.AsType[aprovacao.Recusa](err); !ok {
				t.Errorf("erro inesperado: %v", err)
			}
		})
	}
	wg.Wait()
	if len(tokens) != 1 {
		t.Fatalf("%d aprovações tiveram efeito; quer 1", len(tokens))
	}
	if got := a.status(id); got != "aguardando_titulares" {
		t.Fatalf("status = %s", got)
	}
	// O link gerado é o que vale, e sai um e-mail só.
	a.entregar()
	if n := len(a.caixa.Enviadas()); n != 1 {
		t.Fatalf("%d e-mails; quer 1", n)
	}
	if _, err := a.svc.AbrirFormulario(context.Background(), tokens[0]); err != nil {
		t.Fatal(err)
	}
	_, err := a.svc.Aprovar(context.Background(), id)
	recusa(t, err)
}

func TestAprovarRecusaEventoEmRascunho(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "1"})
	if err := a.ev.VoltarParaRascunho(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	_, err := a.svc.Aprovar(context.Background(), a.venda(ev, "1"))
	recusa(t, err)
	if got := a.status(a.venda(ev, "1")); got != "pendente" {
		t.Fatalf("status = %s", got)
	}
}

func TestAprovarForaDoPeriodoDeVendas(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "1"})
	a.agora = time.Date(2030, 6, 5, 12, 0, 0, 0, evento.Fuso)
	a.aprovar(a.venda(ev, "1"))
}

func TestRejeitar(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "1"}, [3]string{"2", cpfB, "1"})
	ctx := context.Background()
	id := a.venda(ev, "1")

	recusa(t, a.svc.Rejeitar(ctx, id, "   "))
	if err := a.svc.Rejeitar(ctx, id, " Pagamento combinado não confirmado "); err != nil {
		t.Fatal(err)
	}
	recusa(t, a.svc.Rejeitar(ctx, id, "de novo"))
	_, err := a.svc.Aprovar(ctx, id)
	recusa(t, err)

	var motivo string
	if err := a.pool.QueryRow(ctx, "SELECT motivo_rejeicao FROM vendas WHERE id = $1", id).Scan(&motivo); err != nil {
		t.Fatal(err)
	}
	if a.status(id) != "rejeitada" || motivo != "Pagamento combinado não confirmado" {
		t.Fatalf("status = %s, motivo = %q", a.status(id), motivo)
	}
	// Aprovada não pode mais ser rejeitada.
	a.aprovar(a.venda(ev, "2"))
	recusa(t, a.svc.Rejeitar(ctx, a.venda(ev, "2"), "motivo"))
}

func TestNaoEncontrada(t *testing.T) {
	a := montar(t)
	if _, err := a.svc.Aprovar(context.Background(), 999); !errors.Is(err, aprovacao.ErrNaoEncontrada) {
		t.Fatalf("erro = %v", err)
	}
}
