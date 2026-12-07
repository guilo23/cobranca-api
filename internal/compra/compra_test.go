package compra_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/compra"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

var inicio = time.Date(2030, 1, 15, 12, 0, 0, 0, evento.Fuso)

// CPFs válidos.
var cpfs = []string{"52998224725", "11144477735", "01234567890", "39053344705",
	"86288366757", "71428793860", "34608514300", "56219587057", "93541134780", "15350946056"}

type ambiente struct {
	t     *testing.T
	pool  *pgxpool.Pool
	svc   *compra.Servico
	ev    *evento.Servico
	mu    sync.Mutex
	agora time.Time
}

func montar(t *testing.T) *ambiente {
	t.Helper()
	a := &ambiente{t: t, pool: testebanco.Migrado(t), agora: inicio}
	relogio := func() time.Time { a.mu.Lock(); defer a.mu.Unlock(); return a.agora }
	a.ev = evento.Novo(a.pool, relogio)
	a.svc = compra.Novo(a.pool, relogio)
	return a
}

func (a *ambiente) avancar(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.agora = a.agora.Add(d)
}

// evento publica um evento de R$ 100,00 com a capacidade e o limite dados.
func (a *ambiente) evento(capacidade, limite int) int64 {
	a.t.Helper()
	ctx := context.Background()
	id, err := a.ev.Criar(ctx, evento.Formulario{
		Nome: "Formatura", Data: "2030-06-10T20:00", Local: "Salão", Preco: "100,00",
		Capacidade: strconv.Itoa(capacidade), LimitePorComprador: strconv.Itoa(limite),
		VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-01T00:00",
	})
	if err != nil {
		a.t.Fatal(err)
	}
	if err := a.ev.Publicar(ctx, id); err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *ambiente) link(eventoID int64) string {
	a.t.Helper()
	l, err := a.svc.GerarLink(context.Background(), eventoID, "contato", false)
	if err != nil {
		a.t.Fatal(err)
	}
	return l.Token
}

func pedido(cpf string, quantidade int) compra.Formulario {
	return compra.Formulario{
		Nome: "  Maria   da Silva ", CPF: cpf, Email: "maria@exemplo.com", Telefone: "(11) 99999-0000",
		Quantidade: strconv.Itoa(quantidade), Forma: compra.PixAVista,
	}
}

func (a *ambiente) comprar(eventoID int64, cpf string, quantidade int) (int64, error) {
	return a.svc.Comprar(context.Background(), a.link(eventoID), pedido(cpf, quantidade))
}

func (a *ambiente) ocupadas(eventoID int64) (n int) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), `SELECT coalesce(sum(quantidade), 0) FROM vendas
		WHERE evento_id = $1 AND status NOT IN ('rejeitada', 'expirada', 'cancelada')`, eventoID).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

func recusaGeral(t *testing.T, err error, quer string) {
	t.Helper()
	e, ok := errors.AsType[compra.Erros](err)
	if !ok || e["geral"] != quer {
		t.Fatalf("erro = %v %v; quer recusa %q", err, e, quer)
	}
}

func TestComprarCriaVendaPendente(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 4)
	ctx := context.Background()
	token := a.link(ev)
	f := pedido("529.982.247-25", 3)
	f.Forma, f.Parcelas, f.DiaPagamento = compra.PixParcelado, "3", "10"
	id, err := a.svc.Comprar(ctx, token, f)
	if err != nil {
		t.Fatal(err)
	}
	var nome, cpf, status, metodo string
	var total int64
	var parcelas, dia *int
	var link *int64
	if err := a.pool.QueryRow(ctx, `SELECT v.nome, c.cpf, v.status, v.metodo, v.valor_total_centavos,
		v.parcelas, v.dia_pagamento, v.link_de_compra_id
		FROM vendas v JOIN clientes c ON c.id = v.cliente_id WHERE v.id = $1`, id).Scan(
		&nome, &cpf, &status, &metodo, &total, &parcelas, &dia, &link); err != nil {
		t.Fatal(err)
	}
	if nome != "Maria da Silva" || cpf != "52998224725" || status != "pendente" || metodo != "pix" ||
		total != 30000 || *parcelas != 3 || *dia != 10 || link == nil {
		t.Fatalf("venda = %s %s %s %s %d %v %v %v", nome, cpf, status, metodo, total, parcelas, dia, link)
	}
	links, err := a.svc.ListarLinks(ctx, ev)
	if err != nil || len(links) != 1 || links[0].Situacao(inicio) != "usado" || *links[0].VendaID != id {
		t.Fatalf("links = %+v, %v", links, err)
	}
}

