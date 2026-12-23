package email

import (
	"bytes"
	htmltemplate "html/template"
	"strconv"
	"strings"
	texttemplate "text/template"
	"time"

	"github.com/guilo23/cobranca-api/internal/dinheiro"
)

// dados preenchem os textos. Vêm do banco na hora do envio; o link, do token
// guardado no e-mail.
type dados struct {
	Comprador, Evento string
	Quantidade        int
	Link              string
	// Só no pagamento.
	Metodo           string // pix ou cartao
	Parcela, DeTotal int    // parcela N de M (M = 1 no cartão e no Pix à vista)
	ValorCentavos    int64
	Vencimento       *time.Time // a partir da 2ª parcela (data civil)
	Vencida          bool       // o vencimento já passou quando o e-mail saiu
	// Só no ingresso.
	Titular, Quando, Local string
	// Só na liberação dos extras.
	FimDasVendas string
}

// VenceEm é o vencimento como dd/mm/aaaa; vazio sem vencimento.
func (d dados) VenceEm() string {
	if d.Vencimento == nil {
		return ""
	}
	return d.Vencimento.Format("02/01/2006")
}

func (d dados) Ingressos() string {
	if d.Quantidade == 1 {
		return "1 ingresso"
	}
	return strconv.Itoa(d.Quantidade) + " ingressos"
}

// Parcelado diz se há parcelas com vencimento (Pix parcelado).
func (d dados) Parcelado() bool { return d.Metodo == "pix" && d.DeTotal > 1 }

func (d dados) Valor() string { return dinheiro.Reais(d.ValorCentavos) }

// Instrucao diz o que pagar, sem o link.
func (d dados) Instrucao() string {
	switch {
	case d.Metodo == "cartao":
		return "pague " + d.Valor() + " com cartão de crédito"
	case d.DeTotal <= 1:
		return "pague " + d.Valor() + " por Pix"
	}
	return "pague a " + strconv.Itoa(d.Parcela) + "ª parcela (de " + strconv.Itoa(d.DeTotal) + "), de " +
		d.Valor() + ", por Pix"
}

