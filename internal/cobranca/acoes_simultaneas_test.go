package cobranca_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// juntos roda as funções ao mesmo tempo e espera todas.
func juntos(fs ...func()) {
	largada := make(chan struct{})
	var wg sync.WaitGroup
	for _, f := range fs {
		wg.Go(func() {
			<-largada
			f()
		})
	}
	close(largada)
	wg.Wait()
}

// Dois cliques em "Quitar" e outro pagamento da mesma parcela, tudo ao mesmo
// tempo: um só quita, e o ingresso sai uma vez.
func TestAceitarComOutroPagamentoAoMesmoTempo(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	a.admin()
	type rodada struct {
		venda, pagamento int64
		outro            pagbank.Pedido
	}
	var rodadas []rodada
	for range 10 {
		a.em(inicio)
		id, token := a.venda("pix", 1, 1)
		if _, err := a.pool.Exec(ctx, `INSERT INTO titulares (venda_id, nome, cpf)
			SELECT v.id, c.nome, c.cpf FROM vendas v JOIN clientes c ON c.id = v.cliente_id WHERE v.id = $1`, id); err != nil {
			t.Fatal(err)
		}
		a.pagar(token)
		a.em(inicio.Add(24 * time.Hour))
		a.conciliar(a.pb.Pagar(a.ultimoPedido().ID, inicio.Add(15*time.Hour))) // QR vencido: não quita
		pg := a.ultimoPagamento()
		a.pagar(token) // QR do dia seguinte
		rodadas = append(rodadas, rodada{id, pg, a.pb.Pagar(a.ultimoPedido().ID, a.relogio())})
	}
	for _, r := range rodadas {
		aceitar := func() {
			_, err := a.svc.Aceitar(ctx, r.pagamento, 1)
			if _, ok := errors.AsType[venda.Recusa](err); err != nil && !ok {
				t.Error(err)
			}
		}
		juntos(aceitar, aceitar, func() {
			if err := a.svc.Conciliar(ctx, r.outro); err != nil {
				t.Error(err)
			}
		})
		// pagamentos, dos quais quitaram ou foram aceitos, e ingressos.
		got := a.texto(`SELECT v.status || ' ' || count(*) || ' ' ||
				count(*) FILTER (WHERE pg.quitou OR pg.aceito_em IS NOT NULL) || ' ' ||
				(SELECT count(*) FROM ingressos WHERE venda_id = v.id) || ' ' ||
				(SELECT count(*) FROM emails WHERE venda_id = v.id AND tipo = 'ingresso')
			FROM vendas v JOIN cobrancas c ON c.venda_id = v.id JOIN parcelas p ON p.cobranca_id = c.id
			JOIN pagamentos pg ON pg.parcela_id = p.id WHERE v.id = $1 GROUP BY v.id`, r.venda)
		if got != "paga 2 1 1 1" {
			t.Errorf("venda %d = %q; quer \"paga 2 1 1 1\"", r.venda, got)
		}
	}
}

// O admin registra o reembolso enquanto chega o aviso da devolução: a entrada
// fica livre e sem alerta, ou bloqueada e com um alerta.
func TestReembolsoComOAvisoAoMesmoTempo(t *testing.T) {
	a := montar(t)
	a.admin()
	for range 10 {
		id, token := a.venda("pix", 1, 1)
		a.pagar(token)
		pedido := a.ultimoPedido().ID
		a.conciliar(a.pb.Pagar(pedido, inicio))
		pg := a.ultimoPagamento()
		aviso := a.pb.Devolver(pedido, 10000)
		juntos(func() {
			if err := a.reembolsar(pg, "100,00", "2030-01-15"); err != nil {
				t.Error(err)
			}
		}, func() {
			if err := a.svc.Conciliar(context.Background(), aviso); err != nil {
				t.Error(err)
			}
		})
		got := a.texto(`SELECT (entrada_bloqueada_em IS NOT NULL) || ' ' ||
				(SELECT count(*) FROM alertas WHERE venda_id = v.id) || ' ' ||
				(SELECT sum(valor_centavos) FROM reembolsos WHERE pagamento_id = $2) || ' ' ||
				(SELECT devolvido_centavos FROM pagamentos WHERE id = $2)
			FROM vendas v WHERE id = $1`, id, pg)
		if got != "false 0 10000 10000" && got != "true 1 10000 10000" {
			t.Errorf("venda %d: bloqueada, alertas, registrado, devolvido = %q", id, got)
		}
	}
}

// Quitar perdoando a diferença numa venda inadimplente: só sai da
// inadimplência sem nenhuma parcela em atraso, e a última deixa a venda paga.
func TestAceitarEmVendaInadimplente(t *testing.T) {
	a := montar(t)
	a.admin()
	id, token := a.venda("pix", 4, 1) // vencem 10/02, 10/03 e 10/04
	a.pagarAgora(token)
	a.em(dia(2030, 3, 20))
	a.processar()
	aceitar := func(parcela int, antes, depois string) {
		t.Helper()
		a.pagar(a.tokenDaParcela(id, parcela))
		p := a.pb.Pagar(a.ultimoPedido().ID, a.relogio())
		p.Transacoes[0].Pago -= 10 // dez centavos a menos: não quita
		a.conciliar(p)
		if got := a.status(id); got != antes {
			t.Fatalf("parcela %d paga a menos: %s; quer %s", parcela, got, antes)
		}
		if _, err := a.svc.Aceitar(context.Background(), a.ultimoPagamento(), 1); err != nil {
			t.Fatal(err)
		}
		if got := a.status(id); got != depois {
			t.Fatalf("parcela %d quitada: %s; quer %s", parcela, got, depois)
		}
	}
	aceitar(2, "inadimplente", "inadimplente") // a 3ª segue em atraso
	aceitar(3, "inadimplente", "parcelando")
	a.em(dia(2030, 4, 5))
	a.processar()
	aceitar(4, "parcelando", "paga")
}
