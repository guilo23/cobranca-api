package sincronizacao_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/planilha"
	"github.com/guilo23/cobranca-api/internal/sincronizacao"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

var agora = time.Date(2030, 1, 15, 12, 0, 0, 0, evento.Fuso)

const (
	cpfA = "52998224725"
	cpfB = "11144477735"
	cpfC = "01234567890"

	planilhaA = "planilha-aaaaaaaaaaaaaaaa"
	planilhaB = "planilha-bbbbbbbbbbbbbbbb"
)

var cabecalho = []string{"id", "nome", "cpf", "email", "telefone", "quantidade", "valor_total", "metodo", "parcelas", "dia_pagamento"}

// falsa é a planilha em memória, uma por ID.
type falsa struct {
	mu     sync.Mutex
	linhas map[string][]map[string]string
	erro   error
}

func (f *falsa) Ler(_ context.Context, id string) ([][]planilha.Celula, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.erro != nil {
		return nil, f.erro
	}
	var out [][]planilha.Celula
	var topo []planilha.Celula
	for _, c := range cabecalho {
		topo = append(topo, planilha.Celula{Texto: c})
	}
	out = append(out, topo)
	for _, l := range f.linhas[id] {
		var r []planilha.Celula
		for _, c := range cabecalho {
			r = append(r, planilha.Celula{Texto: l[c]})
		}
		out = append(out, r)
	}
	return out, nil
}

// linha monta uma linha válida de Pix à vista com ingressos de R$ 100.
func linha(id, cpf string, qtd int) map[string]string {
	return map[string]string{
		"id": id, "nome": "Pessoa " + id, "cpf": cpf, "email": "p@exemplo.com", "telefone": "11999990000",
		"quantidade": strconv.Itoa(qtd), "valor_total": strconv.Itoa(qtd * 100), "metodo": "pix",
	}
}

func com(l map[string]string, pares ...string) map[string]string {
	for i := 0; i < len(pares); i += 2 {
		l[pares[i]] = pares[i+1]
	}
	return l
}

type ambiente struct {
	t       *testing.T
	pool    *pgxpool.Pool
	eventos *evento.Servico
	sinc    *sincronizacao.Servico
	folha   *falsa
	id      int64
}

func formulario(planilhaID string, capacidade, limite int) evento.Formulario {
	return evento.Formulario{
		Nome: "Festa", Data: "2030-06-10T20:00", Local: "Salão", Preco: "100,00",
		Capacidade: strconv.Itoa(capacidade), LimitePorComprador: strconv.Itoa(limite),
		VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-01T00:00", Planilha: planilhaID,
	}
}

func montar(t *testing.T, capacidade, limite int) *ambiente {
	t.Helper()
	pool := testebanco.Migrado(t)
	a := &ambiente{t: t, pool: pool, folha: &falsa{linhas: map[string][]map[string]string{}}}
	a.eventos = evento.Novo(pool, func() time.Time { return agora })
	a.sinc = sincronizacao.Novo(pool, a.folha, func() time.Time { return agora })
	a.id = a.publicar(formulario(planilhaA, capacidade, limite))
	return a
}

func (a *ambiente) publicar(f evento.Formulario) int64 {
	a.t.Helper()
	id, err := a.eventos.Criar(context.Background(), f)
	if err != nil {
		a.t.Fatal(err)
	}
	if err := a.eventos.Publicar(context.Background(), id); err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *ambiente) planilha(linhas ...map[string]string) {
	a.folha.mu.Lock()
	defer a.folha.mu.Unlock()
	a.folha.linhas[planilhaA] = linhas
}

func (a *ambiente) sincronizar() sincronizacao.Resumo {
	a.t.Helper()
	r, err := a.sinc.SincronizarEvento(context.Background(), a.id, sincronizacao.Manual)
	if err != nil {
		a.t.Fatal(err)
	}
	return r
}

func (a *ambiente) esperar(quer sincronizacao.Resumo) {
	a.t.Helper()
	if got := a.sincronizar(); got != quer {
		a.t.Fatalf("resumo = %+v; quer %+v; erros: %v", got, quer, a.situacao().Erros)
	}
}

func (a *ambiente) texto(sql string, args ...any) (s string) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		a.t.Fatal(err)
	}
	return s
}

// vendas resume as vendas como "id:status:quantidade".
func (a *ambiente) vendas() string {
	return a.texto(`SELECT coalesce(string_agg(linha_id || ':' || status || ':' || quantidade, ' ' ORDER BY id), '') FROM vendas`)
}

