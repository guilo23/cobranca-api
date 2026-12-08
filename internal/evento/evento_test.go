package evento

import (
	"maps"
	"slices"
	"testing"
	"time"
)

func valido() Formulario {
	return Formulario{
		Nome: "Festa", Descricao: "d", Data: "2030-06-10T20:00", Local: "Salão",
		PrecoPacote: "500,00", IngressosNoPacote: "3", PrecoExtra: "50,00",
		Capacidade: "200", LimitePorComprador: "4",
		VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-10T18:00",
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
		{"preço do pacote zero", func(f *Formulario) { f.PrecoPacote = "0" }, "preco_pacote"},
		{"preço do pacote um centavo", func(f *Formulario) { f.PrecoPacote = "0,01" }, ""},
		{"preço do pacote mal formatado", func(f *Formulario) { f.PrecoPacote = "10.50" }, "preco_pacote"},
		{"preço do extra zero", func(f *Formulario) { f.PrecoExtra = "0" }, "preco_extra"},
		{"preço do extra mal formatado", func(f *Formulario) { f.PrecoExtra = "abc" }, "preco_extra"},
		{"pacote sem ingressos", func(f *Formulario) { f.IngressosNoPacote = "0" }, "ingressos_no_pacote"},
		{"pacote só com o do comprador", func(f *Formulario) { f.IngressosNoPacote = "1" }, ""},
		{"capacidade zero", func(f *Formulario) { f.Capacidade = "0" }, "capacidade"},
		{"capacidade igual ao pacote", func(f *Formulario) { f.Capacidade, f.LimitePorComprador = "3", "1" }, "capacidade"},
		{"capacidade um extra além do pacote", func(f *Formulario) { f.Capacidade, f.LimitePorComprador = "4", "1" }, ""},
		{"capacidade não numérica", func(f *Formulario) { f.Capacidade = "muitos" }, "capacidade"},
		{"capacidade estoura int32", func(f *Formulario) { f.Capacidade = "2147483648" }, "capacidade"},
		{"limite zero", func(f *Formulario) { f.LimitePorComprador = "0" }, "limite_por_comprador"},
		{"limite igual às vagas além do pacote", func(f *Formulario) { f.LimitePorComprador = "197" }, ""},
		{"limite acima das vagas além do pacote", func(f *Formulario) { f.LimitePorComprador = "198" }, "limite_por_comprador"},
		{"vendas invertidas", func(f *Formulario) { f.VendasInicio = "2030-06-10T19:00" }, "vendas_fim"},
		{"vendas início igual fim", func(f *Formulario) { f.VendasInicio = f.VendasFim }, "vendas_fim"},
		{"vendas até o evento", func(f *Formulario) { f.VendasFim = f.Data }, ""},
		{"vendas depois do evento", func(f *Formulario) { f.VendasFim = "2030-06-10T20:01" }, "vendas_fim"},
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

func TestPrecosEParaFormulario(t *testing.T) {
	e, erros := Interpretar(valido())
	if len(erros) > 0 {
		t.Fatal(erros)
	}
	if p := e.Precos(); p.Pacote != 50000 || p.IngressosNoPacote != 3 || p.Extra != 5000 {
		t.Fatalf("preços = %+v", p)
	}
	f := e.ParaFormulario()
	if f.PrecoPacote != "500,00" || f.IngressosNoPacote != "3" || f.PrecoExtra != "50,00" {
		t.Fatalf("formulário = %+v", f)
	}
}

func TestPendencias(t *testing.T) {
	completo, _ := Interpretar(valido())
	completo.Descricao = ""
	if p := completo.Pendencias(); len(p) > 0 {
		t.Fatalf("descrição não é obrigatória: %v", p)
	}
	vazio, _ := Interpretar(Formulario{Nome: "x"})
	quer := []string{"capacidade", "data", "ingressos_no_pacote", "limite_por_comprador", "local",
		"preco_extra", "preco_pacote", "vendas_fim", "vendas_inicio"}
	if got := slices.Sorted(maps.Keys(vazio.Pendencias())); !slices.Equal(got, quer) {
		t.Fatalf("pendências = %v", got)
	}
}