func TestFormasDePagamento(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 10)
	ctx := context.Background()
	casos := []struct {
		nome                  string
		forma                 compra.Forma
		parcelas, dia         string
		quer                  string // campo com erro; vazio: aceita
		querParcelas, querDia *int
	}{
		{"cartão ignora parcelas", compra.Cartao, "5", "10", "", nil, nil},
		{"pix à vista ignora parcelas", compra.PixAVista, "5", "10", "", ptr(1), nil},
		{"pix parcelado", compra.PixParcelado, "12", "31", "", ptr(12), ptr(31)},
		{"dia 4", compra.PixParcelado, "2", "4", "dia_pagamento", nil, nil},
		{"parcelado com 1", compra.PixParcelado, "1", "10", "parcelas", nil, nil},
		{"parcelado com 13", compra.PixParcelado, "13", "10", "parcelas", nil, nil},
		{"parcelado sem dia", compra.PixParcelado, "2", "", "dia_pagamento", nil, nil},
		{"dia 32", compra.PixParcelado, "2", "32", "dia_pagamento", nil, nil},
		{"forma desconhecida", "boleto", "", "", "forma", nil, nil},
	}
	for i, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			f := pedido(cpfs[i], 1)
			f.Forma, f.Parcelas, f.DiaPagamento = c.forma, c.parcelas, c.dia
			id, err := a.svc.Comprar(ctx, a.link(ev), f)
			if c.quer != "" {
				if e, ok := errors.AsType[compra.Erros](err); !ok || e[c.quer] == "" {
					t.Fatalf("erro = %v %v; quer erro em %s", err, e, c.quer)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var parcelas, dia *int
			if err := a.pool.QueryRow(ctx, "SELECT parcelas, dia_pagamento FROM vendas WHERE id = $1", id).Scan(&parcelas, &dia); err != nil {
				t.Fatal(err)
			}
			if !igual(parcelas, c.querParcelas) || !igual(dia, c.querDia) {
				t.Fatalf("parcelas = %v, dia = %v", parcelas, dia)
			}
		})
	}
}

func ptr(n int) *int { return &n }

func igual(a, b *int) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