func (a *ambiente) executar(sql string) {
	a.t.Helper()
	if _, err := a.pool.Exec(context.Background(), sql); err != nil {
		a.t.Fatal(err)
	}
}

func (a *ambiente) situacao() sincronizacao.Situacao {
	a.t.Helper()
	s, err := sincronizacao.Painel(context.Background(), a.pool)
	if err != nil {
		a.t.Fatal(err)
	}
	i := slices.IndexFunc(s, func(s sincronizacao.Situacao) bool { return s.EventoID == a.id })
	return s[i]
}

type R = sincronizacao.Resumo

func TestReimportarNaoDuplica(t *testing.T) {
	a := montar(t, 100, 10)
	a.planilha(linha("1", cpfA, 2), com(linha("2", cpfB, 1), "metodo", "Cartão", "parcelas", "lixo"),
		com(linha("3", cpfC, 3), "parcelas", "3", "dia_pagamento", "31"))
	a.esperar(R{Novas: 3})
	a.esperar(R{})
	// Reordenar e reformatar não é alteração.
	a.planilha(com(linha("3", "012.345.678-90", 3), "parcelas", "3", "dia_pagamento", "31", "valor_total", "R$ 300,00"),
		com(linha("2", cpfB, 1), "metodo", "cartao"), com(linha("1", cpfA, 2), "parcelas", "1", "dia_pagamento", "5"))
	a.esperar(R{})
	if got := a.vendas(); got != "1:pendente:2 2:pendente:1 3:pendente:3" {
		t.Fatalf("vendas = %s", got)
	}
	got := a.texto(`SELECT string_agg(concat_ws(',', metodo, coalesce(parcelas::text, '-'),
		coalesce(dia_pagamento::text, '-'), valor_total_centavos, preco_unitario_centavos), ' ' ORDER BY id) FROM vendas`)
	if got != "pix,1,-,20000,10000 cartao,-,-,10000,10000 pix,3,31,30000,10000" {
		t.Fatalf("campos = %s", got)
	}
}

func TestSincronizacoesSimultaneas(t *testing.T) {
	a := montar(t, 100, 100)
	a.planilha(linha("1", cpfA, 1), linha("2", cpfB, 1))
	paralelo(t, a, 8)
	if got := a.vendas(); got != "1:pendente:1 2:pendente:1" {
		t.Fatalf("vendas = %s", got)
	}
	a.executar("UPDATE vendas SET status = 'paga'")
	a.planilha(com(linha("1", cpfA, 1), "nome", "Outro"))
	paralelo(t, a, 8)
	if n := a.texto("SELECT count(*) FROM alertas"); n != "2" {
		t.Fatalf("alertas = %s; quer 2 (um por venda)", n)
	}
}

