// Package evento contém o modelo, as validações e a persistência dos eventos.
package evento

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // garante o fuso mesmo em imagens sem zoneinfo

	"github.com/guilo23/cobranca-api/internal/dinheiro"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// Fuso é o fuso de todas as datas do sistema.
var Fuso = func() *time.Location {
	l, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		panic(err)
	}
	return l
}()

// FormatoCampo é o formato do <input type="datetime-local">.
const FormatoCampo = "2006-01-02T15:04"

type Status string

const (
	Rascunho  Status = "rascunho"
	Publicado Status = "publicado"
)

// Evento é o evento salvo. Ponteiros nulos são campos ainda não preenchidos.
type Evento struct {
	ID        int64
	Nome      string
	Descricao string
	Data      *time.Time
	Local     string
	// Pacote (ADR 0012): preço fixo com o ingresso do comprador e os brindes.
	PrecoPacoteCentavos *int64
	IngressosNoPacote   *int
	PrecoExtraCentavos  *int64
	Capacidade          *int
	// Limite de ingressos extras por CPF no evento; o pacote não conta.
	LimitePorComprador *int
	VendasInicio       *time.Time
	VendasFim          *time.Time
	Status             Status
	// Liberação do limite de extras (ADR 0018): depois dela, o limite acima não
	// vale mais. Programada, é em LiberarExtrasDias antes do evento.
	ExtrasLiberadosEm *time.Time
	LiberarExtrasDias *int
}

// horaDaLiberacao é a hora do dia em que a liberação programada acontece.
const horaDaLiberacao = 9

// HoraDaLiberacao é quando os extras são liberados, `dias` antes do evento.
func HoraDaLiberacao(data time.Time, dias int) time.Time {
	a, m, d := data.In(Fuso).Date()
	return time.Date(a, m, d-dias, horaDaLiberacao, 0, 0, 0, Fuso)
}

// LiberacaoProgramada é quando a liberação programada acontece; nil se não há.
func (e Evento) LiberacaoProgramada() *time.Time {
	if e.LiberarExtrasDias == nil || e.Data == nil {
		return nil
	}
	t := HoraDaLiberacao(*e.Data, *e.LiberarExtrasDias)
	return &t
}

// Formulario são os textos digitados na tela.
type Formulario struct {
	Nome, Descricao, Data, Local               string
	PrecoPacote, IngressosNoPacote, PrecoExtra string
	Capacidade, LimitePorComprador             string
	VendasInicio, VendasFim                    string
}

// Erros associa o nome do campo à mensagem. Implementa error.
type Erros map[string]string

func (e Erros) Error() string { return "dados do evento inválidos" }

func (e Erros) adicionar(campo, msg string) {
	if _, ja := e[campo]; !ja {
		e[campo] = msg
	}
}

