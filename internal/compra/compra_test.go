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

// formEvento é um evento com pacote de R$ 500,00 e extra de R$ 50,00.
func formEvento(capacidade, noPacote, limite int) evento.Formulario {
	return evento.Formulario{
		Nome: "Formatura", Data: "2030-06-10T20:00", Local: "Salão",
		PrecoPacote: "500,00", IngressosNoPacote: strconv.Itoa(noPacote), PrecoExtra: "50,00",
		Capacidade: strconv.Itoa(capacidade), LimitePorComprador: strconv.Itoa(limite),
		VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-01T00:00",
	}
}

// evento publica um evento com pacote de R$ 500,00 (noPacote ingressos) e
// extra de R$ 50,00, com a capacidade e o limite de extras dados.
func (a *ambiente) evento(capacidade, noPacote, limite int) int64 {
	a.t.Helper()
	return a.publicar(formEvento(capacidade, noPacote, limite))
}

func (a *ambiente) publicar(f evento.Formulario) int64 {
	a.t.Helper()
	ctx := context.Background()
	id, err := a.ev.Criar(ctx, f)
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

// pedido é o formulário do pacote com os extras dados (0: só o pacote).
func pedido(cpf string, extras int) compra.Formulario {
	return compra.Formulario{
		Nome: "  Maria   da Silva ", CPF: cpf, Email: "maria@exemplo.com", Telefone: "(11) 99999-0000",
		QuerExtras: extras > 0, Extras: strconv.Itoa(extras), Forma: compra.PixAVista,
	}
}

// comprar compra o pacote com os extras dados por um link novo.
func (a *ambiente) comprar(eventoID int64, cpf string, extras int) (int64, error) {
	return a.svc.Comprar(context.Background(), a.link(eventoID), pedido(cpf, extras))
}

// pagar põe a venda como parcelando, como depois do 1º pagamento.
func (a *ambiente) pagar(vendaID int64) {
	a.t.Helper()
	if _, err := a.pool.Exec(context.Background(), "UPDATE vendas SET status = 'parcelando' WHERE id = $1", vendaID); err != nil {
		a.t.Fatal(err)
	}
}

// pacotePago compra o pacote (com os extras dados) e o põe como parcelando.
func (a *ambiente) pacotePago(eventoID int64, cpf string, extras int) int64 {
	a.t.Helper()
	id, err := a.comprar(eventoID, cpf, extras)
	if err != nil {
		a.t.Fatal(err)
	}
	a.pagar(id)
	return id
}

func (a *ambiente) linkDeExtras(vendaPacote int64) string {
	a.t.Helper()
	l, err := a.svc.GerarLinkDeExtras(context.Background(), vendaPacote, false)
	if err != nil {
		a.t.Fatal(err)
	}
	return l.Token
}

func soExtras(extras int) compra.Formulario {
	return compra.Formulario{Extras: strconv.Itoa(extras), Forma: compra.PixAVista}
}

// comprarExtras compra extras por um link de extras novo.
func (a *ambiente) comprarExtras(vendaPacote int64, extras int) (int64, error) {
	return a.svc.Comprar(context.Background(), a.linkDeExtras(vendaPacote), soExtras(extras))
}

// extrasDoCPF soma os extras das vendas ativas do CPF no evento.
func (a *ambiente) extrasDoCPF(eventoID int64, cpf string) (n int) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), `SELECT coalesce(sum(v.quantidade_extras), 0) FROM vendas v
		JOIN clientes c ON c.id = v.cliente_id WHERE v.evento_id = $1 AND c.cpf = $2
		AND v.status NOT IN ('rejeitada', 'expirada', 'cancelada')`, eventoID, cpf).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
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
	ev := a.evento(100, 3, 4)
	ctx := context.Background()
	token := a.link(ev)
	f := pedido("529.982.247-25", 2)
	f.Forma, f.Parcelas, f.DiaPagamento = compra.PixParcelado, "3", "10"
	id, err := a.svc.Comprar(ctx, token, f)
	if err != nil {
		t.Fatal(err)
	}
	var nome, cpf, status, metodo, tipo string
	var total, pacote, extra int64
	var parcelas, dia *int
	var link, vendaPacote *int64
	var noPacote, extras, quantidade int
	if err := a.pool.QueryRow(ctx, `SELECT v.nome, c.cpf, v.status, v.metodo, v.valor_total_centavos,
		v.parcelas, v.dia_pagamento, v.link_de_compra_id, v.tipo, v.preco_pacote_centavos,
		v.ingressos_no_pacote, v.preco_extra_centavos, v.quantidade_extras, v.quantidade, v.venda_pacote_id
		FROM vendas v JOIN clientes c ON c.id = v.cliente_id WHERE v.id = $1`, id).Scan(
		&nome, &cpf, &status, &metodo, &total, &parcelas, &dia, &link, &tipo, &pacote,
		&noPacote, &extra, &extras, &quantidade, &vendaPacote); err != nil {
		t.Fatal(err)
	}
	if nome != "Maria da Silva" || cpf != "52998224725" || status != "pendente" || metodo != "pix" ||
		*parcelas != 3 || *dia != 10 || link == nil {
		t.Fatalf("venda = %s %s %s %s %v %v %v", nome, cpf, status, metodo, parcelas, dia, link)
	}
	// Pacote de R$ 500,00 com 3 ingressos + 2 extras de R$ 50,00.
	if tipo != "pacote" || pacote != 50000 || noPacote != 3 || extra != 5000 || extras != 2 ||
		quantidade != 5 || total != 60000 || vendaPacote != nil {
		t.Fatalf("preços = %s %d %d %d %d %d %d %v", tipo, pacote, noPacote, extra, extras, quantidade, total, vendaPacote)
	}
	links, err := a.svc.ListarLinks(ctx, ev)
	if err != nil || len(links) != 1 || links[0].Situacao(inicio) != "usado" || *links[0].VendaID != id {
		t.Fatalf("links = %+v, %v", links, err)
	}
}