// paralelo usa um serviço por goroutine, como instâncias separadas, para que a
// proteção testada seja a do banco e não o mutex.
func paralelo(t *testing.T, a *ambiente, n int) {
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			s := sincronizacao.Novo(a.pool, a.folha, func() time.Time { return agora })
			if _, err := s.SincronizarEvento(context.Background(), a.id, sincronizacao.Gatilho); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestLinhasInvalidas(t *testing.T) {
	a := montar(t, 100, 10)
	casos := []struct {
		mudar  []string
		motivo string
	}{
		{[]string{"id", ""}, "id vazio"},
		{[]string{"nome", " "}, "nome vazio"},
		{[]string{"cpf", "12345678900"}, "CPF inválido"},
		{[]string{"cpf", "1234567890"}, "CPF inválido"}, // texto não ganha zero
		{[]string{"email", ""}, "e-mail"},
		{[]string{"email", "Fulano <f@exemplo.com>"}, "e-mail"},
		{[]string{"telefone", ""}, "telefone vazio"},
		{[]string{"quantidade", "0"}, "quantidade"},
		{[]string{"quantidade", "1,5"}, "quantidade"},
		{[]string{"valor_total", "abc"}, "valor_total inválido"},
		{[]string{"valor_total", "99,99"}, "valor_total deveria ser R$ 100,00"},
		{[]string{"metodo", "boleto"}, "metodo"},
		{[]string{"parcelas", "13"}, "parcelas"},
		{[]string{"parcelas", "0"}, "parcelas"},
		{[]string{"parcelas", "2"}, "dia_pagamento"},
		{[]string{"parcelas", "2", "dia_pagamento", "32"}, "dia_pagamento"},
		{[]string{"quantidade", "11", "valor_total", "1100"}, "acima do limite"},
	}
	var linhas []map[string]string
	for i, c := range casos {
		linhas = append(linhas, com(linha(fmt.Sprint("x", i), cpfA, 1), c.mudar...))
	}
	linhas = append(linhas, map[string]string{}, linha("rep", cpfA, 1), linha("rep", cpfB, 1))
	a.planilha(linhas...)
	a.esperar(R{Erros: len(casos) + 2})

	erros := a.situacao().Erros
	for i, c := range casos {
		if erros[i].Linha != i+2 || !strings.Contains(erros[i].Motivo, c.motivo) {
			t.Errorf("caso %v: %+v", c.mudar, erros[i])
		}
	}
	for _, e := range erros[len(casos):] {
		if e.Motivo != "id repetido na planilha" {
			t.Errorf("repetido: %+v", e)
		}
	}
	if got := a.vendas(); got != "" {
		t.Fatalf("vendas = %s", got)
	}
}

func TestMinimoPorParcelaEZerosDoCPF(t *testing.T) {
	a := montar(t, 100, 10)
	a.executar("UPDATE eventos SET preco_centavos = 1199")
	a.planilha(com(linha("1", cpfA, 1), "valor_total", "11,99", "parcelas", "12", "dia_pagamento", "1"),
		com(linha("2", cpfB, 1), "valor_total", "11,99", "parcelas", "11", "dia_pagamento", "1"))
	a.esperar(R{Novas: 1, Erros: 1})
	if m := a.situacao().Erros[0].Motivo; !strings.Contains(m, "mínimo") {
		t.Fatalf("motivo = %s", m)
	}
}

func TestLimiteECapacidade(t *testing.T) {
	a := montar(t, 5, 3)
	a.planilha(linha("1", cpfA, 2), linha("2", cpfA, 2), linha("3", cpfA, 1), linha("4", cpfB, 3), linha("5", cpfB, 2))
	a.esperar(R{Novas: 3, Erros: 2}) // 2 estoura o limite de A; 4 não cabe
	if got := a.vendas(); got != "1:pendente:2 3:pendente:1 5:pendente:2" {
		t.Fatalf("vendas = %s", got)
	}
	// Apagar libera a vaga e a linha com erro entra sozinha.
	a.planilha(linha("3", cpfA, 1), linha("2", cpfA, 2), linha("5", cpfB, 2))
	a.esperar(R{Novas: 1, Canceladas: 1})
	if got := a.vendas(); got != "1:cancelada:2 3:pendente:1 5:pendente:2 2:pendente:2" {
		t.Fatalf("vendas = %s", got)
	}
	for _, status := range []string{"rejeitada", "expirada"} {
		a.executar("UPDATE vendas SET status = '" + status + "', motivo_rejeicao = nullif('" + status + "', 'expirada') WHERE linha_id = '5'")
		a.planilha(linha("3", cpfA, 1), linha("2", cpfA, 2), linha("5", cpfB, 2), linha("novo-"+status, cpfC, 2))
		a.esperar(R{Novas: 1})
		a.executar("DELETE FROM vendas WHERE linha_id LIKE 'novo-%'")
	}
}

func TestVagasComConcorrencia(t *testing.T) {
	a := montar(t, 5, 2)
	outro := a.publicar(formulario(planilhaB, 3, 2))
	var linhas []map[string]string
	for i := range 20 {
		linhas = append(linhas, linha(fmt.Sprint(i), []string{cpfA, cpfB, cpfC}[i%3], 1))
	}
	a.planilha(linhas...)
	a.folha.linhas[planilhaB] = linhas

	var wg sync.WaitGroup
	for i := range 10 {
		id := []int64{a.id, outro}[i%2]
		wg.Go(func() {
			s := sincronizacao.Novo(a.pool, a.folha, func() time.Time { return agora })
			if _, err := s.SincronizarEvento(context.Background(), id, sincronizacao.Gatilho); err != nil {
				t.Error(err)
			}
		})
	}
	// Edições concorrentes tentando reduzir a capacidade.
	for range 5 {
		wg.Go(func() {
			err := a.eventos.Atualizar(context.Background(), a.id, formulario(planilhaA, 4, 2))
			var invalido evento.Erros
			if err != nil && !errors.As(err, &invalido) {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	estouro := a.texto(`SELECT count(*) FROM eventos e WHERE
		(SELECT sum(quantidade) FROM vendas v WHERE v.evento_id = e.id) > e.capacidade`)
	porCPF := a.texto(`SELECT count(*) FROM (SELECT 1 FROM vendas GROUP BY evento_id, cliente_id HAVING sum(quantidade) > 2) x`)
	totalOutro := a.texto("SELECT sum(quantidade) FROM vendas WHERE evento_id = $1", outro)
	if estouro != "0" || porCPF != "0" || totalOutro != "3" {
		t.Fatalf("estouro=%s porCPF=%s outro=%s", estouro, porCPF, totalOutro)
	}
}

func TestPendenteAlteradaEPrecoCongelado(t *testing.T) {
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 2))
	a.esperar(R{Novas: 1})

	f := formulario(planilhaA, 10, 1) // preço sobe e limite cai
	f.Preco = "150,00"
	if err := a.eventos.Atualizar(context.Background(), a.id, f); err != nil {
		t.Fatal(err)
	}
	a.esperar(R{}) // linha intocada não é revalidada

	a.planilha(com(linha("1", cpfA, 2), "email", "novo@exemplo.com"))
	a.esperar(R{Atualizadas: 1})
	// Linha nova usa o preço novo.
	a.planilha(com(linha("1", cpfA, 2), "email", "novo@exemplo.com"), linha("2", cpfB, 1),
		com(linha("3", cpfC, 1), "valor_total", "150"))
	a.esperar(R{Novas: 1, Erros: 1})

	// Alteração inválida mantém a versão anterior e o erro persiste.
	a.planilha(com(linha("1", cpfA, 3), "email", "novo@exemplo.com"), com(linha("3", cpfC, 1), "valor_total", "150"))
	a.esperar(R{Erros: 1})
	a.esperar(R{Erros: 1})
	if got := a.vendas(); got != "1:pendente:2 3:pendente:1" {
		t.Fatalf("vendas = %s", got)
	}
	if got := a.texto("SELECT email || ' ' || preco_unitario_centavos FROM vendas WHERE linha_id = '1'"); got != "novo@exemplo.com 10000" {
		t.Fatalf("venda = %s", got)
	}
	// Reduzir a quantidade é permitido, pelo preço antigo.
	a.planilha(linha("1", cpfA, 1), com(linha("3", cpfC, 1), "valor_total", "150"))
	a.esperar(R{Atualizadas: 1})
}

func TestMesmoCPFAtualizaClienteSemMudarVendaAntiga(t *testing.T) {
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 1))
	a.sincronizar()
	a.planilha(linha("1", cpfA, 1), com(linha("2", cpfA, 1), "nome", "Nome Novo"))
	a.sincronizar()
	got := a.texto(`SELECT (SELECT count(*) FROM clientes) || ' ' || (SELECT nome FROM clientes) || ' | ' ||
		(SELECT string_agg(nome, ', ' ORDER BY id) FROM vendas)`)
	if got != "1 Nome Novo | Pessoa 1, Nome Novo" {
		t.Fatalf("got %s", got)
	}
}

func TestDepoisDaAprovacaoSoAlerta(t *testing.T) {
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 1), linha("2", cpfB, 1))
	a.sincronizar()
	a.executar("UPDATE vendas SET status = 'aguardando_titulares'")

	a.planilha(linha("1", cpfA, 3), linha("2", cpfB, 1))
	a.esperar(R{Alertas: 1})
	a.esperar(R{})
	a.planilha(linha("2", cpfB, 1))
	a.esperar(R{Alertas: 1})
	a.esperar(R{})
	a.planilha(linha("1", cpfA, 1), linha("2", cpfB, 1))
	a.esperar(R{Alertas: 1})

	if got := a.vendas(); got != "1:aguardando_titulares:1 2:aguardando_titulares:1" {
		t.Fatalf("vendas = %s", got)
	}
	if al := a.situacao().Alertas; len(al) != 3 || !strings.Contains(al[0].Mensagem, "reapareceu") {
		t.Fatalf("alertas = %+v", al)
	}
}