func TestCamposInvalidos(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 10)
	token := a.link(ev)
	casos := []struct {
		campo string
		mudar func(*compra.Formulario)
	}{
		{"nome", func(f *compra.Formulario) { f.Nome = "   " }},
		{"cpf", func(f *compra.Formulario) { f.CPF = "111.111.111-11" }},
		{"email", func(f *compra.Formulario) { f.Email = "maria" }},
		{"email", func(f *compra.Formulario) { f.Email = "Maria <maria@exemplo.com>" }},
		{"telefone", func(f *compra.Formulario) { f.Telefone = "9999-0000" }},
		{"quantidade", func(f *compra.Formulario) { f.Quantidade = "0" }},
		{"quantidade", func(f *compra.Formulario) { f.Quantidade = "dois" }},
		// R$ 10,00 em 12 parcelas: abaixo do mínimo de R$ 1,00 por parcela.
		{"parcelas", func(f *compra.Formulario) { f.Forma, f.Parcelas, f.DiaPagamento = compra.PixParcelado, "12", "5" }},
	}
	// Para o caso do mínimo por parcela, um evento de R$ 10,00.
	barato, err := a.ev.Criar(context.Background(), evento.Formulario{
		Nome: "Barato", Data: "2030-06-10T20:00", Local: "Salão", Preco: "10,00", Capacidade: "10",
		LimitePorComprador: "10", VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-01T00:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ev.Publicar(context.Background(), barato); err != nil {
		t.Fatal(err)
	}
	for _, c := range casos {
		t.Run(c.campo, func(t *testing.T) {
			f := pedido(cpfs[0], 1)
			c.mudar(&f)
			tk := token
			if c.campo == "parcelas" {
				tk = a.link(barato)
			}
			_, err := a.svc.Comprar(context.Background(), tk, f)
			if e, ok := errors.AsType[compra.Erros](err); !ok || e[c.campo] == "" {
				t.Fatalf("erro = %v %v; quer erro em %s", err, e, c.campo)
			}
		})
	}
	// Formulário com erro não gasta o link.
	if _, err := a.svc.Comprar(context.Background(), token, pedido(cpfs[0], 1)); err != nil {
		t.Fatal(err)
	}
}

func TestLimitePorComprador(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 4)
	if _, err := a.comprar(ev, cpfs[0], 3); err != nil {
		t.Fatal(err)
	}
	_, err := a.comprar(ev, cpfs[0], 2)
	recusaGeral(t, err, "O limite é de 4 ingressos por comprador. Este CPF ainda pode comprar 1.")
	// Limite exato é aceito.
	if _, err := a.comprar(ev, cpfs[0], 1); err != nil {
		t.Fatal(err)
	}
	_, err = a.comprar(ev, cpfs[0], 1)
	recusaGeral(t, err, "O limite é de 4 ingressos por comprador. Este CPF ainda pode comprar 0.")
	// Outro CPF não é afetado.
	if _, err := a.comprar(ev, cpfs[1], 4); err != nil {
		t.Fatal(err)
	}
	// Pedido acima do limite já na primeira compra.
	_, err = a.comprar(ev, cpfs[2], 5)
	recusaGeral(t, err, "O limite é de 4 ingressos por comprador. Este CPF ainda pode comprar 4.")
}

func TestRecusaFicaNoLinkENaoOGasta(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 2)
	ctx := context.Background()
	token := a.link(ev)
	_, err := a.svc.Comprar(ctx, token, pedido(cpfs[0], 3))
	recusaGeral(t, err, "O limite é de 2 ingressos por comprador. Este CPF ainda pode comprar 2.")
	links, err := a.svc.ListarLinks(ctx, ev)
	if err != nil || links[0].UltimaRecusa == nil || *links[0].UltimaRecusa == "" || links[0].Situacao(inicio) != "aberto" {
		t.Fatalf("links = %+v, %v", links, err)
	}
	if _, err := a.svc.Comprar(ctx, token, pedido(cpfs[0], 2)); err != nil {
		t.Fatal(err)
	}
}

