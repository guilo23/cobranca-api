package encargos_test

import (
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/evento"
)

func TestValorDoDia(t *testing.T) {
	venc := time.Date(2030, 3, 10, 0, 0, 0, 0, time.UTC)
	p := encargos.Parcela{ValorCentavos: 10000, Vencimento: &venc}
	// n dias depois do vencimento, à hora h em São Paulo.
	dia := func(n int, h int) time.Time { return time.Date(2030, 3, 10+n, h, 0, 0, 0, evento.Fuso) }
	casos := []struct {
		nome string
		em   time.Time
		quer int64
	}{
		{"antes do vencimento", dia(-9, 12), 10000},
		{"no vencimento, 23h59", dia(0, 23).Add(59 * time.Minute), 10000},
		{"1 dia, 0h", dia(1, 0), 10204}, // 2,00 + 0,0333 → 2,04
		{"30 dias", dia(30, 12), 10300},
		{"60 dias", dia(60, 12), 10400},
		{"90 dias", dia(90, 12), 10500},
	}
	for _, c := range casos {
		if got := encargos.ValorDoDia(p, encargos.Vigente, c.em); got != c.quer {
			t.Errorf("%s: %d, quer %d", c.nome, got, c.quer)
		}
	}
	if got := encargos.ValorDoDia(encargos.Parcela{ValorCentavos: 10000}, encargos.Vigente, dia(90, 12)); got != 10000 {
		t.Errorf("sem vencimento: %d", got)
	}
	// Arredonda uma vez, para cima: R$ 33,33 com 1 dia = 66,66 + 1,111 = 67,77 → 68 centavos.
	p.ValorCentavos = 3333
	if got := encargos.ValorDoDia(p, encargos.Vigente, dia(1, 12)); got != 3401 {
		t.Errorf("33,33 com 1 dia: %d", got)
	}
}
