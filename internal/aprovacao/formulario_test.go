package aprovacao_test

import (
	"context"
	"errors"
	"strconv"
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

var (
	cpfE = "86288366757"
	cpfF = "71428793860"
	cpfG = "34608514300"
)

// Na venda do pacote, o 1º titular é o comprador: o formulário pede os demais.
func TestEnviarTitulares(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "3"})
	id := a.venda(ev, "1")
	token := a.aprovar(id)
	ctx := context.Background()

	f, err := a.svc.AbrirFormulario(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if f.VendaID != id || f.Quantidade != 3 || f.ADigitar() != 2 || f.Evento.ID != ev || f.Comprador != "Pessoa 1" ||
		f.PrimeiroTitular == nil || *f.PrimeiroTitular != (aprovacao.Titular{Nome: "Pessoa 1", CPF: cpfA}) {
		t.Fatalf("formulário = %+v", f)
	}
	err = a.enviar(ctx, token, titulares("  Ana   Souza ", "111.444.777-35", "Bruno", cpfC))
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
	if got != "Pessoa 1:"+cpfA+" Ana Souza:"+cpfB+" Bruno:"+cpfC {
		t.Fatalf("titulares = %s", got)
	}
}

func TestTitularesInvalidosNaoConsomemOLink(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "3"})
	token := a.aprovar(a.venda(ev, "1"))
	ctx := context.Background()

	if e := erros(t, a.enviar(ctx, token, titulares("Ana", cpfB))); e["geral"] != "Informe os 2 titulares." {
		t.Fatalf("erros = %v", e)
	}
	e := erros(t, a.enviar(ctx, token, titulares(" ", "123", "Bruno", cpfB)))
	if len(e) != 2 || e["nome.0"] == "" || e["cpf.0"] == "" {
		t.Fatalf("erros = %v", e)
	}
	// O CPF do comprador já é o do 1º ingresso.
	e = erros(t, a.enviar(ctx, token, titulares("Ana", cpfB, "Outra", cpfA)))
	if len(e) != 1 || e["cpf.1"] != "CPF repetido neste formulário." {
		t.Fatalf("erros = %v", e)
	}
	if err := a.enviar(ctx, token, titulares("Ana", cpfB, "Bruno", cpfC)); err != nil {
		t.Fatal(err)
	}
}

// Pacote de um ingresso: nada a digitar. O CPF do comprador já usado como
// titular em outra venda do evento vira erro geral.
func TestPrimeiroTitularEOComprador(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "2"}, [3]string{"2", cpfB, "1"}, [3]string{"3", cpfC, "1"})
	ctx := context.Background()
	if err := a.enviar(ctx, a.aprovar(a.venda(ev, "1")), titulares("Bia", cpfB)); err != nil {
		t.Fatal(err)
	}
	dois := a.aprovar(a.venda(ev, "2"))
	if f, err := a.svc.AbrirFormulario(ctx, dois); err != nil || f.ADigitar() != 0 {
		t.Fatalf("formulário = %+v, %v", f, err)
	}
	e := erros(t, a.enviar(ctx, dois, nil))
	if len(e) != 1 || e["geral"] != "O seu CPF já é titular de outro ingresso deste evento. Fale com quem fez a sua venda." {
		t.Fatalf("erros = %v", e)
	}
	tres := a.venda(ev, "3")
	if err := a.enviar(ctx, a.aprovar(tres), nil); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := a.pool.QueryRow(ctx, "SELECT nome || ':' || cpf FROM titulares WHERE venda_id = $1", tres).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "Pessoa 3:"+cpfC {
		t.Fatalf("titular = %s", got)
	}
}

