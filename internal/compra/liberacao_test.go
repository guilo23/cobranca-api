package compra_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/compra"
	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/email/falso"
	"github.com/guilo23/cobranca-api/internal/evento"
)

func (a *ambiente) liberar(ev int64) int {
	a.t.Helper()
	n, err := a.svc.LiberarExtras(context.Background(), ev)
	if err != nil {
		a.t.Fatal(err)
	}
	return n
}

func (a *ambiente) contar(sql string, args ...any) (n int) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

func (a *ambiente) mudarStatus(vendaID int64, st string) {
	a.t.Helper()
	if _, err := a.pool.Exec(context.Background(), `UPDATE vendas SET status = $2,
		motivo_rejeicao = CASE WHEN $2 = 'rejeitada' THEN 'x' END,
		cancelada_em = CASE WHEN $2 = 'cancelada' THEN now() END,
		motivo_cancelamento = CASE WHEN $2 = 'cancelada' THEN 'x' END WHERE id = $1`, vendaID, st); err != nil {
		a.t.Fatal(err)
	}
}

// linkDaLiberacao devolve o token do link em aberto enviado ao pacote.
func (a *ambiente) linkDaLiberacao(vendaPacote int64) (token string) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), `SELECT token::text FROM links_de_compra
		WHERE venda_pacote_id = $1 AND ate_fim_das_vendas AND revogado_em IS NULL`, vendaPacote).Scan(&token); err != nil {
		a.t.Fatal(err)
	}
	return token
}

func (a *ambiente) obter(ev int64) evento.Evento {
	a.t.Helper()
	e, err := a.ev.Obter(context.Background(), ev)
	if err != nil {
		a.t.Fatal(err)
	}
	return e
}

func (a *ambiente) irPara(t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.agora = t
}

func (a *ambiente) processar() {
	a.t.Helper()
	if err := a.svc.ProcessarLiberacoes(context.Background()); err != nil {
		a.t.Fatal(err)
	}
}

