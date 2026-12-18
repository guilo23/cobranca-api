package cobranca_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// admin cria o usuário 1, que registra as ações.
func (a *ambiente) admin() int64 {
	a.t.Helper()
	a.texto(`INSERT INTO usuarios (email, nome, senha_hash, papel) VALUES ('a@x.com', 'Admin', 'x', 'admin') RETURNING nome`)
	return 1
}

func (a *ambiente) ultimoPagamento() (id int64) {
	a.t.Helper()
	id, err := strconv.ParseInt(a.texto("SELECT max(id)::text FROM pagamentos"), 10, 64)
	if err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *ambiente) reembolsar(pagamento int64, valor, data string) error {
	_, err := a.svc.RegistrarReembolso(context.Background(), pagamento,
		cobranca.Reembolso{Valor: valor, Data: data, Motivo: "Desistiu"}, 1)
	return err
}

func recusou(t *testing.T, err error, trecho string) {
	t.Helper()
	if r, ok := errors.AsType[venda.Recusa](err); !ok || !strings.Contains(r.Error(), trecho) {
		t.Fatalf("erro = %v; quer recusa com %q", err, trecho)
	}
}

func TestReembolsoRegistradoAntesNaoBloqueia(t *testing.T) {
	a := montar(t)
	a.admin()
	id, token := a.venda("pix", 1, 1)
	a.pagar(token)
	pedido := a.ultimoPedido().ID
	a.conciliar(a.pb.Pagar(pedido, inicio.Add(time.Minute)))
	pg := a.ultimoPagamento()
	bloqueada := func() string {
		return a.texto("SELECT (entrada_bloqueada_em IS NOT NULL)::text FROM vendas WHERE id = $1", id)
	}

	if err := a.reembolsar(pg, "40,00", "2030-01-15"); err != nil {
		t.Fatal(err)
	}
	a.conciliar(a.pb.Devolver(pedido, 4000))
	if bloqueada() != "false" || a.alertas() != "" || a.status(id) != "paga" {
		t.Fatalf("devolução registrada: bloqueada = %s, alertas = %q, status = %s", bloqueada(), a.alertas(), a.status(id))
	}
	// Acima do registrado, bloqueia; registrar depois não libera.
	a.conciliar(a.pb.Devolver(pedido, 10000))
	if bloqueada() != "true" || !strings.Contains(a.alertas(), "R$ 100,00") {
		t.Fatalf("acima do registrado: bloqueada = %s, alertas = %q", bloqueada(), a.alertas())
	}
	if err := a.reembolsar(pg, "60,00", "2030-01-15"); err != nil {
		t.Fatal(err)
	}
	if bloqueada() != "true" {
		t.Fatal("registrar depois liberou a entrada sozinho")
	}
}

func TestReembolsoInvalido(t *testing.T) {
	a := montar(t)
	a.admin()
	_, token := a.venda("pix", 1, 1)
	a.pagar(token)
	a.conciliar(a.pb.Pagar(a.ultimoPedido().ID, inicio))
	pg := a.ultimoPagamento()
	for _, c := range []struct{ valor, data, campo string }{
		{"abc", "2030-01-15", "valor"}, {"0", "2030-01-15", "valor"}, {"-5,00", "2030-01-15", "valor"},
		{"100,01", "2030-01-15", "valor"}, {"10,00", "", "data"}, {"10,00", "2030-01-16", "data"},
		{"10,00", "2030-01-14", "data"},
	} {
		erros, ok := errors.AsType[cobranca.Erros](a.reembolsar(pg, c.valor, c.data))
		if !ok || len(erros) != 1 || erros[c.campo] == "" {
			t.Errorf("%+v: %v", c, erros)
		}
	}
	_, err := a.svc.RegistrarReembolso(context.Background(), pg, cobranca.Reembolso{Valor: "10,00", Data: "2030-01-15", Motivo: "  "}, 1)
	if erros, _ := errors.AsType[cobranca.Erros](err); erros["motivo"] == "" {
		t.Errorf("sem motivo: %v", err)
	}
	if err := a.reembolsar(999, "10,00", "2030-01-15"); !errors.Is(err, cobranca.ErrNaoEncontrado) {
		t.Errorf("inexistente: %v", err)
	}
	if got := a.texto("SELECT count(*)::text FROM reembolsos"); got != "0" {
		t.Errorf("reembolsos = %s", got)
	}
}

