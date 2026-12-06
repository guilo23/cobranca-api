// Package encargos é o único lugar que decide quanto uma parcela vale num dia.
// Página do link, conferência do pagamento e telas pedem o valor aqui.
//
// Cada cobrança guarda a Regra da época em que foi criada, então mudar a
// Vigente afeta só as vendas novas.
package encargos

import "time"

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

// ValorDoDia devolve o valor a cobrar na data `dia` (America/Sao_Paulo).
//
// Sem vencimento, ou até o próprio dia do vencimento, é o valor nominal. Os
// encargos de atraso entram na Fase 6; até lá nenhuma parcela tem vencimento.
func ValorDoDia(p Parcela, r Regra, dia time.Time) int64 {
	return p.ValorCentavos
}
