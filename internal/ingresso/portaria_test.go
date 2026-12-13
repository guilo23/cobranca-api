package ingresso_test

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// inicioDoEvento é a data do evento 1 de montar.
var inicioDoEvento = time.Date(2030, 6, 10, 20, 0, 0, 0, evento.Fuso)

// portaria cria o usuário 1 e põe o relógio no início do evento, com todas as
// parcelas quitadas.
func (a *ambiente) portaria() {
	a.t.Helper()
	a.exec("INSERT INTO usuarios (email, nome, senha_hash, papel) VALUES ('p@x.com', 'Porteiro', 'x', 'portaria')")
	a.exec("UPDATE parcelas SET quitada_em = coalesce(quitada_em, now())")
	a.agora = inicioDoEvento
}

func (a *ambiente) lerQR(token string) ingresso.Entrada {
	a.t.Helper()
	e, err := a.ingressos.ConsultarQR(ctx, 1, token)
	if err != nil {
		a.t.Fatal(err)
	}
	return e
}

func (a *ambiente) entrar(ingressoID int64) ingresso.Entrada {
	a.t.Helper()
	e, err := a.ingressos.RegistrarEntrada(ctx, 1, ingressoID, 1, ingresso.PorQR)
	if err != nil {
		a.t.Fatal(err)
	}
	return e
}

func (a *ambiente) usados() string {
	a.t.Helper()
	return a.texto("SELECT count(usado_em)::text FROM ingressos")
}

func TestCheckInUmaVezSo(t *testing.T) {
	a := montar(t)
	id := a.paga(2)
	a.portaria()
	l := a.linhas(id)
	token := a.token(*l[0].IngressoID)

	e := a.lerQR(" " + token + "\n")
	if e.Situacao != ingresso.Liberado || !e.NoPeriodo || e.Titular != "Titular 1" ||
		!strings.HasPrefix(e.CPF, "***.") || strings.Contains(e.CPF, l[0].CPF[9:]) {
		t.Fatalf("leitura: %+v", e)
	}
	if a.usados() != "0" {
		t.Fatal("a leitura registrou a entrada")
	}
	if e := a.entrar(e.IngressoID); e.Situacao != ingresso.Liberado {
		t.Fatalf("entrada: %+v", e)
	}
	a.agora = a.agora.Add(time.Hour)
	for nome, e := range map[string]ingresso.Entrada{"leitura": a.lerQR(token), "entrada": a.entrar(e.IngressoID)} {
		if e.Situacao != ingresso.Usado || e.UsadoEm == nil || !e.UsadoEm.Equal(inicioDoEvento) {
			t.Errorf("2ª %s: %+v", nome, e)
		}
	}
	if l := a.linhas(id)[0]; *l.UsadoPor != "Porteiro" || *l.UsadoVia != ingresso.PorQR {
		t.Fatalf("registro: %+v", l)
	}
	if a.usados() != "1" {
		t.Fatal("o check-in usou o ingresso do outro titular")
	}
}

func TestCheckInsSimultaneosDoMesmoIngresso(t *testing.T) {
	a := montar(t)
	id := *a.linhas(a.paga(1))[0].IngressoID
	a.portaria()
	// Segura o ingresso até as duas tentativas esperarem por ele: sem a trava,
	// ambas já o teriam lido como liberado. São só duas porque o pool pode ter
	// apenas 4 conexões: esta, as delas e a da consulta abaixo.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT 1 FROM ingressos WHERE id = $1 FOR UPDATE", id); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	entraram := 0
	for range 2 {
		wg.Go(func() {
			e, err := a.ingressos.RegistrarEntrada(ctx, 1, id, 1, ingresso.PorQR)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
			} else if e.Situacao == ingresso.Liberado {
				entraram++
			} else if e.Situacao != ingresso.Usado {
				t.Errorf("%+v", e)
			}
		})
	}
	for prazo := time.Now().Add(10 * time.Second); a.texto(`SELECT count(*)::text FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock'`) != "2"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(prazo) {
			t.Fatal("os check-ins não esperaram")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if entraram != 1 {
		t.Fatalf("entraram %d com o mesmo ingresso", entraram)
	}
}