// Dois registros ao mesmo tempo não passam do valor pago.
func TestReembolsosSimultaneosNaoPassamDoPago(t *testing.T) {
	a := montar(t)
	a.admin()
	id, token := a.venda("pix", 1, 1)
	a.pagar(token)
	a.conciliar(a.pb.Pagar(a.ultimoPedido().ID, inicio))
	pg := a.ultimoPagamento()
	// Vale também para a venda cancelada.
	if err := a.svc.Cancelar(context.Background(), id, "Desistiu"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			err := a.reembolsar(pg, "40,00", "2030-01-15")
			if _, ok := errors.AsType[cobranca.Erros](err); err != nil && !ok {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := a.texto("SELECT sum(valor_centavos)::text FROM reembolsos"); got != "8000" {
		t.Fatalf("registrado = %s", got)
	}
}

func TestAceitarPagamentoQueNaoQuitou(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	a.admin()
	id, token := a.venda("pix", 3, 1)
	a.pagar(token)
	// QR pago depois da validade: registra, não quita.
	pago := inicio.Add(14*time.Hour + 10*time.Minute) // 16/01, 00:10
	a.em(inicio.Add(72 * time.Hour))
	a.conciliar(a.pb.Pagar(a.ultimoPedido().ID, pago))
	if a.status(id) != "aguardando_pagamento" {
		t.Fatalf("status = %s", a.status(id))
	}
	pg := a.ultimoPagamento()
	if v, err := a.svc.Aceitar(ctx, pg, 1); err != nil || v != id {
		t.Fatalf("aceitar = %d, %v", v, err)
	}
	// Como se tivesse quitado na hora: calendário pela data do pagamento.
	if a.status(id) != "parcelando" || a.vencimentos(id) == "" {
		t.Fatalf("status = %s, vencimentos = %q", a.status(id), a.vencimentos(id))
	}
	if got := a.texto("SELECT (quitada_em = $1)::text FROM parcelas WHERE numero = 1", pago); got != "true" {
		t.Fatal("a parcela não foi quitada na data do pagamento")
	}
	// O que houve na chegada continua registrado.
	if got := a.texto("SELECT quitou || ':' || motivo || ':' || aceito_por FROM pagamentos"); got != "false:o comprador pagou o código Pix depois de ele vencer:1" {
		t.Fatalf("pagamento = %s", got)
	}
	_, err := a.svc.Aceitar(ctx, pg, 1)
	recusou(t, err, "já está quitada")
	if _, err := a.svc.Aceitar(ctx, 999, 1); !errors.Is(err, cobranca.ErrNaoEncontrado) {
		t.Fatalf("inexistente: %v", err)
	}
}

func TestAceitarRecusado(t *testing.T) {
	ctx := context.Background()
	atrasado := func(t *testing.T) (*ambiente, int64, int64) {
		a := montar(t)
		a.admin()
		id, token := a.venda("pix", 1, 1)
		a.pagar(token)
		a.em(inicio.Add(16 * time.Hour))
		a.conciliar(a.pb.Pagar(a.ultimoPedido().ID, inicio.Add(15*time.Hour)))
		return a, id, a.ultimoPagamento()
	}
	t.Run("venda cancelada", func(t *testing.T) {
		a, id, pg := atrasado(t)
		if err := a.svc.Cancelar(ctx, id, "x"); err != nil {
			t.Fatal(err)
		}
		_, err := a.svc.Aceitar(ctx, pg, 1)
		recusou(t, err, "cancelada")
	})
	t.Run("pagamento devolvido", func(t *testing.T) {
		a, id, pg := atrasado(t)
		if err := a.reembolsar(pg, "100,00", "2030-01-16"); err != nil {
			t.Fatal(err)
		}
		_, err := a.svc.Aceitar(ctx, pg, 1)
		recusou(t, err, "já foi devolvido")
		if a.status(id) != "aguardando_pagamento" {
			t.Fatalf("status = %s", a.status(id))
		}
	})
}

func TestNovoLinkDeQualquerParcela(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	id, primeiro := a.venda("pix", 3, 1)
	a.pagarAgora(primeiro)
	// 2ª vence em 10/02: sem link até 7 dias antes.
	_, err := a.svc.NovoLink(ctx, id, 2)
	recusou(t, err, "ainda não tem link")
	_, err = a.svc.NovoLink(ctx, id, 1)
	recusou(t, err, "já está quitada")

	a.em(dia(2030, 2, 20)) // em atraso
	a.processar()
	antigo := a.tokenDaParcela(id, 2)
	novo, err := a.svc.NovoLink(ctx, id, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Pagar(ctx, antigo); !errors.Is(err, cobranca.ErrLinkInvalido) {
		t.Fatalf("link antigo: %v", err)
	}
	if d := a.pagar(novo); d.Numero != 2 || d.ValorCentavos <= 3333 {
		t.Fatalf("destino = %+v", d)
	}
	if got := a.texto(`SELECT string_agg(status || ':' || prioridade, ' ' ORDER BY id) FROM emails
		WHERE tipo = 'pagamento' AND parcela = 2`); got != "cancelado:1 pendente:4" {
		t.Fatalf("e-mails = %s", got)
	}
}