func TestFormasDePagamento(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 1, 10)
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
			f := pedido(cpfs[i], 0)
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
	ev := a.evento(100, 1, 10)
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
		{"extras", func(f *compra.Formulario) { f.QuerExtras, f.Extras = true, "0" }},
		{"extras", func(f *compra.Formulario) { f.QuerExtras, f.Extras = true, "dois" }},
		{"extras", func(f *compra.Formulario) { f.QuerExtras, f.Extras = true, "" }},
		// Pacote de R$ 10,00 em 12 parcelas: abaixo do mínimo de R$ 1,00 por parcela.
		{"parcelas", func(f *compra.Formulario) { f.Forma, f.Parcelas, f.DiaPagamento = compra.PixParcelado, "12", "5" }},
	}
	barato := a.publicar(eventoBarato())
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
	// Formulário com erro não gasta o link. Sem a caixa marcada, o campo dos
	// extras é ignorado.
	f := pedido(cpfs[0], 0)
	f.Extras = "dois"
	id, err := a.svc.Comprar(context.Background(), token, f)
	if err != nil {
		t.Fatal(err)
	}
	var extras int
	if err := a.pool.QueryRow(context.Background(), "SELECT quantidade_extras FROM vendas WHERE id = $1", id).Scan(&extras); err != nil || extras != 0 {
		t.Fatalf("extras = %d, %v", extras, err)
	}
}

// eventoBarato tem pacote de R$ 10,00 e extra de R$ 1,00.
func eventoBarato() evento.Formulario {
	f := formEvento(10, 1, 9)
	f.PrecoPacote, f.PrecoExtra = "10,00", "1,00"
	return f
}

// O total (pacote + extras) é parcelado junto, com mínimo de R$ 1,00 por parcela.
func TestMinimoPorParcelaComExtras(t *testing.T) {
	a := montar(t)
	ev := a.publicar(eventoBarato())
	parcelado := func(cpf string, extras int) compra.Formulario {
		f := pedido(cpf, extras)
		f.Forma, f.Parcelas, f.DiaPagamento = compra.PixParcelado, "12", "10"
		return f
	}
	// R$ 11,00 em 12: abaixo do mínimo.
	_, err := a.svc.Comprar(context.Background(), a.link(ev), parcelado(cpfs[0], 1))
	if e, ok := errors.AsType[compra.Erros](err); !ok || e["parcelas"] == "" {
		t.Fatalf("erro = %v %v", err, e)
	}
	// R$ 12,00 em 12: R$ 1,00 cada.
	id, err := a.svc.Comprar(context.Background(), a.link(ev), parcelado(cpfs[0], 2))
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	if err := a.pool.QueryRow(context.Background(), "SELECT valor_total_centavos FROM vendas WHERE id = $1", id).Scan(&total); err != nil || total != 1200 {
		t.Fatalf("total = %d, %v", total, err)
	}
}