// Atraso e devolução bloqueiam na hora, sem esperar o agendador, e só a venda
// deles, mesmo entre o pacote e os extras do mesmo comprador.
func TestBloqueioSoDaPropriaVenda(t *testing.T) {
	a := montar(t)
	pacote := a.paga(1)
	extras, link := a.venda(1, pacote)
	a.pagar(link)
	a.portaria()
	doPacote, dosExtras := *a.linhas(pacote)[0].IngressoID, *a.linhas(extras)[0].IngressoID

	const parcela2 = " FROM cobrancas c WHERE c.id = p.cobranca_id AND c.venda_id = $1 AND p.numero = 2"
	a.exec("UPDATE parcelas p SET quitada_em = NULL, vencimento = '2030-06-10'"+parcela2, extras)
	if e := a.lerQR(a.token(dosExtras)); e.Situacao != ingresso.Liberado {
		t.Fatalf("no dia do vencimento: %+v", e)
	}
	a.exec("UPDATE parcelas p SET vencimento = '2030-06-09'"+parcela2, extras)
	if e := a.entrar(dosExtras); e.Situacao != ingresso.Bloqueado || a.usados() != "0" {
		t.Fatalf("em atraso: %+v", e)
	}
	if e := a.lerQR(a.token(doPacote)); e.Situacao != ingresso.Liberado {
		t.Fatalf("o atraso dos extras bloqueou o pacote: %+v", e)
	}
	a.exec("UPDATE parcelas p SET quitada_em = now()"+parcela2, extras)
	if e := a.entrar(dosExtras); e.Situacao != ingresso.Liberado {
		t.Fatalf("depois de pagar: %+v", e)
	}

	a.exec("UPDATE vendas SET entrada_bloqueada_em = now(), bloqueio_motivo = 'estorno' WHERE id = $1", pacote)
	if e := a.entrar(doPacote); e.Situacao != ingresso.Bloqueado {
		t.Fatalf("devolução: %+v", e)
	}
	if err := a.cobranca.LiberarEntrada(ctx, pacote); err != nil {
		t.Fatal(err)
	}
	if e := a.entrar(doPacote); e.Situacao != ingresso.Liberado {
		t.Fatalf("liberada: %+v", e)
	}
}

func TestQRsQueNaoValem(t *testing.T) {
	a := montar(t)
	corrigida, cancelada := a.paga(2), a.paga(1)
	antigo := *a.linhas(corrigida)[1].IngressoID
	if err := a.ingressos.CorrigirTitular(ctx, corrigida, a.linhas(corrigida)[1].TitularID, "Bia", a.cpf()); err != nil {
		t.Fatal(err)
	}
	doCancelado := *a.linhas(cancelada)[0].IngressoID
	cpfCancelado := a.linhas(cancelada)[0].CPF
	if err := a.cobranca.Cancelar(ctx, cancelada, "Pedido do comprador"); err != nil {
		t.Fatal(err)
	}
	a.portaria()

	for nome, token := range map[string]string{"corrigido": a.token(antigo), "cancelado": a.token(doCancelado),
		"desconhecido": "https://exemplo.com", "vazio": "", "byte nulo": "a\x00b", "não UTF-8": "\xff\xfe"} {
		if e := a.lerQR(token); e != (ingresso.Entrada{Situacao: ingresso.Invalido}) {
			t.Errorf("%s: %+v", nome, e)
		}
	}
	for _, id := range []int64{antigo, doCancelado, 999} {
		if e := a.entrar(id); e.Situacao != ingresso.Invalido {
			t.Errorf("entrada com o ingresso %d: %+v", id, e)
		}
	}
	if e := a.lerQR(a.token(*a.linhas(corrigida)[1].IngressoID)); e.Situacao != ingresso.Liberado || e.Titular != "Bia" {
		t.Errorf("QR novo: %+v", e)
	}
	if e, err := a.ingressos.ConsultarCPF(ctx, 1, cpfCancelado); err != nil || e.Situacao != ingresso.Invalido {
		t.Errorf("CPF da venda cancelada: %+v %v", e, err)
	}

	// Outro evento: recusa sem mostrar de quem é.
	valido := *a.linhas(corrigida)[0].IngressoID
	e, err := a.ingressos.ConsultarQR(ctx, 2, a.token(valido))
	if err != nil || e != (ingresso.Entrada{Situacao: ingresso.OutroEvento}) {
		t.Errorf("outro evento: %+v %v", e, err)
	}
	if e, err = a.ingressos.RegistrarEntrada(ctx, 2, valido, 1, ingresso.PorQR); err != nil || e.Situacao != ingresso.OutroEvento {
		t.Errorf("entrada em outro evento: %+v %v", e, err)
	}
	if e, err = a.ingressos.ConsultarCPF(ctx, 2, a.linhas(corrigida)[0].CPF); err != nil || e.Situacao != ingresso.Invalido {
		t.Errorf("CPF em outro evento: %+v %v", e, err)
	}
	if a.usados() != "0" {
		t.Fatal("algum ingresso foi usado")
	}
}

func TestPeriodoDoCheckIn(t *testing.T) {
	a := montar(t)
	id := *a.linhas(a.paga(1))[0].IngressoID
	a.portaria()
	for _, c := range []struct {
		quando time.Duration
		dentro bool
	}{{-12*time.Hour - time.Second, false}, {-12 * time.Hour, true}, {24 * time.Hour, true}, {24*time.Hour + time.Second, false}} {
		a.agora = inicioDoEvento.Add(c.quando)
		if e := a.lerQR(a.token(id)); e.NoPeriodo != c.dentro || e.Situacao != ingresso.Liberado {
			t.Errorf("%v: %+v", c.quando, e)
		}
		a.entrar(id)
		if (a.usados() == "1") != c.dentro {
			t.Errorf("%v: usados = %s", c.quando, a.usados())
		}
		a.exec("UPDATE ingressos SET usado_em = NULL, usado_por = NULL, usado_via = NULL")
	}

	// O evento sai da lista quando o check-in termina.
	if l, err := a.ingressos.EventosDaPortaria(ctx); err != nil || len(l) != 0 {
		t.Errorf("terminado: %+v %v", l, err)
	}
	if _, err := a.ingressos.EventoDaPortaria(ctx, 1); !errors.Is(err, evento.ErrNaoEncontrado) {
		t.Errorf("terminado: %v", err)
	}
	// Em rascunho, continua na lista se já tem ingressos.
	a.agora = inicioDoEvento
	a.exec("UPDATE eventos SET status = 'rascunho'")
	if l, err := a.ingressos.EventosDaPortaria(ctx); err != nil || len(l) != 1 || l[0].Nome != "Festa" {
		t.Errorf("em rascunho: %+v %v", l, err)
	}
}