func TestCanceladaQueReapareceSoAlerta(t *testing.T) {
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 1), linha("2", cpfB, 1))
	a.sincronizar()
	a.planilha(linha("2", cpfB, 1))
	a.esperar(R{Canceladas: 1})
	a.planilha(linha("1", cpfA, 1), linha("2", cpfB, 1))
	a.esperar(R{Alertas: 1})
	a.esperar(R{})
	if got := a.vendas(); got != "1:cancelada:1 2:pendente:1" {
		t.Fatalf("vendas = %s", got)
	}
}

func TestPeriodoDeVendas(t *testing.T) {
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 1))
	for _, quando := range []time.Time{
		time.Date(2029, 12, 31, 23, 59, 0, 0, evento.Fuso),
		time.Date(2030, 6, 1, 0, 1, 0, 0, evento.Fuso),
	} {
		a.sinc = sincronizacao.Novo(a.pool, a.folha, func() time.Time { return quando })
		a.esperar(R{Erros: 1})
	}
}

func TestFalhasNaoCancelam(t *testing.T) {
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 1), linha("x", "000", 1))
	a.sincronizar()

	falhar := func(quer string) {
		t.Helper()
		if _, err := a.sinc.SincronizarEvento(context.Background(), a.id, sincronizacao.Agendada); err == nil {
			t.Fatal("queria falha")
		}
		s := a.situacao()
		if !strings.Contains(s.Falha, quer) || len(s.Erros) != 1 {
			t.Fatalf("falha = %q, erros = %v", s.Falha, s.Erros)
		}
		if got := a.vendas(); got != "1:pendente:1" {
			t.Fatalf("vendas = %s", got)
		}
	}

	a.folha.erro = errors.New("timeout")
	falhar("Erro interno")
	a.folha.erro = planilha.Erro("Sem acesso à planilha.")
	falhar("Sem acesso")
	a.folha.erro = nil

	a.planilha()
	falhar("nenhuma linha com id")
	a.planilha(com(linha("1", cpfA, 1), "id", ""))
	falhar("nenhuma linha com id")

	original := cabecalho
	defer func() { cabecalho = original }()
	cabecalho = original[:len(original)-1]
	falhar("dia_pagamento")
	cabecalho = append(slices.Clone(original), "cpf")
	falhar("repetida")

	// Colunas extras e fora de ordem são aceitas, e o sucesso limpa a falha.
	cabecalho = append(slices.Clone(original), "observacao")
	slices.Reverse(cabecalho)
	a.planilha(linha("1", cpfA, 1))
	a.esperar(R{})
	if s := a.situacao(); s.Falha != "" {
		t.Fatalf("falha = %q", s.Falha)
	}
}

