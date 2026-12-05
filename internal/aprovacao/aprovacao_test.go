package aprovacao_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/planilha"
	"github.com/guilo23/cobranca-api/internal/sincronizacao"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

var inicio = time.Date(2030, 1, 15, 12, 0, 0, 0, evento.Fuso)

const (
	cpfA = "52998224725"
	cpfB = "11144477735"
	cpfC = "01234567890"
	cpfD = "39053344705"

	planilhaA = "planilha-aaaaaaaaaaaaaaaa"
	planilhaB = "planilha-bbbbbbbbbbbbbbbb"
)

var cabecalho = []string{"id", "nome", "cpf", "email", "telefone", "quantidade", "valor_total", "metodo", "parcelas", "dia_pagamento"}

// falsa é a planilha em memória, uma por ID; cada linha é id, cpf e quantidade.
type falsa struct {
	mu     sync.Mutex
	linhas map[string][][3]string
}

func (f *falsa) Ler(_ context.Context, id string) ([][]planilha.Celula, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	celulas := func(textos ...string) (r []planilha.Celula) {
		for _, t := range textos {
			r = append(r, planilha.Celula{Texto: t})
		}
		return r
	}
	out := [][]planilha.Celula{celulas(cabecalho...)}
	for _, l := range f.linhas[id] {
		q, _ := strconv.Atoi(l[2])
		out = append(out, celulas(l[0], "Pessoa "+l[0], l[1], "p@exemplo.com", "11999990000",
			l[2], strconv.Itoa(q*100), "pix", "", ""))
	}
	return out, nil
}

type ambiente struct {
	t     *testing.T
	pool  *pgxpool.Pool
	folha *falsa
	sinc  *sincronizacao.Servico
	svc   *aprovacao.Servico
	ev    *evento.Servico
	agora time.Time
}

func montar(t *testing.T) *ambiente {
	t.Helper()
	a := &ambiente{t: t, pool: testebanco.Migrado(t), folha: &falsa{linhas: map[string][][3]string{}}, agora: inicio}
	relogio := func() time.Time { return a.agora }
	a.ev = evento.Novo(a.pool, relogio)
	a.sinc = sincronizacao.Novo(a.pool, a.folha, relogio)
	a.svc = aprovacao.Novo(a.pool, relogio)
	return a
}

// evento publica um evento com a planilha dada e importa as linhas.
func (a *ambiente) evento(planilhaID string, linhas ...[3]string) int64 {
	a.t.Helper()
	ctx := context.Background()
	id, err := a.ev.Criar(ctx, evento.Formulario{
		Nome: "Festa " + planilhaID, Data: "2030-06-10T20:00", Local: "Salão", Preco: "100,00",
		Capacidade: "100", LimitePorComprador: "10",
		VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-01T00:00", Planilha: planilhaID,
	})
	if err != nil {
		a.t.Fatal(err)
	}
	if err := a.ev.Publicar(ctx, id); err != nil {
		a.t.Fatal(err)
	}
	a.planilha(planilhaID, linhas...)
	a.sincronizar(id)
	return id
}

func (a *ambiente) planilha(id string, linhas ...[3]string) {
	a.folha.mu.Lock()
	defer a.folha.mu.Unlock()
	a.folha.linhas[id] = linhas
}

func (a *ambiente) sincronizar(eventoID int64) {
	a.t.Helper()
	if _, err := a.sinc.SincronizarEvento(context.Background(), eventoID, sincronizacao.Manual); err != nil {
		a.t.Fatal(err)
	}
}

// venda devolve o id da venda pela linha da planilha.
func (a *ambiente) venda(eventoID int64, linhaID string) (id int64) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(),
		"SELECT id FROM vendas WHERE evento_id = $1 AND linha_id = $2", eventoID, linhaID).Scan(&id); err != nil {
		a.t.Fatal(err)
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
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "2"})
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
	// O link gerado é o que vale.
	if _, err := a.svc.AbrirFormulario(context.Background(), tokens[0]); err != nil {
		t.Fatal(err)
	}
	_, err := a.svc.Aprovar(context.Background(), id)
	recusa(t, err)
}

// A linha é apagada na planilha enquanto o admin aprova. Ou a sincronização
// vem antes e cancela (a aprovação é recusada), ou a aprovação vem antes e a
// sincronização só alerta. A venda nunca fica cancelada depois de aprovada.
func TestAprovacaoConcorrenteComSincronizacao(t *testing.T) {
	a := montar(t)
	var linhas [][3]string
	for i := range 10 {
		linhas = append(linhas, [3]string{strconv.Itoa(i), cpfA, "1"})
	}
	// Uma linha que nunca é apagada: planilha sem nenhum id não sincroniza.
	fixa := [3]string{"fixa", cpfB, "1"}
	ev := a.evento(planilhaA, append(linhas, fixa)...)
	for i := range 10 {
		id := a.venda(ev, strconv.Itoa(i))
		a.planilha(planilhaA, append(linhas[i+1:len(linhas):len(linhas)], fixa)...)
		var errAprovar, errSinc error
		var wg sync.WaitGroup
		wg.Go(func() { _, errAprovar = a.svc.Aprovar(context.Background(), id) })
		wg.Go(func() { _, errSinc = a.sinc.SincronizarEvento(context.Background(), ev, sincronizacao.Manual) })
		wg.Wait()
		if errSinc != nil {
			t.Fatal(errSinc)
		}
		got := a.status(id)
		switch {
		case errAprovar == nil && got == "aguardando_titulares":
		case errAprovar != nil && got == "cancelada":
			recusa(t, errAprovar)
		default:
			t.Fatalf("venda %d: aprovação = %v, status = %s", i, errAprovar, got)
		}
	}
}

func TestAprovarRecusaEventoEmRascunho(t *testing.T) {
	a := montar(t)
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "1"})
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
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "1"})
	a.agora = time.Date(2030, 6, 5, 12, 0, 0, 0, evento.Fuso)
	a.aprovar(a.venda(ev, "1"))
}

func TestRejeitar(t *testing.T) {
	a := montar(t)
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "1"}, [3]string{"2", cpfB, "1"})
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
