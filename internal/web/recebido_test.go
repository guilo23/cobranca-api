package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLerPeriodo(t *testing.T) {
	// 01h de 10/03 em UTC ainda é 09/03 em São Paulo.
	agora := time.Date(2030, 3, 10, 1, 0, 0, 0, time.UTC)
	for consulta, want := range map[string]string{
		"":                              "08/02/2030 a 09/03/2030",
		"?de=2030-01-05&ate=2030-01-20": "05/01/2030 a 20/01/2030",
		"?de=2030-01-20&ate=2030-01-05": "05/01/2030 a 20/01/2030",
		"?de=ontem&ate=2030-01-20":      "08/02/2030 a 09/03/2030 (aviso)",
		"?de=2020-01-01&ate=2030-01-20": "20/01/2029 a 20/01/2030 (aviso)",
		"?de=2029-01-20&ate=2030-01-20": "20/01/2029 a 20/01/2030",
	} {
		p := lerPeriodo(httptest.NewRequest("GET", "/"+consulta, nil), agora)
		got := dia(p.De) + " a " + dia(p.Ate)
		if p.Aviso != "" {
			got += " (aviso)"
		}
		if got != want {
			t.Errorf("%q: %s, quer %s", consulta, got, want)
		}
	}
}

func TestRecebidoPorDiaNasPaginas(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	evento := eventoAberto(t, a.pool)
	for _, rota := range []string{"/", evento, evento + "?de=2030-01-01&ate=2030-01-31"} {
		_, corpo := a.pedir(t, "GET", rota, nil)
		if !strings.Contains(corpo, "Recebido por dia") || !strings.Contains(corpo, `&#34;tipo&#34;:&#34;dias&#34;`) ||
			!strings.Contains(corpo, `name="de"`) || !strings.Contains(corpo, "Nenhum valor recebido no período.") {
			t.Errorf("%s: sem o gráfico de recebido por dia", rota)
		}
	}
	_, corpo := a.pedir(t, "GET", evento+"?de=2030-01-01&ate=2030-01-31", nil)
	if !strings.Contains(corpo, `value="2030-01-01"`) || !strings.Contains(corpo, "Total de 01/01/2030 a 31/01/2030") {
		t.Error("período escolhido não aparece")
	}
}