func TestSoPublicadoSincroniza(t *testing.T) {
	ctx := context.Background()
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 1))
	if _, err := a.sinc.SincronizarPlanilha(ctx, planilhaA); err != nil {
		t.Fatal(err)
	}
	if err := a.eventos.VoltarParaRascunho(ctx, a.id); err != nil {
		t.Fatal(err)
	}
	a.planilha(linha("1", cpfA, 1), linha("2", cpfB, 1))
	for _, id := range []string{planilhaA, "desconhecida"} {
		if _, err := a.sinc.SincronizarPlanilha(ctx, id); !errors.Is(err, sincronizacao.ErrNaoSincroniza) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if err := a.sinc.SincronizarTodos(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a.vendas(); got != "1:pendente:1" {
		t.Fatalf("vendas = %s", got)
	}
}

func TestAgendar(t *testing.T) {
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 1))
	ctx, parar := context.WithCancel(context.Background())
	fim := make(chan struct{})
	go func() { a.sinc.Agendar(ctx, 20*time.Millisecond); close(fim) }()
	defer func() { parar(); <-fim }()

	esperarAte := func(quer string) {
		t.Helper()
		for range 500 {
			if a.vendas() == quer {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("vendas = %s; quer %s", a.vendas(), quer)
	}
	esperarAte("1:pendente:1")
	a.planilha(linha("1", cpfA, 1), linha("2", cpfB, 1))
	esperarAte("1:pendente:1 2:pendente:1")
}

func TestTravasDoEventoComVendas(t *testing.T) {
	ctx := context.Background()
	a := montar(t, 10, 5)
	a.planilha(linha("1", cpfA, 3))
	a.sincronizar()

	recusa := func(f evento.Formulario, campo string) {
		t.Helper()
		var erros evento.Erros
		if err := a.eventos.Atualizar(ctx, a.id, f); !errors.As(err, &erros) || erros[campo] == "" {
			t.Fatalf("queria erro em %s: %v %v", campo, err, erros)
		}
	}
	recusa(formulario(planilhaB, 10, 2), "planilha")
	recusa(formulario(planilhaA, 2, 2), "capacidade")
	if err := a.eventos.Atualizar(ctx, a.id, formulario(planilhaA, 3, 2)); err != nil {
		t.Fatal(err)
	}
	if err := a.eventos.VoltarParaRascunho(ctx, a.id); err != nil {
		t.Fatal(err)
	}
	semCapacidade := formulario(planilhaA, 3, 2)
	semCapacidade.Capacidade = ""
	recusa(semCapacidade, "capacidade")
	recusa(formulario("", 3, 2), "planilha")
}
