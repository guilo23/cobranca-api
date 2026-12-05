package sincronizacao

import (
	"testing"

	"github.com/guilo23/cobranca-api/internal/planilha"
)

func TestCentavosDaCelula(t *testing.T) {
	numero := func(s string) planilha.Celula { return planilha.Celula{Texto: s, Numero: true} }
	validos := map[planilha.Celula]int64{
		numero("200"): 20000, numero("200.5"): 20050, numero("99.99000000000001"): 9999,
		numero("99.98999999999999"): 9999, numero("2E2"): 20000,
		{Texto: "R$ 1.200,00"}: 120000, {Texto: "200"}: 20000,
	}
	for c, quer := range validos {
		if got, ok := centavosDaCelula(c); !ok || got != quer {
			t.Errorf("%+v = %d, %v; quer %d", c, got, ok, quer)
		}
	}
	for _, c := range []planilha.Celula{numero("10.005"), numero("-1"), numero("1e30"), {Texto: "200.50"}, {Texto: ""}} {
		if got, ok := centavosDaCelula(c); ok {
			t.Errorf("%+v = %d, queria recusa", c, got)
		}
	}
}
