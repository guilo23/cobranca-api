package web

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/guilo23/cobranca-api/internal/dinheiro"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/visao"
)

// diasPadrao é o período do gráfico de recebido por dia quando nada é escolhido.
const diasPadrao = 30

// periodo é o filtro e o resultado do gráfico de recebido por dia.
type periodo struct {
	Acao    string    // página do filtro
	De, Ate time.Time // datas civis, meia-noite UTC
	Aviso   string
	Dias    []visao.Dia
	Total   int64
	Recebeu int // dias com valor
}

// lerPeriodo lê de e ate da URL. Sem datas, ou com uma data que não dá para
// ler, são os últimos 30 dias até hoje; datas invertidas são trocadas; e o
// período é limitado a visao.MaxDiasRecebido dias.
func lerPeriodo(r *http.Request, agora time.Time) periodo {
	l := agora.In(evento.Fuso)
	hoje := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
	p := periodo{De: hoje.AddDate(0, 0, -(diasPadrao - 1)), Ate: hoje}
	de, ate := r.URL.Query().Get("de"), r.URL.Query().Get("ate")
	if de == "" && ate == "" {
		return p
	}
	d, err1 := time.Parse(time.DateOnly, de)
	a, err2 := time.Parse(time.DateOnly, ate)
	if err1 != nil || err2 != nil {
		p.Aviso = "Não deu para ler uma das datas. Mostrando os últimos " + strconv.Itoa(diasPadrao) + " dias."
		return p
	}
	if d.After(a) {
		d, a = a, d
	}
	if dias := int(a.Sub(d).Hours()/24) + 1; dias > visao.MaxDiasRecebido {
		d = a.AddDate(0, 0, -(visao.MaxDiasRecebido - 1))
		p.Aviso = "O período foi limitado a " + strconv.Itoa(visao.MaxDiasRecebido) + " dias, terminando na data final escolhida."
	}
	p.De, p.Ate = d, a
	return p
}

// carregar busca o recebido de cada dia do período; eventoID zero soma todos.
func (p *periodo) carregar(ctx context.Context, v *visao.Servico, eventoID int64) error {
	dias, err := v.RecebidoPorDia(ctx, eventoID, p.De, p.Ate)
	if err != nil {
		return err
	}
	p.Dias = dias
	for _, d := range dias {
		p.Total += d.RecebidoCentavos
		if d.RecebidoCentavos != 0 {
			p.Recebeu++
		}
	}
	return nil
}

func (p periodo) grafico() grafico {
	g := grafico{Tipo: "dias", Titulo: "Recebido por dia, de " + dia(p.De) + " a " + dia(p.Ate), Dinheiro: true,
		Series: []serie{{Nome: "Recebido", Cor: "f-pago"}}}
	for _, d := range p.Dias {
		g.Rotulos = append(g.Rotulos, d.Data.Format("02/01"))
		g.Series[0].Valores = append(g.Series[0].Valores, d.RecebidoCentavos)
	}
	return g
}

func reaisDoDia(d visao.Dia) string { return dinheiro.Reais(d.RecebidoCentavos) }
