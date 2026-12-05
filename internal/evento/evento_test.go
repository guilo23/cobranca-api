package evento

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

const idPlanilha = "1AbCdEfGhIjKlMnOpQrStUvWxYz_0123456789-abc"

func valido() Formulario {
	return Formulario{
		Nome: "Festa", Descricao: "d", Data: "2030-06-10T20:00", Local: "Salão",
		Preco: "100,00", Capacidade: "200", LimitePorComprador: "4",
		VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-10T18:00", Planilha: idPlanilha,
	}
}

func TestInterpretar(t *testing.T) {
	casos := []struct {
		nome  string
		mudar func(*Formulario)
		campo string // vazio: sem erro
	}{
		{"completo", func(f *Formulario) {}, ""},
		{"só o nome", func(f *Formulario) { *f = Formulario{Nome: "x"} }, ""},
		{"sem nome", func(f *Formulario) { f.Nome = "  " }, "nome"},
		{"data inválida", func(f *Formulario) { f.Data = "2030-02-30T10:00" }, "data"},
		{"ano absurdo", func(f *Formulario) { f.VendasInicio = "0001-01-01T00:00" }, "vendas_inicio"},
		{"preço zero", func(f *Formulario) { f.Preco = "0" }, "preco"},
		{"preço um centavo", func(f *Formulario) { f.Preco = "0,01" }, ""},
		{"preço mal formatado", func(f *Formulario) { f.Preco = "10.50" }, "preco"},
		{"capacidade zero", func(f *Formulario) { f.Capacidade = "0" }, "capacidade"},
		{"capacidade um", func(f *Formulario) { f.Capacidade, f.LimitePorComprador = "1", "1" }, ""},
		{"capacidade não numérica", func(f *Formulario) { f.Capacidade = "muitos" }, "capacidade"},
		{"capacidade estoura int32", func(f *Formulario) { f.Capacidade = "2147483648" }, "capacidade"},
		{"limite zero", func(f *Formulario) { f.LimitePorComprador = "0" }, "limite_por_comprador"},
		{"limite igual à capacidade", func(f *Formulario) { f.LimitePorComprador = "200" }, ""},
		{"limite acima da capacidade", func(f *Formulario) { f.LimitePorComprador = "201" }, "limite_por_comprador"},
		{"vendas invertidas", func(f *Formulario) { f.VendasInicio = "2030-06-10T19:00" }, "vendas_fim"},
		{"vendas início igual fim", func(f *Formulario) { f.VendasInicio = f.VendasFim }, "vendas_fim"},
		{"vendas até o evento", func(f *Formulario) { f.VendasFim = f.Data }, ""},
		{"vendas depois do evento", func(f *Formulario) { f.VendasFim = "2030-06-10T20:01" }, "vendas_fim"},
		{"planilha curta", func(f *Formulario) { f.Planilha = "abc" }, "planilha"},
		{"planilha de outro site", func(f *Formulario) { f.Planilha = "https://exemplo.com/spreadsheets/d/" + idPlanilha }, "planilha"},
		{"link que não é planilha", func(f *Formulario) { f.Planilha = "https://docs.google.com/document/d/" + idPlanilha }, "planilha"},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			f := valido()
			c.mudar(&f)
			_, erros := Interpretar(f)
			quer := []string{}
			if c.campo != "" {
				quer = []string{c.campo}
			}
			if got := slices.Collect(maps.Keys(erros)); !slices.Equal(got, quer) && len(got)+len(quer) > 0 {
				t.Fatalf("erros = %v; quer %v", erros, quer)
			}
		})
	}
}

func TestPlanilhaPorLinkGuardaOID(t *testing.T) {
	for _, entrada := range []string{
		idPlanilha,
		"https://docs.google.com/spreadsheets/d/" + idPlanilha,
		" https://docs.google.com/spreadsheets/d/" + idPlanilha + "/edit?gid=0#gid=0 ",
	} {
		f := valido()
		f.Planilha = entrada
		e, erros := Interpretar(f)
		if len(erros) > 0 || e.PlanilhaID != idPlanilha {
			t.Errorf("%q -> %q, %v", strings.TrimSpace(entrada), e.PlanilhaID, erros)
		}
	}
}

func TestDatasEmSaoPaulo(t *testing.T) {
	e, _ := Interpretar(valido())
	if quer := time.Date(2030, 6, 10, 23, 0, 0, 0, time.UTC); !e.Data.Equal(quer) {
		t.Fatalf("data = %v; quer %v", e.Data.UTC(), quer)
	}
	utc := e.Data.UTC()
	e.Data = &utc
	if got := e.ParaFormulario().Data; got != "2030-06-10T20:00" {
		t.Fatalf("formulário = %q", got)
	}
}

func TestPendencias(t *testing.T) {
	completo, _ := Interpretar(valido())
	completo.Descricao = ""
	if p := completo.Pendencias(); len(p) > 0 {
		t.Fatalf("descrição não é obrigatória: %v", p)
	}
	vazio, _ := Interpretar(Formulario{Nome: "x"})
	quer := []string{"capacidade", "data", "limite_por_comprador", "local", "planilha", "preco", "vendas_fim", "vendas_inicio"}
	if got := slices.Sorted(maps.Keys(vazio.Pendencias())); !slices.Equal(got, quer) {
		t.Fatalf("pendências = %v", got)
	}
}
