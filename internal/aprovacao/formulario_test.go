package aprovacao_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
)

func titulares(pares ...string) (ts []aprovacao.Titular) {
	for i := 0; i < len(pares); i += 2 {
		ts = append(ts, aprovacao.Titular{Nome: pares[i], CPF: pares[i+1]})
	}
	return ts
}

func invalido(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, aprovacao.ErrLinkInvalido) {
		t.Fatalf("erro = %v; quer ErrLinkInvalido", err)
	}
}

func erros(t *testing.T, err error) aprovacao.Erros {
	t.Helper()
	e, ok := errors.AsType[aprovacao.Erros](err)
	if !ok {
		t.Fatalf("erro = %v; quer Erros", err)
	}
	return e
}

func TestEnviarTitulares(t *testing.T) {
	a := montar(t)
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "2"})
	id := a.venda(ev, "1")
	token := a.aprovar(id)
	ctx := context.Background()

	f, err := a.svc.AbrirFormulario(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if f.VendaID != id || f.Quantidade != 2 || f.Evento.ID != ev || f.Comprador != "Pessoa 1" {
		t.Fatalf("formulário = %+v", f)
	}
	err = a.svc.EnviarTitulares(ctx, token, titulares("  Ana   Souza ", "529.982.247-25", "Bruno", cpfB))
	if err != nil {
		t.Fatal(err)
	}
	if got := a.status(id); got != "aguardando_pagamento" {
		t.Fatalf("status = %s", got)
	}
	var got string
	if err := a.pool.QueryRow(ctx, `SELECT string_agg(nome || ':' || cpf, ' ' ORDER BY id)
		FROM titulares WHERE venda_id = $1`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "Ana Souza:"+cpfA+" Bruno:"+cpfB {
		t.Fatalf("titulares = %s", got)
	}
}

func TestTitularesInvalidosNaoConsomemOLink(t *testing.T) {
	a := montar(t)
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "2"})
	token := a.aprovar(a.venda(ev, "1"))
	ctx := context.Background()

	if e := erros(t, a.svc.EnviarTitulares(ctx, token, titulares("Ana", cpfA))); e["geral"] == "" {
		t.Fatalf("erros = %v", e)
	}
	e := erros(t, a.svc.EnviarTitulares(ctx, token, titulares(" ", "123", "Bruno", cpfB)))
	if len(e) != 2 || e["nome.0"] == "" || e["cpf.0"] == "" {
		t.Fatalf("erros = %v", e)
	}
	if err := a.svc.EnviarTitulares(ctx, token, titulares("Ana", cpfA, "Bruno", cpfB)); err != nil {
		t.Fatal(err)
	}
}

func TestTokenExpiradoOuUsadoRecusado(t *testing.T) {
	a := montar(t)
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "1"}, [3]string{"2", cpfB, "1"})
	ctx := context.Background()

	// Usado.
	usado := a.aprovar(a.venda(ev, "1"))
	if err := a.svc.EnviarTitulares(ctx, usado, titulares("Ana", cpfA)); err != nil {
		t.Fatal(err)
	}
	_, err := a.svc.AbrirFormulario(ctx, usado)
	invalido(t, err)
	invalido(t, a.svc.EnviarTitulares(ctx, usado, titulares("Ana", cpfC)))

	// Expirado: vale até 24h depois.
	id := a.venda(ev, "2")
	token := a.aprovar(id)
	a.agora = inicio.Add(aprovacao.Validade - time.Second)
	if _, err := a.svc.AbrirFormulario(ctx, token); err != nil {
		t.Fatal(err)
	}
	a.agora = inicio.Add(aprovacao.Validade)
	_, err = a.svc.AbrirFormulario(ctx, token)
	invalido(t, err)
	invalido(t, a.svc.EnviarTitulares(ctx, token, titulares("Bia", cpfB)))

	// Desconhecido.
	invalido(t, a.svc.EnviarTitulares(ctx, "nao-existe", titulares("Bia", cpfB)))

	// Reenviar gera token novo e invalida o anterior.
	novo, err := a.svc.ReenviarFormulario(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	invalido(t, a.svc.EnviarTitulares(ctx, token, titulares("Bia", cpfB)))
	if err := a.svc.EnviarTitulares(ctx, novo, titulares("Bia", cpfB)); err != nil {
		t.Fatal(err)
	}
	_, err = a.svc.ReenviarFormulario(ctx, id)
	recusa(t, err)
}