// O check-in espera o cancelamento ou a correção que já começou e não deixa
// entrar com o ingresso que ela invalidou.
func TestCheckInEsperaQuemInvalida(t *testing.T) {
	for _, trava := range []string{"vendas", "ingressos"} {
		t.Run(trava, func(t *testing.T) {
			a := montar(t)
			id := *a.linhas(a.paga(1))[0].IngressoID
			a.portaria()
			tx, err := a.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			// O cancelamento trava a venda; aqui, a invalidação vem depois de o
			// check-in já estar esperando.
			if _, err := tx.Exec(ctx, "SELECT 1 FROM "+trava+" WHERE id = 1 FOR UPDATE"); err != nil {
				t.Fatal(err)
			}
			fim := make(chan ingresso.Entrada, 1)
			go func() {
				e, err := a.ingressos.RegistrarEntrada(ctx, 1, id, 1, ingresso.PorQR)
				if err != nil {
					t.Error(err)
				}
				fim <- e
			}()
			for prazo := time.Now().Add(10 * time.Second); a.texto(`SELECT count(*)::text FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock'`) != "1"; time.Sleep(10 * time.Millisecond) {
				if len(fim) > 0 || time.Now().After(prazo) {
					t.Fatal("o check-in não esperou")
				}
			}
			if err := ingresso.Invalidar(ctx, tx, 1, a.agora, "Venda cancelada."); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if e := <-fim; e.Situacao != ingresso.Invalido || a.usados() != "0" {
				t.Fatalf("entrou com o ingresso invalidado: %+v", e)
			}
		})
	}
}

func TestDesfazerEntrada(t *testing.T) {
	a := montar(t)
	venda1 := a.paga(1)
	id := *a.linhas(venda1)[0].IngressoID
	a.portaria()
	recusado := func(motivo string) {
		t.Helper()
		if _, ok := errors.AsType[venda.Recusa](a.ingressos.DesfazerEntrada(ctx, id, 1, motivo)); !ok {
			t.Errorf("aceitou desfazer com o motivo %q", motivo)
		}
	}
	recusado("sem check-in")
	if _, err := a.ingressos.ObterCheckIn(ctx, id); !errors.Is(err, ingresso.ErrNaoEncontrado) {
		t.Fatalf("sem check-in: %v", err)
	}
	a.entrar(id)
	recusado("  ")
	recusado(strings.Repeat("a", 501))
	if c, err := a.ingressos.ObterCheckIn(ctx, id); err != nil || c.VendaID != venda1 || c.UsadoPor != "Porteiro" {
		t.Fatalf("%+v %v", c, err)
	}
	if err := a.ingressos.DesfazerEntrada(ctx, id, 1, " Toque  errado "); err != nil {
		t.Fatal(err)
	}
	recusado("de novo")
	if got := a.texto(`SELECT count(*) || ' ' || min(motivo) || ' ' || bool_and(usado_em = $1) FROM check_ins_desfeitos`,
		inicioDoEvento); got != "1 Toque errado true" {
		t.Fatalf("registro: %s", got)
	}
	if e := a.entrar(id); e.Situacao != ingresso.Liberado {
		t.Fatalf("não voltou a valer: %+v", e)
	}
}

func TestListaDaPortaria(t *testing.T) {
	a := montar(t)
	id, cancelada := a.paga(3), a.paga(1)
	a.exec("UPDATE titulares SET nome = (ARRAY['Zeca', 'Álvaro', 'bruna'])[id] WHERE venda_id = $1", id)
	if err := a.cobranca.Cancelar(ctx, cancelada, "Pedido do comprador"); err != nil {
		t.Fatal(err)
	}
	a.portaria()
	a.entrar(*a.linhas(id)[0].IngressoID)
	l, err := a.ingressos.ListaDaPortaria(ctx, 1)
	if err != nil || len(l) != 3 {
		t.Fatalf("%+v %v", l, err)
	}
	if l[0].Nome != "Álvaro" || l[1].Nome != "bruna" || l[2].Nome != "Zeca" ||
		l[0].Situacao != ingresso.Liberado || l[2].Situacao != ingresso.Usado || !strings.HasPrefix(l[0].CPF, "***.") {
		t.Fatalf("%+v", l)
	}
}
