package venda

import (
	"errors"
	"math"
)

// Tipo diz se a venda é do pacote (com ou sem extras) ou só de extras
// (ADR 0012).
type Tipo string

const (
	TipoPacote Tipo = "pacote"
	TipoExtras Tipo = "extras"
)

// Texto é o tipo para mostrar na tela.
func (t Tipo) Texto() string {
	if t == TipoExtras {
		return "extras"
	}
	return "pacote"
}

// Precos é a cópia dos preços que a venda guarda. Na venda de extras, o
// pacote não entra: Pacote e IngressosNoPacote são zero.
type Precos struct {
	Pacote            int64 // centavos
	IngressosNoPacote int   // o do comprador e os brindes
	Extra             int64 // centavos por ingresso extra
}

// SoExtras são os preços de uma venda de extras.
func (p Precos) SoExtras() Precos { return Precos{Extra: p.Extra} }

// ErrTotalGrande: a conta não cabe em int64.
var ErrTotalGrande = errors.New("total grande demais")

// Total é o valor da venda: pacote + extra × extras. É a mesma conta da
// constraint total_confere do banco.
func (p Precos) Total(extras int) (int64, error) {
	if extras < 0 || p.Pacote < 0 || p.Extra <= 0 {
		return 0, errors.New("preços ou extras inválidos")
	}
	if int64(extras) > (math.MaxInt64-p.Pacote)/p.Extra {
		return 0, ErrTotalGrande
	}
	return p.Pacote + p.Extra*int64(extras), nil
}

// Ingressos é a quantidade de ingressos da venda (titulares e PDFs).
func (p Precos) Ingressos(extras int) int { return p.IngressosNoPacote + extras }