func TestVendaNaoExpiraSozinha(t *testing.T) {
	a := montar(t)
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "1"}, [3]string{"2", cpfB, "1"})
	ctx := context.Background()
	semTitulares := a.venda(ev, "1")
	semPagamento := a.venda(ev, "2")
	a.aprovar(semTitulares)
	if err := a.svc.EnviarTitulares(ctx, a.aprovar(semPagamento), titulares("Bia", cpfB)); err != nil {
		t.Fatal(err)
	}

	// Meses depois, com o link vencido e nova sincronização, nada muda sozinho.
	a.agora = inicio.AddDate(0, 4, 0)
	a.sincronizar(ev)
	if a.status(semTitulares) != "aguardando_titulares" || a.status(semPagamento) != "aguardando_pagamento" {
		t.Fatalf("status = %s, %s", a.status(semTitulares), a.status(semPagamento))
	}

	// Só o admin expira.
	for _, id := range []int64{semTitulares, semPagamento} {
		if err := a.svc.Expirar(ctx, id); err != nil {
			t.Fatal(err)
		}
		if got := a.status(id); got != "expirada" {
			t.Fatalf("status = %s", got)
		}
		recusa(t, a.svc.Expirar(ctx, id))
	}
}

func TestExpirarDesligaOLink(t *testing.T) {
	a := montar(t)
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "1"})
	id := a.venda(ev, "1")
	token := a.aprovar(id)
	ctx := context.Background()
	if err := a.svc.Expirar(ctx, id); err != nil {
		t.Fatal(err)
	}
	invalido(t, a.svc.EnviarTitulares(ctx, token, titulares("Ana", cpfA)))
	// Pendente não expira: rejeita-se.
	ev2 := a.evento(planilhaB, [3]string{"1", cpfA, "1"})
	recusa(t, a.svc.Expirar(ctx, a.venda(ev2, "1")))
}

func TestCPFDeTitularRepetidoRecusado(t *testing.T) {
	a := montar(t)
	ev := a.evento(planilhaA, [3]string{"1", cpfA, "2"}, [3]string{"2", cpfB, "1"}, [3]string{"3", cpfC, "1"})
	ctx := context.Background()

	// No mesmo formulário.
	um := a.aprovar(a.venda(ev, "1"))
	e := erros(t, a.svc.EnviarTitulares(ctx, um, titulares("Ana", cpfD, "Outra Ana", "390.533.447-05")))
	if e["cpf.1"] == "" || e["cpf.0"] != "" {
		t.Fatalf("erros = %v", e)
	}
	if err := a.svc.EnviarTitulares(ctx, um, titulares("Ana", cpfD, "Bruno", cpfA)); err != nil {
		t.Fatal(err)
	}

	// Em outra venda do mesmo evento; a mensagem não diz quem usa o CPF.
	dois := a.aprovar(a.venda(ev, "2"))
	e = erros(t, a.svc.EnviarTitulares(ctx, dois, titulares("Ana", cpfD)))
	if e["cpf.0"] != "Este CPF já é titular de um ingresso deste evento." {
		t.Fatalf("erros = %v", e)
	}

	// Em outro evento o CPF está livre: a reserva é por evento.
	outro := a.evento(planilhaB, [3]string{"1", cpfB, "1"})
	if err := a.svc.EnviarTitulares(ctx, a.aprovar(a.venda(outro, "1")), titulares("Ana", cpfD)); err != nil {
		t.Fatal(err)
	}

	// Venda expirada libera o CPF.
	if err := a.svc.Expirar(ctx, a.venda(ev, "1")); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.EnviarTitulares(ctx, dois, titulares("Ana", cpfD)); err != nil {
		t.Fatal(err)
	}
}

func TestFormulariosSimultaneosComOMesmoCPF(t *testing.T) {
	a := montar(t)
	var linhas [][3]string
	for _, l := range []string{"1", "2", "3", "4", "5", "6"} {
		linhas = append(linhas, [3]string{l, cpfA, "1"})
	}
	ev := a.evento(planilhaA, linhas...)
	var tokens []string
	for _, l := range linhas {
		tokens = append(tokens, a.aprovar(a.venda(ev, l[0])))
	}
	// Atrasa a gravação, entre a conferência do CPF e o commit, para os
	// envios se sobreporem de fato.
	if _, err := a.pool.Exec(context.Background(), `
		CREATE FUNCTION devagar() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_sleep(0.05); RETURN NEW; END $$;
		CREATE TRIGGER devagar BEFORE INSERT ON titulares FOR EACH ROW EXECUTE FUNCTION devagar();`); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	aceitos := 0
	var wg sync.WaitGroup
	for _, token := range tokens {
		wg.Go(func() {
			err := a.svc.EnviarTitulares(context.Background(), token, titulares("Ana", cpfD))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				aceitos++
			} else if _, ok := errors.AsType[aprovacao.Erros](err); !ok {
				t.Errorf("erro inesperado: %v", err)
			}
		})
	}
	wg.Wait()
	var n int
	if err := a.pool.QueryRow(context.Background(), "SELECT count(*) FROM titulares WHERE cpf = $1", cpfD).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if aceitos != 1 || n != 1 {
		t.Fatalf("aceitos = %d, titulares = %d; quer 1", aceitos, n)
	}
}
