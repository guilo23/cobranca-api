package visao_test

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// pagarEm registra um pagamento que quita a parcela, na hora dada.
func (a *ambiente) pagarEm(parcela, valor, juros, devolvido int64, quando time.Time) {
	a.t.Helper()
	a.n++
	ref := fmt.Sprintf("ref-%d", a.n)
	pedido := a.id(`INSERT INTO pedidos_pagbank (parcela_id, tipo, reference_id, valor_centavos, valido_ate)
		VALUES ($1, 'pix', $2, 10000, $3)`, parcela, ref, quando)
	a.id(`INSERT INTO pagamentos (parcela_id, pedido_id, transacao_id, valor_centavos, juros_centavos, devolvido_centavos,
		pago_em, quitou) VALUES ($1, $2, $3, $4, $5, $6, $7, true)`, parcela, pedido, ref, valor, juros, devolvido, quando)
	a.exec("UPDATE parcelas SET quitada_em = $2 WHERE id = $1", parcela, quando)
}

func TestRecebidoPorDia(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	sp := func(dia, hora string) time.Time {
		t, err := time.ParseInLocation("2006-01-02 15:04", dia+" "+hora, time.FixedZone("BRT", -3*3600))
		if err != nil {
			a.t.Fatal(err)
		}
		return t
	}
	festa := a.evento("Festa", agora.AddDate(0, 1, 0), "publicado")
	baile := a.evento("Baile", agora.AddDate(0, 1, 0), "publicado")

	_, p := a.venda(festa, "paga", "")
	a.pagarEm(p[0], 10000, 0, 0, sp("2030-05-01", "10:00"))
	_, p = a.venda(festa, "paga", "")
	a.pagarEm(p[0], 10424, 424, 0, sp("2030-05-01", "23:30")) // ainda 01/05 em São Paulo; 02/05 em UTC
	_, p = a.venda(festa, "paga", "")
	a.pagarEm(p[0], 10000, 0, 2500, sp("2030-05-03", "00:10")) // devolução descontada no dia do pagamento
	_, p = a.venda(festa, "paga", "")
	a.pagarEm(p[0], 10000, 0, 0, sp("2030-04-30", "23:59")) // fora do período
	_, p = a.venda(baile, "paga", "")
	a.pagarEm(p[0], 10000, 0, 0, sp("2030-05-02", "12:00"))

	de, ate := time.Date(2030, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2030, 5, 4, 0, 0, 0, 0, time.UTC)
	resumo := func(eventoID int64) string {
		dias, err := a.svc.RecebidoPorDia(ctx, eventoID, de, ate)
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, d := range dias {
			s += fmt.Sprintf("%s=%d ", d.Data.Format("02/01"), d.RecebidoCentavos)
		}
		return s
	}
	if got, want := resumo(festa), "01/05=20000 02/05=0 03/05=7500 04/05=0 "; got != want {
		t.Errorf("festa: %s, quer %s", got, want)
	}
	if got, want := resumo(0), "01/05=20000 02/05=10000 03/05=7500 04/05=0 "; got != want {
		t.Errorf("todos: %s, quer %s", got, want)
	}

	// Com o período cobrindo tudo, a soma é o recebido do resumo do evento.
	de = time.Date(2030, 4, 1, 0, 0, 0, 0, time.UTC)
	dias, err := a.svc.RecebidoPorDia(ctx, festa, de, ate)
	if err != nil {
		t.Fatal(err)
	}
	var soma int64
	for _, d := range dias {
		soma += d.RecebidoCentavos
	}
	r, err := a.svc.ResumirEvento(ctx, festa)
	if err != nil || soma != r.RecebidoCentavos || len(dias) != 34 {
		t.Errorf("soma = %d, resumo = %d, dias = %d, %v", soma, r.RecebidoCentavos, len(dias), err)
	}
}
