// Package encargos é o único lugar que decide quanto uma parcela vale num dia.
// Página do link, conferência do pagamento e telas pedem o valor aqui.
//
// Cada cobrança guarda a Regra da época em que foi criada, então mudar a
// Vigente afeta só as vendas novas.
package encargos

import (
	"time"

	"github.com/guilo23/cobranca-api/internal/evento"
)

// Regra são os parâmetros dos encargos de atraso. Percentuais em pontos-base
// (200 = 2%).
type Regra struct {
	MultaBP    int // multa única por atraso
	JurosMesBP int // juros simples ao mês
	DiasNoMes  int // mês comercial usado para os juros proporcionais
}

// Vigente é a regra aplicada às cobranças criadas a partir de agora.
var Vigente = Regra{MultaBP: 200, JurosMesBP: 100, DiasNoMes: 30}

// Parcela é o mínimo que o cálculo precisa saber.
type Parcela struct {
	ValorCentavos int64
	// Vencimento como data civil (meia-noite UTC do dia); nil se não há
	// vencimento, como na 1ª parcela.
	Vencimento *time.Time
}

// Data é o dia civil de t em America/Sao_Paulo, como meia-noite UTC: o mesmo
// formato que o pgx devolve para uma coluna date.
func Data(t time.Time) time.Time {
	a, m, d := t.In(evento.Fuso).Date()
	return time.Date(a, m, d, 0, 0, 0, 0, time.UTC)
}

// DiasDeAtraso conta os dias entre o vencimento e `dia` (America/Sao_Paulo):
// 0 até o próprio vencimento, 1 no dia seguinte. Sem vencimento, 0.
func DiasDeAtraso(p Parcela, dia time.Time) int {
	if p.Vencimento == nil {
		return 0
	}
	d := int(Data(dia).Sub(*p.Vencimento).Hours() / 24)
	return max(d, 0)
}

// ValorDoDia devolve o valor a cobrar na data `dia` (America/Sao_Paulo).
//
// Sem vencimento, ou até o próprio dia do vencimento, é o valor nominal. Em
// atraso: multa única mais juros simples proporcionais aos dias, sobre o
// valor nominal, arredondados para cima ao centavo (qualquer fração sobe).
func ValorDoDia(p Parcela, r Regra, dia time.Time) int64 {
	dias := DiasDeAtraso(p, dia)
	if dias == 0 {
		return p.ValorCentavos
	}
	// encargos = valor × (multa + juros × dias / diasNoMes) / 10000, numa
	// fração só, para arredondar uma vez.
	num := p.ValorCentavos * (int64(r.MultaBP)*int64(r.DiasNoMes) + int64(r.JurosMesBP)*int64(dias))
	den := int64(10000) * int64(r.DiasNoMes)
	return p.ValorCentavos + (num+den-1)/den
}
