// Package evento contém o modelo, as validações e a persistência dos eventos.
package evento

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // garante o fuso mesmo em imagens sem zoneinfo

	"github.com/guilo23/cobranca-api/internal/dinheiro"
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
	ID                 int64
	Nome               string
	Descricao          string
	Data               *time.Time
	Local              string
	PrecoCentavos      *int64
	Capacidade         *int
	LimitePorComprador *int
	VendasInicio       *time.Time
	VendasFim          *time.Time
	PlanilhaID         string
	Status             Status
}

// Formulario são os textos digitados na tela.
type Formulario struct {
	Nome, Descricao, Data, Local, Preco, Capacidade string
	LimitePorComprador, VendasInicio, VendasFim     string
	Planilha                                        string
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

	if texto := strings.TrimSpace(f.Preco); texto != "" {
		c, err := dinheiro.Interpretar(texto)
		switch {
		case err != nil:
			erros.adicionar("preco", "Use o formato 1.234,56.")
		case c <= 0:
			erros.adicionar("preco", "O preço precisa ser maior que zero.")
		default:
			e.PrecoCentavos = &c
		}
	}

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
	e.Capacidade = inteiro("capacidade", f.Capacidade)
	e.LimitePorComprador = inteiro("limite_por_comprador", f.LimitePorComprador)

	if texto := strings.TrimSpace(f.Planilha); texto != "" {
		id, ok := idDaPlanilha(texto)
		if !ok {
			erros.adicionar("planilha", "Informe o link ou o ID de uma planilha do Google Sheets.")
		}
		e.PlanilhaID = id
	}

	if e.Capacidade != nil && e.LimitePorComprador != nil && *e.LimitePorComprador > *e.Capacidade {
		erros.adicionar("limite_por_comprador", "O limite não pode passar da capacidade.")
	}
	if e.VendasInicio != nil && e.VendasFim != nil && !e.VendasInicio.Before(*e.VendasFim) {
		erros.adicionar("vendas_fim", "O fim das vendas precisa ser depois do início.")
	}
	if e.Data != nil && e.VendasFim != nil && e.VendasFim.After(*e.Data) {
		erros.adicionar("vendas_fim", "As vendas precisam terminar até a data do evento.")
	}
	return e, erros
}

var formatoID = regexp.MustCompile(`^[A-Za-z0-9_-]{20,}$`)

func idDaPlanilha(s string) (string, bool) {
	if formatoID.MatchString(s) {
		return s, true
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host != "docs.google.com" {
		return "", false
	}
	_, resto, achou := strings.Cut(u.Path, "/spreadsheets/d/")
	id, _, _ := strings.Cut(resto, "/")
	if !achou || !formatoID.MatchString(id) {
		return "", false
	}
	return id, true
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
	exigir(e.PrecoCentavos == nil, "preco")
	exigir(e.Capacidade == nil, "capacidade")
	exigir(e.LimitePorComprador == nil, "limite_por_comprador")
	exigir(e.VendasInicio == nil, "vendas_inicio")
	exigir(e.VendasFim == nil, "vendas_fim")
	exigir(e.PlanilhaID == "", "planilha")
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
		Nome: e.Nome, Descricao: e.Descricao, Local: e.Local, Planilha: e.PlanilhaID,
		Data: data(e.Data), VendasInicio: data(e.VendasInicio), VendasFim: data(e.VendasFim),
		Capacidade: inteiro(e.Capacidade), LimitePorComprador: inteiro(e.LimitePorComprador),
	}
	if e.PrecoCentavos != nil {
		f.Preco = dinheiro.Texto(*e.PrecoCentavos)
	}
	return f
}