func TestLiberarTiraOLimiteMasNaoAsVagas(t *testing.T) {
	a := montar(t)
	ev := a.evento(12, 2, 1) // 12 vagas, limite de 1 extra
	pacote := a.pacotePago(ev, cpfs[0], 0)
	if _, err := a.comprarExtras(pacote, 2); err == nil {
		t.Fatal("acima do limite aceito antes de liberar")
	}
	if n := a.liberar(ev); n != 1 {
		t.Fatalf("e-mails = %d", n)
	}
	tk := a.linkDaLiberacao(pacote)
	_, err := a.svc.Comprar(context.Background(), tk, soExtras(11))
	recusaGeral(t, err, "Restam apenas 10 ingressos para este evento.")
	if _, err := a.svc.Comprar(context.Background(), tk, soExtras(5)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Comprar(context.Background(), tk, soExtras(1)); !errors.Is(err, compra.ErrLinkUsado) {
		t.Fatalf("reuso: %v", err)
	}
	// Vale também para os extras do formulário do pacote.
	if _, err := a.comprar(ev, cpfs[1], 3); err != nil {
		t.Fatal(err)
	}
	if got := a.ocupadas(ev); got != 12 {
		t.Fatalf("ocupadas = %d", got)
	}
}

func TestExtrasSimultaneosDepoisDeLiberar(t *testing.T) {
	a := montar(t)
	ev := a.evento(20, 1, 1)
	var tokens []string
	var pacotes []int64
	for _, c := range cpfs {
		pacotes = append(pacotes, a.pacotePago(ev, c, 0))
	}
	a.liberar(ev)
	for _, p := range pacotes {
		tokens = append(tokens, a.linkDaLiberacao(p))
	}
	var wg sync.WaitGroup
	for _, tk := range tokens { // 10 vagas livres; 10 pedidos de 3
		wg.Go(func() { a.svc.Comprar(context.Background(), tk, soExtras(3)) })
	}
	wg.Wait()
	if got := a.ocupadas(ev); got != 19 {
		t.Fatalf("ocupadas = %d; quer 19 (três compras de 3)", got)
	}
}

func TestLiberarRecusado(t *testing.T) {
	ctx := context.Background()
	recusa := func(t *testing.T, a *ambiente, ev int64, trecho string) {
		t.Helper()
		_, err := a.svc.LiberarExtras(ctx, ev)
		if r, ok := errors.AsType[compra.Recusa](err); !ok || !strings.Contains(string(r), trecho) {
			t.Errorf("erro = %v; quer recusa com %q", err, trecho)
		}
		if err := a.svc.ProgramarLiberacao(ctx, ev, 30); !errors.As(err, new(compra.Recusa)) {
			t.Errorf("programar: %v", err)
		}
		if n := a.contar("SELECT count(*) FROM emails"); n != 0 {
			t.Errorf("e-mails = %d", n)
		}
	}
	a := montar(t)
	cheio := a.evento(3, 2, 1)
	a.pacotePago(cheio, cpfs[0], 1)
	recusa(t, a, cheio, "não há vagas sobrando")
	rascunho := a.evento(10, 1, 1)
	if err := a.ev.VoltarParaRascunho(ctx, rascunho); err != nil {
		t.Fatal(err)
	}
	recusa(t, a, rascunho, "não está publicado")
	ev := a.evento(10, 1, 1)
	a.irPara(time.Date(2029, 12, 1, 0, 0, 0, 0, evento.Fuso))
	recusa(t, a, ev, "ainda não abriram")
	a.irPara(time.Date(2030, 6, 1, 0, 0, 0, 0, evento.Fuso))
	recusa(t, a, ev, "já terminaram")
	if _, err := a.svc.LiberarExtras(ctx, 999); !errors.Is(err, evento.ErrNaoEncontrado) {
		t.Errorf("inexistente: %v", err)
	}
}

func TestLiberacaoNaoVolta(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento(50, 1, 2)
	pacote := a.pacotePago(ev, cpfs[0], 0)
	a.liberar(ev)
	if _, err := a.svc.LiberarExtras(ctx, ev); !errors.As(err, new(compra.Recusa)) {
		t.Fatalf("segunda liberação: %v", err)
	}
	if err := a.svc.ProgramarLiberacao(ctx, ev, 5); !errors.As(err, new(compra.Recusa)) {
		t.Fatalf("programar liberado: %v", err)
	}
	if err := a.svc.CancelarLiberacao(ctx, ev); !errors.As(err, new(compra.Recusa)) {
		t.Fatalf("cancelar liberado: %v", err)
	}
	// O limite digitado é ignorado, mesmo inválido, e não prende a capacidade.
	for _, limite := range []string{"1", "abc", ""} {
		f := formEvento(2, 1, 1)
		f.LimitePorComprador = limite
		if err := a.ev.Atualizar(ctx, ev, f); err != nil {
			t.Fatalf("limite %q: %v", limite, err)
		}
	}
	if err := a.ev.Atualizar(ctx, ev, formEvento(50, 1, 1)); err != nil {
		t.Fatal(err)
	}
	if err := a.ev.VoltarParaRascunho(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if err := a.ev.Publicar(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if e := a.obter(ev); e.ExtrasLiberadosEm == nil || *e.LimitePorComprador != 2 {
		t.Fatalf("evento = %+v", e)
	}
	if _, err := a.svc.Comprar(ctx, a.linkDaLiberacao(pacote), soExtras(9)); err != nil {
		t.Fatal(err)
	}
	if n := a.contar("SELECT count(*) FROM emails"); n != 1 {
		t.Fatalf("e-mails = %d", n)
	}
}

func TestQuemRecebeOLinkDaLiberacao(t *testing.T) {
	a := montar(t)
	ev, outro := a.evento(100, 1, 5), a.evento(100, 1, 5)
	status := []string{"parcelando", "paga", "inadimplente", "pendente", "aguardando_titulares", "aguardando_pagamento",
		"rejeitada", "expirada", "cancelada"}
	var quer []int64
	for i, st := range status {
		id, err := a.comprar(ev, cpfs[i], 0)
		if err != nil {
			t.Fatal(err)
		}
		a.mudarStatus(id, st)
		if i < 3 {
			quer = append(quer, id)
		}
	}
	a.pacotePago(outro, cpfs[0], 0)
	// Uma venda de extras paga não recebe um segundo e-mail.
	extras, err := a.comprarExtras(quer[0], 1)
	if err != nil {
		t.Fatal(err)
	}
	a.pagar(extras)
	if n, err := a.svc.CompradoresDaLiberacao(context.Background(), ev); err != nil || n != 3 {
		t.Fatalf("previstos = %d, %v", n, err)
	}
	if n := a.liberar(ev); n != 3 {
		t.Fatalf("e-mails = %d", n)
	}
	var vendas []int64
	if err := a.pool.QueryRow(context.Background(), `SELECT array_agg(venda_id ORDER BY venda_id) FROM emails
		WHERE tipo = 'extras' AND prioridade = 5`).Scan(&vendas); err != nil || !slices.Equal(vendas, quer) {
		t.Fatalf("vendas = %v, %v; quer %v", vendas, err, quer)
	}
	for _, id := range quer { // o do inadimplente também abre
		if _, err := a.svc.Abrir(context.Background(), a.linkDaLiberacao(id)); err != nil {
			t.Errorf("venda %d: %v", id, err)
		}
	}
	// Só com os extras liberados o admin repõe o link do inadimplente.
	a.linkDeExtras(quer[2])
	if _, err := a.svc.GerarLinkDeExtras(context.Background(), a.contarVenda(ev, "aguardando_pagamento"), false); !errors.As(err, new(compra.Recusa)) {
		t.Errorf("link sem o 1º pagamento: %v", err)
	}
}

func (a *ambiente) contarVenda(ev int64, st string) int64 {
	a.t.Helper()
	return int64(a.contar("SELECT id FROM vendas WHERE evento_id = $1 AND status = $2", ev, st))
}

// O link vale até o fim das vendas, muito além das 48h, e acompanha a mudança.
func TestLinkDaLiberacaoAcompanhaOFimDasVendas(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento(100, 1, 5)
	pacote := a.pacotePago(ev, cpfs[0], 0)
	a.liberar(ev)
	tk := a.linkDaLiberacao(pacote)
	mudarFim := func(fim string) {
		t.Helper()
		f := formEvento(100, 1, 5)
		f.VendasFim = fim
		if err := a.ev.Atualizar(ctx, ev, f); err != nil {
			t.Fatal(err)
		}
	}
	vale := func(quer bool) {
		t.Helper()
		_, err := a.svc.Abrir(ctx, tk)
		if quer && err != nil || !quer && !errors.Is(err, compra.ErrLinkInvalido) {
			t.Fatalf("abrir em %v: %v; quer valer = %v", a.agora, err, quer)
		}
		links, err := a.svc.ListarLinks(ctx, ev)
		if err != nil || (links[0].Situacao(a.agora) == "aberto") != quer {
			t.Fatalf("histórico = %+v, %v", links[0], err)
		}
	}
	a.irPara(time.Date(2030, 5, 31, 12, 0, 0, 0, evento.Fuso))
	vale(true)
	a.irPara(time.Date(2030, 6, 2, 12, 0, 0, 0, evento.Fuso))
	vale(false)
	mudarFim("2030-06-05T00:00")
	vale(true)
	mudarFim("2030-06-02T00:00")
	vale(false)
}

func TestLiberacaoProgramada(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento(100, 1, 1) // 10/06/2030 às 20h; vendas até 01/06
	pacote := a.pacotePago(ev, cpfs[0], 0)
	for _, dias := range []int{0, -1, 366, 9, 200} { // 9: depois do fim das vendas; 200: já passou
		if err := a.svc.ProgramarLiberacao(ctx, ev, dias); !errors.As(err, new(compra.Recusa)) {
			t.Errorf("%d dias: %v", dias, err)
		}
	}
	for _, dias := range []int{30, 20} { // a segunda muda a primeira
		if err := a.svc.ProgramarLiberacao(ctx, ev, dias); err != nil {
			t.Fatal(err)
		}
	}
	// A data muda, e a programação acompanha: 25/06 menos 20 dias, às 9h.
	f := formEvento(100, 1, 1)
	f.Data, f.VendasFim = "2030-06-25T20:00", "2030-06-20T00:00"
	if err := a.ev.Atualizar(ctx, ev, f); err != nil {
		t.Fatal(err)
	}
	hora := time.Date(2030, 6, 5, 9, 0, 0, 0, evento.Fuso)
	if p := a.obter(ev).LiberacaoProgramada(); p == nil || !p.Equal(hora) {
		t.Fatalf("programada para %v", p)
	}
	a.irPara(hora.Add(-time.Second))
	a.processar()
	if a.obter(ev).ExtrasLiberadosEm != nil {
		t.Fatal("liberou antes da hora")
	}
	a.irPara(hora.Add(3 * time.Hour)) // o servidor ficou fora do ar
	a.processar()
	a.processar()
	e := a.obter(ev)
	if e.ExtrasLiberadosEm == nil || e.LiberarExtrasDias != nil {
		t.Fatalf("evento = %+v", e)
	}
	if n := a.contar("SELECT count(*) FROM emails"); n != 1 {
		t.Fatalf("e-mails = %d", n)
	}
	if n := a.contar("SELECT count(*) FROM alertas"); n != 0 {
		t.Fatalf("alertas = %d", n)
	}
	a.linkDaLiberacao(pacote)
}

func TestCancelarProgramacao(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento(100, 1, 1)
	a.pacotePago(ev, cpfs[0], 0)
	if err := a.svc.ProgramarLiberacao(ctx, ev, 20); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.CancelarLiberacao(ctx, ev); err != nil {
		t.Fatal(err)
	}
	a.irPara(time.Date(2030, 5, 30, 0, 0, 0, 0, evento.Fuso))
	a.processar()
	if a.obter(ev).ExtrasLiberadosEm != nil || a.contar("SELECT count(*) FROM emails") != 0 {
		t.Fatal("a programação cancelada aconteceu")
	}
}

// Sem vagas, em rascunho ou com as vendas encerradas, a programada não
// acontece, avisa uma vez e não tenta de novo.
func TestProgramadaQueNaoPodeAcontecer(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		nome, trecho string
		impedir      func(a *ambiente, ev int64)
	}{
		{"sem vagas", "não há vagas sobrando", func(a *ambiente, ev int64) {
			if _, err := a.comprar(ev, cpfs[1], 1); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"rascunho", "não está publicado", func(a *ambiente, ev int64) {
			if err := a.ev.VoltarParaRascunho(ctx, ev); err != nil {
				a.t.Fatal(err)
			}
		}},
		{"vendas encerradas", "já terminaram", func(a *ambiente, ev int64) {
			f := formEvento(3, 1, 1)
			f.VendasFim = "2030-05-01T00:00"
			if err := a.ev.Atualizar(ctx, ev, f); err != nil {
				a.t.Fatal(err)
			}
		}},
	} {
		t.Run(c.nome, func(t *testing.T) {
			a := montar(t)
			ev := a.evento(3, 1, 1)
			pacote := a.pacotePago(ev, cpfs[0], 0)
			if err := a.svc.ProgramarLiberacao(ctx, ev, 20); err != nil {
				t.Fatal(err)
			}
			c.impedir(a, ev)
			a.irPara(time.Date(2030, 5, 21, 9, 0, 0, 0, evento.Fuso))
			a.processar()
			a.mudarStatus(pacote, "cancelada") // abre vaga: não tenta de novo
			a.processar()
			e := a.obter(ev)
			if e.ExtrasLiberadosEm != nil || e.LiberarExtrasDias != nil || a.contar("SELECT count(*) FROM emails") != 0 {
				t.Fatalf("evento = %+v", e)
			}
			if n := a.contar("SELECT count(*) FROM alertas WHERE mensagem LIKE '%' || $1 || '%'", c.trecho); n != 1 {
				t.Fatalf("alertas = %d", n)
			}
		})
	}
}

// Trazer o evento para perto não pode disparar os e-mails sozinho.
func TestDataNovaComAHoraJaPassadaCancelaAProgramacao(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento(100, 1, 1)
	a.pacotePago(ev, cpfs[0], 0)
	if err := a.svc.ProgramarLiberacao(ctx, ev, 20); err != nil {
		t.Fatal(err)
	}
	f := formEvento(100, 1, 1)
	f.Data, f.VendasFim = "2030-01-30T20:00", "2030-01-30T00:00"
	if err := a.ev.Atualizar(ctx, ev, f); err != nil {
		t.Fatal(err)
	}
	a.processar()
	if e := a.obter(ev); e.LiberarExtrasDias != nil || e.ExtrasLiberadosEm != nil {
		t.Fatalf("evento = %+v", e)
	}
	if n := a.contar("SELECT count(*) FROM alertas WHERE mensagem LIKE '%a data do evento mudou%'"); n != 1 {
		t.Fatalf("alertas = %d", n)
	}
}

func TestLiberacoesSimultaneasLiberamUmaVez(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento(100, 1, 1)
	for _, c := range cpfs[:4] {
		a.pacotePago(ev, c, 0)
	}
	if err := a.svc.ProgramarLiberacao(ctx, ev, 20); err != nil {
		t.Fatal(err)
	}
	a.irPara(time.Date(2030, 5, 21, 9, 0, 0, 0, evento.Fuso))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := a.svc.ProcessarLiberacoes(ctx); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if _, err := a.svc.LiberarExtras(ctx, ev); err != nil && !errors.As(err, new(compra.Recusa)) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := a.contar("SELECT count(*) FROM emails"); n != 4 {
		t.Fatalf("e-mails = %d", n)
	}
	if n := a.contar("SELECT count(*) FROM links_de_compra WHERE ate_fim_das_vendas"); n != 4 {
		t.Fatalf("links = %d", n)
	}
	if n := a.contar("SELECT count(*) FROM alertas"); n != 0 {
		t.Fatalf("alertas = %d", n)
	}
}

// O e-mail leva o link que abre o formulário; o que perdeu o sentido na fila
// não sai.
func TestEmailDaLiberacao(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento(100, 1, 1)
	recebe, revogado, usado := a.pacotePago(ev, cpfs[0], 0), a.pacotePago(ev, cpfs[1], 0), a.pacotePago(ev, cpfs[2], 0)
	a.liberar(ev)
	if _, err := a.pool.Exec(ctx, "UPDATE links_de_compra SET revogado_em = now() WHERE venda_pacote_id = $1", revogado); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Comprar(ctx, a.linkDaLiberacao(usado), soExtras(1)); err != nil {
		t.Fatal(err)
	}
	caixa := &falso.Enviador{}
	fila := email.NovaFila(a.pool, caixa, "https://ingressos.exemplo", func() time.Time { return a.agora })
	if err := fila.Processar(ctx); err != nil {
		t.Fatal(err)
	}
	ms := caixa.Enviadas()
	if len(ms) != 1 {
		t.Fatalf("enviados = %d", len(ms))
	}
	for _, corpo := range []string{ms[0].Texto, ms[0].HTML} {
		if !strings.Contains(corpo, "https://ingressos.exemplo/comprar/"+a.linkDaLiberacao(recebe)) ||
			!strings.Contains(corpo, "01/06/2030 às 00:00") {
			t.Errorf("corpo = %s", corpo)
		}
	}
	if n := a.contar("SELECT count(*) FROM emails WHERE status = 'cancelado' AND token IS NULL"); n != 2 {
		t.Fatalf("cancelados = %d", n)
	}
}