func TestVendasEncerradasLiberamOLimite(t *testing.T) {
	for _, status := range []string{"rejeitada", "expirada", "cancelada"} {
		t.Run(status, func(t *testing.T) {
			a := montar(t)
			ev := a.evento(100, 2)
			id, err := a.comprar(ev, cpfs[0], 2)
			if err != nil {
				t.Fatal(err)
			}
			_, err = a.comprar(ev, cpfs[0], 1)
			recusaGeral(t, err, "O limite é de 2 ingressos por comprador. Este CPF ainda pode comprar 0.")
			motivo := map[bool]any{true: "motivo", false: nil}[status == "rejeitada"]
			if _, err := a.pool.Exec(context.Background(),
				"UPDATE vendas SET status = $2, motivo_rejeicao = $3 WHERE id = $1", id, status, motivo); err != nil {
				t.Fatal(err)
			}
			if _, err := a.comprar(ev, cpfs[0], 2); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCapacidade(t *testing.T) {
	a := montar(t)
	ev := a.evento(5, 5)
	if _, err := a.comprar(ev, cpfs[0], 3); err != nil {
		t.Fatal(err)
	}
	_, err := a.comprar(ev, cpfs[1], 3)
	recusaGeral(t, err, "Restam apenas 2 ingressos para este evento.")
	if _, err := a.comprar(ev, cpfs[1], 2); err != nil {
		t.Fatal(err)
	}
	_, err = a.comprar(ev, cpfs[2], 1)
	recusaGeral(t, err, "Os ingressos deste evento esgotaram.")
}

// Vários links do mesmo CPF enviados ao mesmo tempo: só cabem 4.
func TestEnviosSimultaneosDoMesmoCPF(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 4)
	var tokens []string
	for range 10 {
		tokens = append(tokens, a.link(ev))
	}
	var wg sync.WaitGroup
	for _, tk := range tokens {
		wg.Go(func() {
			_, err := a.svc.Comprar(context.Background(), tk, pedido(cpfs[0], 1))
			if _, recusa := errors.AsType[compra.Erros](err); err != nil && !recusa {
				t.Errorf("erro inesperado: %v", err)
			}
		})
	}
	wg.Wait()
	if got := a.ocupadas(ev); got != 4 {
		t.Fatalf("CPF ficou com %d ingressos; o limite é 4", got)
	}
}

// Compradores diferentes ao mesmo tempo não passam da capacidade.
func TestEnviosSimultaneosNaoPassamDaCapacidade(t *testing.T) {
	a := montar(t)
	ev := a.evento(7, 2)
	var tokens []string
	for range len(cpfs) {
		tokens = append(tokens, a.link(ev))
	}
	var wg sync.WaitGroup
	for i, tk := range tokens {
		wg.Go(func() {
			_, err := a.svc.Comprar(context.Background(), tk, pedido(cpfs[i], 2))
			if _, recusa := errors.AsType[compra.Erros](err); err != nil && !recusa {
				t.Errorf("erro inesperado: %v", err)
			}
		})
	}
	wg.Wait()
	if got := a.ocupadas(ev); got > 7 {
		t.Fatalf("%d ingressos vendidos; a capacidade é 7", got)
	}
}

// O mesmo formulário enviado várias vezes, em sequência e ao mesmo tempo,
// cria uma única venda.
func TestReenvioNaoDuplica(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 10)
	token := a.link(ev)
	var wg sync.WaitGroup
	var mu sync.Mutex
	criadas := 0
	for range 8 {
		wg.Go(func() {
			_, err := a.svc.Comprar(context.Background(), token, pedido(cpfs[0], 1))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				criadas++
			case !errors.Is(err, compra.ErrLinkUsado):
				t.Errorf("erro inesperado: %v", err)
			}
		})
	}
	wg.Wait()
	if criadas != 1 || a.ocupadas(ev) != 1 {
		t.Fatalf("%d vendas criadas, %d ingressos", criadas, a.ocupadas(ev))
	}
	if _, err := a.svc.Comprar(context.Background(), token, pedido(cpfs[0], 1)); !errors.Is(err, compra.ErrLinkUsado) {
		t.Fatalf("erro = %v", err)
	}
	if _, err := a.svc.Abrir(context.Background(), token); !errors.Is(err, compra.ErrLinkUsado) {
		t.Fatalf("abrir link usado: %v", err)
	}
}

func TestLinksRecusados(t *testing.T) {
	ctx := context.Background()
	casos := []struct {
		nome    string
		prepara func(a *ambiente, ev int64) string
	}{
		{"desconhecido", func(a *ambiente, ev int64) string { return "123e4567-e89b-42d3-a456-426614174000" }},
		{"mal formado", func(a *ambiente, ev int64) string { return "nao-e-uuid" }},
		{"expirado", func(a *ambiente, ev int64) string {
			tk := a.link(ev)
			a.avancar(compra.Validade)
			return tk
		}},
		{"revogado", func(a *ambiente, ev int64) string {
			l, err := a.svc.GerarLink(ctx, ev, "", false)
			if err != nil {
				a.t.Fatal(err)
			}
			if _, err := a.svc.RevogarLink(ctx, l.ID); err != nil {
				a.t.Fatal(err)
			}
			return l.Token
		}},
		{"evento em rascunho", func(a *ambiente, ev int64) string {
			tk := a.link(ev)
			if err := a.ev.VoltarParaRascunho(ctx, ev); err != nil {
				a.t.Fatal(err)
			}
			return tk
		}},
		{"antes do período", func(a *ambiente, ev int64) string {
			tk := a.link(ev)
			a.avancar(-30 * 24 * time.Hour)
			return tk
		}},
		{"depois do período", func(a *ambiente, ev int64) string {
			tk := a.link(ev)
			a.mu.Lock()
			a.agora = time.Date(2030, 6, 1, 0, 1, 0, 0, evento.Fuso)
			a.mu.Unlock()
			return tk
		}},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			a := montar(t)
			ev := a.evento(100, 10)
			tk := c.prepara(a, ev)
			if _, err := a.svc.Abrir(ctx, tk); !errors.Is(err, compra.ErrLinkInvalido) {
				t.Fatalf("abrir: %v", err)
			}
			if _, err := a.svc.Comprar(ctx, tk, pedido(cpfs[0], 1)); !errors.Is(err, compra.ErrLinkInvalido) {
				t.Fatalf("comprar: %v", err)
			}
			if a.ocupadas(ev) != 0 {
				t.Fatal("criou venda")
			}
		})
	}
}