func TestPacoteUnicoPorCPF(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 3, 10)
	if _, err := a.comprar(ev, cpfs[0], 0); err != nil {
		t.Fatal(err)
	}
	_, err := a.comprar(ev, cpfs[0], 0)
	recusaGeral(t, err, compra.MsgJaTemPacote)
	_, err = a.comprar(ev, cpfs[0], 2)
	recusaGeral(t, err, compra.MsgJaTemPacote)
	// Outro CPF compra; o mesmo CPF compra em outro evento.
	if _, err := a.comprar(ev, cpfs[1], 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.comprar(a.evento(100, 3, 10), cpfs[0], 0); err != nil {
		t.Fatal(err)
	}
}

// Brindes e extras contam no limite? Só os extras.
func TestLimiteContaSoOsExtras(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 5, 4)
	// Pacote de 5 ingressos com o limite cheio de extras: 9 ingressos.
	pacote, err := a.comprar(ev, cpfs[0], 4)
	if err != nil {
		t.Fatal(err)
	}
	a.pagar(pacote)
	_, err = a.comprarExtras(pacote, 1)
	recusaGeral(t, err, "O limite é de 4 ingressos extras por comprador. Este CPF ainda pode comprar 0.")
	// Pedido acima do limite já no pacote.
	_, err = a.comprar(ev, cpfs[1], 5)
	recusaGeral(t, err, "O limite é de 4 ingressos extras por comprador. Este CPF ainda pode comprar 4.")
}

func TestLimiteSomaOsExtrasDeTodasAsVendas(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 3, 4)
	pacote := a.pacotePago(ev, cpfs[0], 1)
	if _, err := a.comprarExtras(pacote, 1); err != nil {
		t.Fatal(err)
	}
	_, err := a.comprarExtras(pacote, 3)
	recusaGeral(t, err, "O limite é de 4 ingressos extras por comprador. Este CPF ainda pode comprar 2.")
	// Limite exato é aceito.
	if _, err := a.comprarExtras(pacote, 2); err != nil {
		t.Fatal(err)
	}
	_, err = a.comprarExtras(pacote, 1)
	recusaGeral(t, err, "O limite é de 4 ingressos extras por comprador. Este CPF ainda pode comprar 0.")
	if got := a.extrasDoCPF(ev, cpfs[0]); got != 4 {
		t.Fatalf("extras = %d", got)
	}
}

func TestRecusaFicaNoLinkENaoOGasta(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 1, 2)
	ctx := context.Background()
	token := a.link(ev)
	_, err := a.svc.Comprar(ctx, token, pedido(cpfs[0], 3))
	recusaGeral(t, err, "O limite é de 2 ingressos extras por comprador. Este CPF ainda pode comprar 2.")
	links, err := a.svc.ListarLinks(ctx, ev)
	if err != nil || links[0].UltimaRecusa == nil || *links[0].UltimaRecusa == "" || links[0].Situacao(inicio) != "aberto" {
		t.Fatalf("links = %+v, %v", links, err)
	}
	if _, err := a.svc.Comprar(ctx, token, pedido(cpfs[0], 2)); err != nil {
		t.Fatal(err)
	}
}

