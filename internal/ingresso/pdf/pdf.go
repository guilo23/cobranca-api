// Package pdf monta o PDF de um ingresso com os dados do momento: evento,
// titular, CPF mascarado e o QR, que leva só o token.
package pdf

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/jackc/pgx/v5"
	"rsc.io/qr"

	"github.com/guilo23/cobranca-api/internal/cpf"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// ErrInvalido: o ingresso não existe ou foi invalidado.
var ErrInvalido = errors.New("ingresso inexistente ou invalidado")

// Dados é o que o PDF mostra. O CPF completo não aparece nele.
type Dados struct {
	Evento       string
	Data         time.Time
	Local        string
	Titular, CPF string
	Token        string
}

// Quando é a data do evento para o texto.
func (d Dados) Quando() string { return d.Data.In(evento.Fuso).Format("02/01/2006 às 15:04") }

// Ler busca os dados atuais de um ingresso ainda válido.
func Ler(ctx context.Context, q venda.Consulta, ingressoID int64) (Dados, error) {
	var d Dados
	var data *time.Time
	err := q.QueryRow(ctx, `SELECT e.nome, e.data, e.local, t.nome, t.cpf, i.token
		FROM ingressos i JOIN titulares t ON t.id = i.titular_id
		JOIN vendas v ON v.id = i.venda_id JOIN eventos e ON e.id = v.evento_id
		WHERE i.id = $1 AND i.invalidado_em IS NULL`, ingressoID).Scan(
		&d.Evento, &data, &d.Local, &d.Titular, &d.CPF, &d.Token)
	if errors.Is(err, pgx.ErrNoRows) {
		return Dados{}, ErrInvalido
	}
	if err != nil {
		return Dados{}, err
	}
	// Um evento em rascunho pode ficar incompleto mesmo com vendas.
	if data == nil || d.Local == "" {
		return Dados{}, errors.New("o evento está sem data ou local")
	}
	d.Data = *data
	return d, nil
}

const (
	largura, margem = 148.0, 14.0 // A5 em pé, em mm
	ladoDoQR        = 72.0
)

// Montar desenha o PDF, de uma página.
func Montar(d Dados) ([]byte, error) {
	code, err := qr.Encode(d.Token, qr.M)
	if err != nil {
		return nil, fmt.Errorf("QR do ingresso: %w", err)
	}
	p := fpdf.New("P", "mm", "A5", "")
	// As fontes padrão do PDF usam cp1252, que cobre o português.
	txt := p.UnicodeTranslatorFromDescriptor("")
	p.SetTitle("Ingresso - "+d.Evento, true)
	p.SetMargins(margem, margem, margem)
	p.SetAutoPageBreak(false, 0)
	p.AddPage()
	util := largura - 2*margem

	// bloco escreve um texto centralizado em até maxLinhas, reduzindo a letra
	// e, em último caso, cortando com reticências.
	bloco := func(s, estilo string, tamanho, minimo float64, maxLinhas int) {
		s = txt(strings.Join(strings.Fields(s), " "))
		var linhas [][]byte
		for ; ; tamanho-- {
			p.SetFont("Helvetica", estilo, tamanho)
			if linhas = p.SplitLines([]byte(s), util); len(linhas) <= maxLinhas || tamanho <= minimo {
				break
			}
		}
		if len(linhas) > maxLinhas {
			linhas = linhas[:maxLinhas]
			ultima := linhas[maxLinhas-1]
			linhas[maxLinhas-1] = append(ultima[:max(len(ultima)-3, 0):max(len(ultima)-3, 0)], "..."...)
		}
		for _, l := range linhas {
			p.CellFormat(util, tamanho*0.45, string(l), "", 1, "C", false, 0, "")
		}
	}

	p.SetTextColor(10, 95, 224)
	bloco("INGRESSO", "B", 11, 11, 1)
	p.Ln(2)
	p.SetTextColor(26, 26, 26)
	bloco(d.Evento, "B", 20, 12, 3)
	p.Ln(2)
	bloco(d.Quando(), "", 12, 12, 1)
	bloco(d.Local, "", 12, 9, 2)

	p.RegisterImageOptionsReader("qr", fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(code.PNG()))
	p.ImageOptions("qr", (largura-ladoDoQR)/2, p.GetY()+4, ladoDoQR, ladoDoQR, true, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
	p.Ln(4)

	bloco(d.Titular, "B", 15, 10, 2)
	bloco("CPF "+cpf.Mascarar(d.CPF), "", 12, 12, 1)
	p.Ln(4)
	p.SetTextColor(85, 85, 85)
	bloco("Apresente este QR na entrada. Vale uma única entrada: não compartilhe.", "", 9, 8, 2)

	var b bytes.Buffer
	if err := p.Output(&b); err != nil {
		return nil, fmt.Errorf("montar o PDF: %w", err)
	}
	return b.Bytes(), nil
}