func TestGerarERevogarLink(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	rascunho, err := a.ev.Criar(ctx, evento.Formulario{Nome: "Rascunho"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.GerarLink(ctx, rascunho, "", false); !errors.As(err, new(compra.Recusa)) {
		t.Fatalf("link de rascunho: %v", err)
	}
	ev := a.evento(100, 10)
	l, err := a.svc.GerarLink(ctx, ev, "  João   do 3º B ", false)
	if err != nil {
		t.Fatal(err)
	}
	if l.Apelido != "João do 3º B" || !l.ValidoAte.Equal(inicio.Add(compra.Validade)) || l.Situacao(inicio) != "aberto" {
		t.Fatalf("link = %+v", l)
	}
	if _, err := a.svc.Abrir(ctx, l.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Comprar(ctx, l.Token, pedido(cpfs[0], 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.RevogarLink(ctx, l.ID); !errors.As(err, new(compra.Recusa)) {
		t.Fatalf("revogar usado: %v", err)
	}
	if _, err := a.svc.RevogarLink(ctx, 999); !errors.Is(err, compra.ErrNaoEncontrado) {
		t.Fatalf("revogar inexistente: %v", err)
	}
	// Depois do fim das vendas, não gera.
	a.avancar(200 * 24 * time.Hour)
	if _, err := a.svc.GerarLink(ctx, ev, "", false); !errors.As(err, new(compra.Recusa)) {
		t.Fatalf("link depois das vendas: %v", err)
	}
}

// Os dias 1 a 4 só pelo link que os permite (ADR 0011).
func TestDiaMinimoDePagamento(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 10)
	ctx := context.Background()
	parcelado := func(cpf, dia string) compra.Formulario {
		f := pedido(cpf, 1)
		f.Forma, f.Parcelas, f.DiaPagamento = compra.PixParcelado, "3", dia
		return f
	}

	comum := a.link(ev)
	if ab, err := a.svc.Abrir(ctx, comum); err != nil || ab.DiaMinimo != 5 {
		t.Fatalf("abrir = %+v, %v", ab, err)
	}
	_, err := a.svc.Comprar(ctx, comum, parcelado(cpfs[0], "4"))
	if e, ok := errors.AsType[compra.Erros](err); !ok || e["dia_pagamento"] != "Escolha um dia de 5 a 31." {
		t.Fatalf("dia 4 no link comum: %v %v", err, e)
	}
	if _, err := a.svc.Comprar(ctx, comum, parcelado(cpfs[0], "5")); err != nil {
		t.Fatalf("dia 5 no link comum: %v", err)
	}

	l, err := a.svc.GerarLink(ctx, ev, "combinado", true)
	if err != nil || !l.PermiteDiasIniciais {
		t.Fatalf("link = %+v, %v", l, err)
	}
	if ab, err := a.svc.Abrir(ctx, l.Token); err != nil || ab.DiaMinimo != 1 {
		t.Fatalf("abrir = %+v, %v", ab, err)
	}
	id, err := a.svc.Comprar(ctx, l.Token, parcelado(cpfs[1], "1"))
	if err != nil {
		t.Fatalf("dia 1 no link que permite: %v", err)
	}
	var dia int
	if err := a.pool.QueryRow(ctx, "SELECT dia_pagamento FROM vendas WHERE id = $1", id).Scan(&dia); err != nil || dia != 1 {
		t.Fatalf("dia = %d, %v", dia, err)
	}
}