func TestPacoteEncerradoLiberaOCPF(t *testing.T) {
	for _, status := range []string{"rejeitada", "expirada", "cancelada"} {
		t.Run(status, func(t *testing.T) {
			a := montar(t)
			ev := a.evento(100, 2, 2)
			id, err := a.comprar(ev, cpfs[0], 2)
			if err != nil {
				t.Fatal(err)
			}
			_, err = a.comprar(ev, cpfs[0], 0)
			recusaGeral(t, err, compra.MsgJaTemPacote)
			motivo := map[bool]any{true: "motivo", false: nil}[status == "rejeitada"]
			if _, err := a.pool.Exec(context.Background(),
				"UPDATE vendas SET status = $2, motivo_rejeicao = $3 WHERE id = $1", id, status, motivo); err != nil {
				t.Fatal(err)
			}
			// Pacote e limite de extras liberados.
			if _, err := a.comprar(ev, cpfs[0], 2); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A capacidade conta todos os ingressos: do comprador, brindes e extras.
func TestCapacidade(t *testing.T) {
	a := montar(t)
	ev := a.evento(10, 3, 7)
	if _, err := a.comprar(ev, cpfs[0], 2); err != nil { // 5
		t.Fatal(err)
	}
	_, err := a.comprar(ev, cpfs[1], 3)
	recusaGeral(t, err, "Restam apenas 5 ingressos para este evento: o pacote e até 2 extras.")
	if _, err := a.comprar(ev, cpfs[1], 0); err != nil { // 8
		t.Fatal(err)
	}
	_, err = a.comprar(ev, cpfs[2], 0)
	recusaGeral(t, err, "Restam apenas 2 ingressos para este evento, menos que os 3 do pacote.")
}

func TestCapacidadeSoPacoteESoExtras(t *testing.T) {
	a := montar(t)
	ev := a.evento(9, 3, 6)
	p0 := a.pacotePago(ev, cpfs[0], 0)                   // 3
	if _, err := a.comprar(ev, cpfs[1], 0); err != nil { // 6
		t.Fatal(err)
	}
	_, err := a.comprar(ev, cpfs[2], 1)
	recusaGeral(t, err, "Restam apenas 3 ingressos para este evento: só o pacote, sem extras.")
	_, err = a.comprarExtras(p0, 4)
	recusaGeral(t, err, "Restam apenas 3 ingressos para este evento.")
	if _, err := a.comprarExtras(p0, 3); err != nil { // 9
		t.Fatal(err)
	}
	_, err = a.comprar(ev, cpfs[2], 0)
	recusaGeral(t, err, "Os ingressos deste evento esgotaram.")
}

// Vários links do mesmo CPF enviados ao mesmo tempo: um pacote só.
func TestEnviosSimultaneosDoMesmoCPF(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 3, 4)
	var tokens []string
	for range 10 {
		tokens = append(tokens, a.link(ev))
	}
	var wg sync.WaitGroup
	for _, tk := range tokens {
		wg.Go(func() {
			_, err := a.svc.Comprar(context.Background(), tk, pedido(cpfs[0], 1))
			if e, recusa := errors.AsType[compra.Erros](err); err != nil && (!recusa || e["geral"] != compra.MsgJaTemPacote) {
				t.Errorf("erro inesperado: %v %v", err, e)
			}
		})
	}
	wg.Wait()
	if got := a.ocupadas(ev); got != 4 {
		t.Fatalf("CPF ficou com %d ingressos; queria um pacote de 3 + 1 extra", got)
	}
}

// Vários links de extras do mesmo pacote enviados ao mesmo tempo: só cabem 4.
func TestExtrasSimultaneosNaoPassamDoLimite(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 3, 4)
	pacote := a.pacotePago(ev, cpfs[0], 0)
	var tokens []string
	for range 10 {
		tokens = append(tokens, a.linkDeExtras(pacote))
	}
	var wg sync.WaitGroup
	for _, tk := range tokens {
		wg.Go(func() {
			_, err := a.svc.Comprar(context.Background(), tk, soExtras(1))
			if _, recusa := errors.AsType[compra.Erros](err); err != nil && !recusa {
				t.Errorf("erro inesperado: %v", err)
			}
		})
	}
	wg.Wait()
	if got := a.extrasDoCPF(ev, cpfs[0]); got != 4 {
		t.Fatalf("CPF ficou com %d extras; o limite é 4", got)
	}
}

// Extras de vários compradores ao mesmo tempo não passam da capacidade.
func TestExtrasSimultaneosNaoPassamDaCapacidade(t *testing.T) {
	a := montar(t)
	ev := a.evento(25, 1, 5)
	var tokens []string
	for i := range cpfs {
		tokens = append(tokens, a.linkDeExtras(a.pacotePago(ev, cpfs[i], 0))) // 10 ocupados
	}
	var wg sync.WaitGroup
	for _, tk := range tokens {
		wg.Go(func() {
			_, err := a.svc.Comprar(context.Background(), tk, soExtras(2))
			if _, recusa := errors.AsType[compra.Erros](err); err != nil && !recusa {
				t.Errorf("erro inesperado: %v", err)
			}
		})
	}
	wg.Wait()
	if got := a.ocupadas(ev); got > 25 {
		t.Fatalf("%d ingressos vendidos; a capacidade é 25", got)
	}
}

// Compradores diferentes ao mesmo tempo não passam da capacidade.
func TestEnviosSimultaneosNaoPassamDaCapacidade(t *testing.T) {
	a := montar(t)
	ev := a.evento(7, 2, 2)
	var tokens []string
	for range len(cpfs) {
		tokens = append(tokens, a.link(ev))
	}
	var wg sync.WaitGroup
	for i, tk := range tokens {
		wg.Go(func() {
			_, err := a.svc.Comprar(context.Background(), tk, pedido(cpfs[i], 1))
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
	ev := a.evento(100, 1, 10)
	token := a.link(ev)
	var wg sync.WaitGroup
	var mu sync.Mutex
	criadas := 0
	for range 8 {
		wg.Go(func() {
			_, err := a.svc.Comprar(context.Background(), token, pedido(cpfs[0], 0))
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
	if _, err := a.svc.Comprar(context.Background(), token, pedido(cpfs[0], 0)); !errors.Is(err, compra.ErrLinkUsado) {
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
			ev := a.evento(100, 1, 10)
			tk := c.prepara(a, ev)
			if _, err := a.svc.Abrir(ctx, tk); !errors.Is(err, compra.ErrLinkInvalido) {
				t.Fatalf("abrir: %v", err)
			}
			if _, err := a.svc.Comprar(ctx, tk, pedido(cpfs[0], 0)); !errors.Is(err, compra.ErrLinkInvalido) {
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
	ev := a.evento(100, 1, 10)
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
	ev := a.evento(100, 1, 10)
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

func TestLinkDeExtras(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 3, 4)
	ctx := context.Background()
	pacote, err := a.comprar(ev, cpfs[0], 1)
	if err != nil {
		t.Fatal(err)
	}
	// Só depois do 1º pagamento: pendente, aguardando e inadimplente recusam.
	for _, st := range []string{"pendente", "aguardando_pagamento", "inadimplente"} {
		if _, err := a.pool.Exec(ctx, "UPDATE vendas SET status = $2 WHERE id = $1", pacote, st); err != nil {
			t.Fatal(err)
		}
		if _, err := a.svc.GerarLinkDeExtras(ctx, pacote, false); !errors.As(err, new(compra.Recusa)) {
			t.Fatalf("link de extras com pacote %s: %v", st, err)
		}
	}
	if _, err := a.pool.Exec(ctx, "UPDATE vendas SET status = 'paga' WHERE id = $1", pacote); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.GerarLinkDeExtras(ctx, 999, false); !errors.Is(err, compra.ErrNaoEncontrado) {
		t.Fatalf("venda inexistente: %v", err)
	}
	l, err := a.svc.GerarLinkDeExtras(ctx, pacote, true)
	if err != nil || l.VendaPacoteID == nil || *l.VendaPacoteID != pacote || *l.Comprador != "Maria da Silva" {
		t.Fatalf("link = %+v, %v", l, err)
	}
	ab, err := a.svc.Abrir(ctx, l.Token)
	if err != nil || !ab.Extras || ab.Comprador != "Maria" || ab.DiaMinimo != 1 {
		t.Fatalf("abrir = %+v, %v", ab, err)
	}
	// O comprador mudou o e-mail numa compra em outro evento: a venda de
	// extras leva os dados mais recentes do cliente.
	outro := pedido(cpfs[0], 0)
	outro.Email = "maria.nova@exemplo.com"
	if _, err := a.svc.Comprar(ctx, a.link(a.evento(100, 1, 1)), outro); err != nil {
		t.Fatal(err)
	}
	// Os dados do formulário são ignorados no link de extras.
	f := pedido(cpfs[1], 0)
	f.Extras, f.Forma, f.Parcelas, f.DiaPagamento = "2", compra.PixParcelado, "2", "1"
	id, err := a.svc.Comprar(ctx, l.Token, f)
	if err != nil {
		t.Fatal(err)
	}
	var tipo, cpf, email string
	var vendaPacote *int64
	var precoPacote, total int64
	var noPacote, extras, quantidade, dia int
	if err := a.pool.QueryRow(ctx, `SELECT v.tipo, c.cpf, v.email, v.venda_pacote_id, v.preco_pacote_centavos,
		v.ingressos_no_pacote, v.quantidade_extras, v.quantidade, v.valor_total_centavos, v.dia_pagamento
		FROM vendas v JOIN clientes c ON c.id = v.cliente_id WHERE v.id = $1`, id).Scan(
		&tipo, &cpf, &email, &vendaPacote, &precoPacote, &noPacote, &extras, &quantidade, &total, &dia); err != nil {
		t.Fatal(err)
	}
	if tipo != "extras" || cpf != cpfs[0] || email != "maria.nova@exemplo.com" || *vendaPacote != pacote ||
		precoPacote != 0 || noPacote != 0 || extras != 2 || quantidade != 2 || total != 10000 || dia != 1 {
		t.Fatalf("venda = %s %s %s %v %d %d %d %d %d %d", tipo, cpf, email, vendaPacote, precoPacote,
			noPacote, extras, quantidade, total, dia)
	}
	// Uso único.
	if _, err := a.svc.Comprar(ctx, l.Token, soExtras(1)); !errors.Is(err, compra.ErrLinkUsado) {
		t.Fatalf("reuso: %v", err)
	}
	// A partir da venda de extras não se gera link.
	a.pagar(id)
	if _, err := a.svc.GerarLinkDeExtras(ctx, id, false); !errors.As(err, new(compra.Recusa)) {
		t.Fatalf("link a partir de extras: %v", err)
	}
	// Extras sem quantidade.
	_, err = a.svc.Comprar(ctx, a.linkDeExtras(pacote), soExtras(0))
	if e, ok := errors.AsType[compra.Erros](err); !ok || e["extras"] == "" {
		t.Fatalf("zero extras: %v %v", err, e)
	}
	links, err := a.svc.ListarLinks(ctx, ev)
	if err != nil || len(links) < 3 {
		t.Fatalf("links = %+v, %v", links, err)
	}
}

// Pacote encerrado depois de gerado o link: o link de extras não abre.
func TestLinkDeExtrasSemPacoteAtivo(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 3, 4)
	ctx := context.Background()
	pacote := a.pacotePago(ev, cpfs[0], 0)
	tk := a.linkDeExtras(pacote)
	if _, err := a.pool.Exec(ctx, `UPDATE vendas SET status = 'cancelada', cancelada_em = now(),
		motivo_cancelamento = 'teste' WHERE id = $1`, pacote); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Abrir(ctx, tk); !errors.Is(err, compra.ErrLinkInvalido) {
		t.Fatalf("abrir: %v", err)
	}
	if _, err := a.svc.Comprar(ctx, tk, soExtras(1)); !errors.Is(err, compra.ErrLinkInvalido) {
		t.Fatalf("comprar: %v", err)
	}
	if _, err := a.svc.GerarLinkDeExtras(ctx, pacote, false); !errors.As(err, new(compra.Recusa)) {
		t.Fatalf("gerar: %v", err)
	}
	if got := a.extrasDoCPF(ev, cpfs[0]); got != 0 {
		t.Fatalf("extras = %d", got)
	}
}

// A venda guarda a cópia dos preços: mudar o evento não altera as vendas.
func TestMudarPrecoNaoAlteraVendas(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 3, 4)
	ctx := context.Background()
	antiga, err := a.comprar(ev, cpfs[0], 2)
	if err != nil {
		t.Fatal(err)
	}
	f := formEvento(100, 2, 4)
	f.PrecoPacote, f.PrecoExtra = "600,00", "80,00"
	if err := a.ev.Atualizar(ctx, ev, f); err != nil {
		t.Fatal(err)
	}
	nova, err := a.comprar(ev, cpfs[1], 2)
	if err != nil {
		t.Fatal(err)
	}
	ler := func(id int64) (pacote, extra, total int64, noPacote, quantidade int) {
		if err := a.pool.QueryRow(ctx, `SELECT preco_pacote_centavos, preco_extra_centavos, valor_total_centavos,
			ingressos_no_pacote, quantidade FROM vendas WHERE id = $1`, id).Scan(
			&pacote, &extra, &total, &noPacote, &quantidade); err != nil {
			t.Fatal(err)
		}
		return
	}
	if p, e, tot, n, q := ler(antiga); p != 50000 || e != 5000 || tot != 60000 || n != 3 || q != 5 {
		t.Fatalf("venda antiga = %d %d %d %d %d", p, e, tot, n, q)
	}
	if p, e, tot, n, q := ler(nova); p != 60000 || e != 8000 || tot != 76000 || n != 2 || q != 4 {
		t.Fatalf("venda nova = %d %d %d %d %d", p, e, tot, n, q)
	}
}

// O banco confere a mesma conta de venda.Precos.
func TestBancoConfereOTotal(t *testing.T) {
	a := montar(t)
	ev := a.evento(100, 3, 4)
	id, err := a.comprar(ev, cpfs[0], 2)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, mudanca := range []string{
		"valor_total_centavos = valor_total_centavos + 1",
		"quantidade = quantidade + 1",
		"tipo = 'extras'",
		"preco_pacote_centavos = 0, valor_total_centavos = 10000",
	} {
		if _, err := a.pool.Exec(ctx, "UPDATE vendas SET "+mudanca+" WHERE id = $1", id); err == nil {
			t.Errorf("banco aceitou %s", mudanca)
		}
	}
}
