package pdf

import (
	"bytes"
	"fmt"
	"strconv"
	"time"

	"github.com/go-pdf/fpdf"

	"github.com/guilo23/cobranca-api/internal/evento"
)

// Lista é a lista impressa da portaria, para o caso de faltar internet.
type Lista struct {
	Evento, Local string
	Data          *time.Time
	GeradaEm      time.Time
	Linhas        []LinhaDaLista
}

// LinhaDaLista é um titular. Obs diz o que conferir antes de deixar entrar.
type LinhaDaLista struct{ Nome, CPF, Obs string }

// MontarLista desenha a lista em A4, com um quadrado para marcar cada entrada.
func MontarLista(l Lista) ([]byte, error) {
	const margem, alturaLinha = 12.0, 7.0
	larguras := []float64{8, 98, 36, 44} // quadrado, nome, CPF, observação
	p := fpdf.New("P", "mm", "A4", "")
	txt := p.UnicodeTranslatorFromDescriptor("")
	p.SetTitle("Lista da portaria - "+l.Evento, true)
	p.SetMargins(margem, margem, margem)
	p.SetAutoPageBreak(true, 16)
	p.AliasNbPages("")

	// cortar reduz o texto até caber na largura.
	cortar := func(s string, largura float64) string {
		s = txt(s)
		if p.GetStringWidth(s) <= largura-2 {
			return s
		}
		for len(s) > 0 && p.GetStringWidth(s+"...") > largura-2 {
			s = s[:len(s)-1]
		}
		return s + "..."
	}
	p.SetHeaderFunc(func() {
		p.SetFont("Helvetica", "B", 13)
		p.CellFormat(0, 7, cortar("Lista da portaria: "+l.Evento, 186), "", 1, "L", false, 0, "")
		p.SetFont("Helvetica", "", 9)
		quando := "sem data"
		if l.Data != nil {
			quando = l.Data.In(evento.Fuso).Format("02/01/2006 às 15:04")
		}
		p.CellFormat(0, 5, cortar(quando+" · "+l.Local, 186), "", 1, "L", false, 0, "")
		p.CellFormat(0, 5, txt(fmt.Sprintf("%d ingressos. Gerada em %s: pagamentos e entradas depois disso não aparecem aqui.",
			len(l.Linhas), l.GeradaEm.In(evento.Fuso).Format("02/01/2006 às 15:04"))), "", 1, "L", false, 0, "")
		p.Ln(2)
		p.SetFont("Helvetica", "B", 9)
		for i, t := range []string{"", "Titular", "CPF", "Observação"} {
			p.CellFormat(larguras[i], alturaLinha, txt(t), "B", 0, "L", false, 0, "")
		}
		p.Ln(alturaLinha)
		p.SetFont("Helvetica", "", 10)
	})
	p.SetFooterFunc(func() {
		p.SetY(-12)
		p.SetFont("Helvetica", "", 8)
		p.CellFormat(0, 5, txt("Página "+strconv.Itoa(p.PageNo())+" de {nb}"), "", 0, "R", false, 0, "")
	})
	p.AddPage()
	for _, li := range l.Linhas {
		p.CellFormat(larguras[0], alturaLinha, "", "B", 0, "L", false, 0, "")
		p.CellFormat(larguras[1], alturaLinha, cortar(li.Nome, larguras[1]), "B", 0, "L", false, 0, "")
		p.CellFormat(larguras[2], alturaLinha, li.CPF, "B", 0, "L", false, 0, "")
		p.CellFormat(larguras[3], alturaLinha, cortar(li.Obs, larguras[3]), "B", 0, "L", false, 0, "")
		p.Rect(margem+1.5, p.GetY()+1.5, 4, 4, "D") // depois das células: na página certa
		p.Ln(alturaLinha)
	}
	var b bytes.Buffer
	if err := p.Output(&b); err != nil {
		return nil, fmt.Errorf("montar a lista: %w", err)
	}
	return b.Bytes(), nil
}