// Os textos são rascunhos para o negócio ajustar.
var textos = map[Tipo]struct{ assunto, texto, html string }{
	Formulario: {
		assunto: `Informe os titulares dos ingressos: {{.Evento}}`,
		texto: `Olá, {{.Comprador}}!

Sua compra de {{.Ingressos}} para {{.Evento}} foi aprovada.

Para continuar, informe o nome e o CPF de quem vai usar cada ingresso:
{{.Link}}

O link vale por 24 horas e só pode ser usado uma vez.
Se você não reconhece esta compra, ignore este e-mail.
`,
		html: `<p>Olá, {{.Comprador}}!</p>
<p>Sua compra de {{.Ingressos}} para <strong>{{.Evento}}</strong> foi aprovada.</p>
<p>Para continuar, informe o nome e o CPF de quem vai usar cada ingresso:</p>
{{template "botao" .}}
<p>O link vale por 24 horas e só pode ser usado uma vez.<br>
Se você não reconhece esta compra, ignore este e-mail.</p>`,
	},
	Pagamento: {
		assunto: `{{if gt .DeTotal 1}}Parcela {{.Parcela}} de {{.DeTotal}}{{else}}Pagamento dos ingressos{{end}}: {{.Evento}}`,
		texto: `Olá, {{.Comprador}}!

{{if eq .Parcela 1}}Recebemos os titulares dos seus ingressos para {{.Evento}}. {{end}}{{if .Vencida}}A {{.Parcela}}ª parcela (de {{.DeTotal}}) dos seus ingressos para {{.Evento}}, de {{.Valor}}, venceu em {{.VenceEm}}. O valor com multa e juros aparece na página do link. Pague por Pix pelo link:{{else if .VenceEm}}A {{.Parcela}}ª parcela (de {{.DeTotal}}) dos seus ingressos para {{.Evento}}, de {{.Valor}}, vence em {{.VenceEm}}. Pague por Pix pelo link:{{else}}Para garantir os ingressos, {{.Instrucao}} pelo link:{{end}}
{{.Link}}

O link é o mesmo até o pagamento: guarde este e-mail.{{if and .VenceEm (not .Vencida)}}
Depois do vencimento, entram multa e juros; a página do link mostra sempre o valor do dia.{{end}}
`,
		html: `<p>Olá, {{.Comprador}}!</p>
<p>{{if eq .Parcela 1}}Recebemos os titulares dos seus ingressos para <strong>{{.Evento}}</strong>. {{end}}{{if .Vencida}}A {{.Parcela}}ª parcela (de {{.DeTotal}}) dos seus ingressos para <strong>{{.Evento}}</strong>, de {{.Valor}}, venceu em <strong>{{.VenceEm}}</strong>. O valor com multa e juros aparece na página do link. Pague por Pix pelo link:{{else if .VenceEm}}A {{.Parcela}}ª parcela (de {{.DeTotal}}) dos seus ingressos para <strong>{{.Evento}}</strong>, de {{.Valor}}, vence em <strong>{{.VenceEm}}</strong>. Pague por Pix pelo link:{{else}}Para garantir os ingressos, {{.Instrucao}} pelo link:{{end}}</p>
{{template "botao" .}}
<p>O link é o mesmo até o pagamento: guarde este e-mail.{{if and .VenceEm (not .Vencida)}}<br>
Depois do vencimento, entram multa e juros; a página do link mostra sempre o valor do dia.{{end}}</p>`,
	},
	Ingresso: {
		assunto: `Ingresso de {{.Titular}}: {{.Evento}}`,
		texto: `Olá, {{.Comprador}}!

O ingresso de {{.Titular}} para {{.Evento}} está em anexo, em PDF.

Data: {{.Quando}}
Local: {{.Local}}

Na entrada, apresente o QR do PDF, impresso ou no celular. Cada ingresso vale uma única entrada: entregue só ao titular.{{if .Parcelado}}
Com parcela em atraso, a entrada fica bloqueada até o pagamento.{{end}}
`,
		html: `<p>Olá, {{.Comprador}}!</p>
<p>O ingresso de <strong>{{.Titular}}</strong> para <strong>{{.Evento}}</strong> está em anexo, em PDF.</p>
<p>Data: {{.Quando}}<br>
Local: {{.Local}}</p>
<p>Na entrada, apresente o QR do PDF, impresso ou no celular. Cada ingresso vale uma única entrada: entregue só ao titular.{{if .Parcelado}}<br>
Com parcela em atraso, a entrada fica bloqueada até o pagamento.{{end}}</p>`,
	},
	Extras: {
		assunto: `Ingressos extras liberados: {{.Evento}}`,
		texto: `Olá, {{.Comprador}}!

Ainda há vagas para {{.Evento}}, e agora você pode comprar quantos ingressos extras quiser, enquanto houver vagas.

Escolha a quantidade e a forma de pagamento pelo link:
{{.Link}}

O link vale até {{.FimDasVendas}} e só pode ser usado uma vez. A compra passa por aprovação.
Se não quiser mais ingressos, ignore este e-mail: a sua compra não muda.
`,
		html: `<p>Olá, {{.Comprador}}!</p>
<p>Ainda há vagas para <strong>{{.Evento}}</strong>, e agora você pode comprar quantos ingressos extras quiser, enquanto houver vagas.</p>
<p>Escolha a quantidade e a forma de pagamento pelo link:</p>
{{template "botao" .}}
<p>O link vale até {{.FimDasVendas}} e só pode ser usado uma vez. A compra passa por aprovação.<br>
Se não quiser mais ingressos, ignore este e-mail: a sua compra não muda.</p>`,
	},
	Cancelamento: {
		assunto: `Compra cancelada: {{.Evento}}`,
		texto: `Olá, {{.Comprador}}!

Sua compra de {{.Ingressos}} para {{.Evento}} foi cancelada. Os ingressos e os links de pagamento enviados antes deixaram de valer.

Se tiver dúvidas, responda este e-mail.
`,
		html: `<p>Olá, {{.Comprador}}!</p>
<p>Sua compra de {{.Ingressos}} para <strong>{{.Evento}}</strong> foi cancelada. Os ingressos e os links de pagamento enviados antes deixaram de valer.</p>
<p>Se tiver dúvidas, responda este e-mail.</p>`,
	},
}

// moldura do HTML. Estilo inline: os leitores de e-mail ignoram <style>.
const moldura = `{{define "botao"}}<p style="margin:24px 0"><a href="{{.Link}}" style="background:#0a5fe0;color:#ffffff;padding:12px 20px;border-radius:6px;text-decoration:none;display:inline-block">Abrir o link</a></p>
<p style="font-size:13px;color:#555555">Se o botão não abrir, copie o endereço: {{.Link}}</p>{{end}}` +
	`{{define "pagina"}}<!DOCTYPE html><html lang="pt-BR"><body style="margin:0;padding:24px;background:#f4f6fa">` +
	`<div style="max-width:560px;margin:0 auto;background:#ffffff;padding:24px;border-radius:8px;font-family:Arial,Helvetica,sans-serif;font-size:15px;line-height:1.5;color:#1a1a1a">` +
	`{{template "corpo" .}}</div></body></html>{{end}}`

// escrever monta assunto, texto e HTML.
func escrever(t Tipo, d dados) (assunto, texto, html string, err error) {
	m, ok := textos[t]
	if !ok {
		return "", "", "", errDesconhecido(t)
	}
	if assunto, err = executarTexto(m.assunto, d); err != nil {
		return
	}
	assunto = strings.Join(strings.Fields(assunto), " ") // sem quebra de linha no cabeçalho
	if texto, err = executarTexto(m.texto, d); err != nil {
		return
	}
	tpl, err := htmltemplate.New("").Parse(moldura + `{{define "corpo"}}` + m.html + `{{end}}`)
	if err != nil {
		return
	}
	var b bytes.Buffer
	err = tpl.ExecuteTemplate(&b, "pagina", d)
	return assunto, texto, b.String(), err
}

func executarTexto(fonte string, d dados) (string, error) {
	tpl, err := texttemplate.New("").Parse(fonte)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	err = tpl.Execute(&b, d)
	return b.String(), err
}

type errDesconhecido Tipo

func (e errDesconhecido) Error() string { return "tipo de e-mail desconhecido: " + string(e) }