func TestTokenExpiradoOuUsadoRecusado(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "1"}, [3]string{"2", cpfB, "1"})
	ctx := context.Background()

	// Usado.
	usado := a.aprovar(a.venda(ev, "1"))
	if err := a.enviar(ctx, usado, nil); err != nil {
		t.Fatal(err)
	}
	_, err := a.svc.AbrirFormulario(ctx, usado)
	invalido(t, err)
	invalido(t, a.enviar(ctx, usado, nil))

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
	invalido(t, a.enviar(ctx, token, nil))

	// Desconhecido.
	invalido(t, a.enviar(ctx, "nao-existe", nil))

	// Reenviar gera token novo e invalida o anterior.
	novo, err := a.svc.ReenviarFormulario(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	a.entregar()
	invalido(t, a.enviar(ctx, token, nil))
	if err := a.enviar(ctx, novo, nil); err != nil {
		t.Fatal(err)
	}
	_, err = a.svc.ReenviarFormulario(ctx, id)
	recusa(t, err)
}

func TestVendaNaoExpiraSozinha(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "1"}, [3]string{"2", cpfB, "1"})
	ctx := context.Background()
	semTitulares := a.venda(ev, "1")
	semPagamento := a.venda(ev, "2")
	a.aprovar(semTitulares)
	if err := a.enviar(ctx, a.aprovar(semPagamento), nil); err != nil {
		t.Fatal(err)
	}

	// Meses depois, com o link vencido, nada muda sozinho.
	a.agora = inicio.AddDate(0, 4, 0)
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
	ev := a.evento("A", [3]string{"1", cpfA, "1"})
	id := a.venda(ev, "1")
	token := a.aprovar(id)
	ctx := context.Background()
	if err := a.svc.Expirar(ctx, id); err != nil {
		t.Fatal(err)
	}
	invalido(t, a.enviar(ctx, token, nil))
	// Pendente não expira: rejeita-se.
	ev2 := a.evento("B", [3]string{"1", cpfA, "1"})
	recusa(t, a.svc.Expirar(ctx, a.venda(ev2, "1")))
}

func TestCPFDeTitularRepetidoRecusado(t *testing.T) {
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "3"}, [3]string{"2", cpfB, "2"}, [3]string{"3", cpfC, "2"})
	ctx := context.Background()

	// No mesmo formulário.
	um := a.aprovar(a.venda(ev, "1"))
	e := erros(t, a.enviar(ctx, um, titulares("Ana", cpfD, "Outra Ana", "390.533.447-05")))
	if e["cpf.1"] == "" || e["cpf.0"] != "" {
		t.Fatalf("erros = %v", e)
	}
	if err := a.enviar(ctx, um, titulares("Ana", cpfD, "Bruno", cpfE)); err != nil {
		t.Fatal(err)
	}

	// Em outra venda do mesmo evento; a mensagem não diz quem usa o CPF.
	dois := a.aprovar(a.venda(ev, "2"))
	e = erros(t, a.enviar(ctx, dois, titulares("Ana", cpfD)))
	if e["cpf.0"] != "Este CPF já é titular de um ingresso deste evento." {
		t.Fatalf("erros = %v", e)
	}

	// Em outro evento o CPF está livre: a reserva é por evento.
	outro := a.evento("B", [3]string{"1", cpfB, "2"})
	if err := a.enviar(ctx, a.aprovar(a.venda(outro, "1")), titulares("Ana", cpfD)); err != nil {
		t.Fatal(err)
	}

	// Venda expirada libera o CPF.
	if err := a.svc.Expirar(ctx, a.venda(ev, "1")); err != nil {
		t.Fatal(err)
	}
	if err := a.enviar(ctx, dois, titulares("Ana", cpfD)); err != nil {
		t.Fatal(err)
	}
}

func TestFormulariosSimultaneosComOMesmoCPF(t *testing.T) {
	a := montar(t)
	var linhas [][3]string
	for i, c := range []string{cpfA, cpfB, cpfC, cpfE, cpfF, cpfG} {
		linhas = append(linhas, [3]string{strconv.Itoa(i), c, "2"})
	}
	ev := a.evento("A", linhas...)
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
			err := a.enviar(context.Background(), token, titulares("Ana", cpfD))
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

func (a *ambiente) enviar(ctx context.Context, token string, ts []aprovacao.Titular) error {
	_, err := a.svc.EnviarTitulares(ctx, token, ts)
	return err
}
