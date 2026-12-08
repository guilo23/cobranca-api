package venda_test

import (
	"errors"
	"math"
	"testing"

	"github.com/guilo23/cobranca-api/internal/venda"
)

func TestTotal(t *testing.T) {
	pacote := venda.Precos{Pacote: 50000, IngressosNoPacote: 3, Extra: 5000}
	casos := []struct {
		nome      string
		precos    venda.Precos
		extras    int
		total     int64
		ingressos int
	}{
		{"só pacote", pacote, 0, 50000, 3},
		{"pacote + 1 extra", pacote, 1, 55000, 4},
		{"pacote + 4 extras", pacote, 4, 70000, 7},
		{"pacote com só o ingresso do comprador", venda.Precos{Pacote: 100, IngressosNoPacote: 1, Extra: 1}, 0, 100, 1},
		{"só extras", pacote.SoExtras(), 2, 10000, 2},
		{"centavos quebrados", venda.Precos{Pacote: 33333, IngressosNoPacote: 1, Extra: 777}, 3, 35664, 4},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			total, err := c.precos.Total(c.extras)
			if err != nil || total != c.total {
				t.Fatalf("Total(%d) = %d, %v; queria %d", c.extras, total, err, c.total)
			}
			if n := c.precos.Ingressos(c.extras); n != c.ingressos {
				t.Fatalf("Ingressos(%d) = %d; queria %d", c.extras, n, c.ingressos)
			}
		})
	}
}

func TestTotalInvalido(t *testing.T) {
	if _, err := (venda.Precos{Pacote: 1, Extra: math.MaxInt64 / 2}).Total(3); !errors.Is(err, venda.ErrTotalGrande) {
		t.Fatalf("estouro: %v", err)
	}
	if _, err := (venda.Precos{Pacote: 1, Extra: 0}).Total(0); err == nil {
		t.Fatal("extra zero aceito")
	}
	if _, err := (venda.Precos{Pacote: 1, Extra: 1}).Total(-1); err == nil {
		t.Fatal("extras negativos aceitos")
	}
}
