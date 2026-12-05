package dinheiro

import "testing"

func TestInterpretar(t *testing.T) {
	validos := map[string]int64{
		"0": 0, "1": 100, "0,01": 1, "10,5": 1050, "10,50": 1050,
		"1234,56": 123456, "1.234,56": 123456, "1.000.000": 100000000,
		" R$ 99,90 ": 9990, "0,29": 29,
	}
	for entrada, quer := range validos {
		got, err := Interpretar(entrada)
		if err != nil || got != quer {
			t.Errorf("Interpretar(%q) = %d, %v; quer %d", entrada, got, err, quer)
		}
	}
	for _, entrada := range []string{"", "abc", "-1", "10.50", "1,234", "1,", ",5", "1.23,00", "1e3", "99999999999999999999"} {
		if got, err := Interpretar(entrada); err == nil {
			t.Errorf("Interpretar(%q) = %d, queria erro", entrada, got)
		}
	}
}

func TestFormatar(t *testing.T) {
	casos := []struct {
		centavos     int64
		texto, reais string
	}{
		{0, "0,00", "R$ 0,00"},
		{5, "0,05", "R$ 0,05"},
		{123456, "1234,56", "R$ 1.234,56"},
		{100000000, "1000000,00", "R$ 1.000.000,00"},
	}
	for _, c := range casos {
		if got := Texto(c.centavos); got != c.texto {
			t.Errorf("Texto(%d) = %q", c.centavos, got)
		}
		if got := Reais(c.centavos); got != c.reais {
			t.Errorf("Reais(%d) = %q", c.centavos, got)
		}
	}
}