// Interpretar converte e valida o formulário. Campos vazios são aceitos aqui
// (exceto o nome); a exigência de preenchimento está em Pendencias.
func Interpretar(f Formulario) (Evento, Erros) {
	erros := Erros{}
	e := Evento{
		Nome:      strings.TrimSpace(f.Nome),
		Descricao: strings.TrimSpace(f.Descricao),
		Local:     strings.TrimSpace(f.Local),
		Status:    Rascunho,
	}
	if e.Nome == "" {
		erros.adicionar("nome", "Informe o nome.")
	}

	data := func(campo, texto string) *time.Time {
		if texto = strings.TrimSpace(texto); texto == "" {
			return nil
		}
		t, err := time.ParseInLocation(FormatoCampo, texto, Fuso)
		if err != nil || t.Year() < 2000 || t.Year() > 9999 {
			erros.adicionar(campo, "Data e hora inválidas.")
			return nil
		}
		return &t
	}
	e.Data = data("data", f.Data)
	e.VendasInicio = data("vendas_inicio", f.VendasInicio)
	e.VendasFim = data("vendas_fim", f.VendasFim)

	preco := func(campo, texto string) *int64 {
		if texto = strings.TrimSpace(texto); texto == "" {
			return nil
		}
		c, err := dinheiro.Interpretar(texto)
		switch {
		case err != nil:
			erros.adicionar(campo, "Use o formato 1.234,56.")
		case c <= 0:
			erros.adicionar(campo, "O preço precisa ser maior que zero.")
		default:
			return &c
		}
		return nil
	}
	e.PrecoPacoteCentavos = preco("preco_pacote", f.PrecoPacote)
	e.PrecoExtraCentavos = preco("preco_extra", f.PrecoExtra)

	inteiro := func(campo, texto string) *int {
		if texto = strings.TrimSpace(texto); texto == "" {
			return nil
		}
		n, err := strconv.ParseInt(texto, 10, 32)
		if err != nil || n < 1 {
			erros.adicionar(campo, "Informe um número inteiro a partir de 1.")
			return nil
		}
		v := int(n)
		return &v
	}
	e.IngressosNoPacote = inteiro("ingressos_no_pacote", f.IngressosNoPacote)
	e.Capacidade = inteiro("capacidade", f.Capacidade)
	e.LimitePorComprador = inteiro("limite_por_comprador", f.LimitePorComprador)

	if e.Capacidade != nil && e.IngressosNoPacote != nil {
		livres := *e.Capacidade - *e.IngressosNoPacote
		switch {
		case livres < 1:
			erros.adicionar("capacidade", "A capacidade precisa ser maior que os ingressos do pacote.")
		case e.LimitePorComprador != nil && *e.LimitePorComprador > livres:
			erros.adicionar("limite_por_comprador", fmt.Sprintf(
				"O limite de extras não pode passar da capacidade menos os ingressos do pacote (%d).", livres))
		}
	}
	if e.VendasInicio != nil && e.VendasFim != nil && !e.VendasInicio.Before(*e.VendasFim) {
		erros.adicionar("vendas_fim", "O fim das vendas precisa ser depois do início.")
	}
	if e.Data != nil && e.VendasFim != nil && e.VendasFim.After(*e.Data) {
		erros.adicionar("vendas_fim", "As vendas precisam terminar até a data do evento.")
	}
	return e, erros
}

// Pendencias lista o que falta para o evento poder estar publicado.
func (e Evento) Pendencias() Erros {
	erros := Erros{}
	exigir := func(falta bool, campo string) {
		if falta {
			erros.adicionar(campo, "Obrigatório para publicar.")
		}
	}
	exigir(e.Nome == "", "nome")
	exigir(e.Data == nil, "data")
	exigir(e.Local == "", "local")
	exigir(e.PrecoPacoteCentavos == nil, "preco_pacote")
	exigir(e.IngressosNoPacote == nil, "ingressos_no_pacote")
	exigir(e.PrecoExtraCentavos == nil, "preco_extra")
	exigir(e.Capacidade == nil, "capacidade")
	exigir(e.LimitePorComprador == nil, "limite_por_comprador")
	exigir(e.VendasInicio == nil, "vendas_inicio")
	exigir(e.VendasFim == nil, "vendas_fim")
	return erros
}

const msgDataPassada = "Não é possível publicar um evento com data no passado."

// ParaFormulario preenche a tela de edição.
func (e Evento) ParaFormulario() Formulario {
	data := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.In(Fuso).Format(FormatoCampo)
	}
	inteiro := func(n *int) string {
		if n == nil {
			return ""
		}
		return strconv.Itoa(*n)
	}
	f := Formulario{
		Nome: e.Nome, Descricao: e.Descricao, Local: e.Local,
		Data: data(e.Data), VendasInicio: data(e.VendasInicio), VendasFim: data(e.VendasFim),
		Capacidade: inteiro(e.Capacidade), LimitePorComprador: inteiro(e.LimitePorComprador),
		IngressosNoPacote: inteiro(e.IngressosNoPacote),
	}
	if e.PrecoPacoteCentavos != nil {
		f.PrecoPacote = dinheiro.Texto(*e.PrecoPacoteCentavos)
	}
	if e.PrecoExtraCentavos != nil {
		f.PrecoExtra = dinheiro.Texto(*e.PrecoExtraCentavos)
	}
	return f
}

// Precos são os preços do pacote e do extra, para copiar na venda. Só para
// evento publicado (completo).
func (e Evento) Precos() venda.Precos {
	return venda.Precos{Pacote: *e.PrecoPacoteCentavos, IngressosNoPacote: *e.IngressosNoPacote,
		Extra: *e.PrecoExtraCentavos}
}
