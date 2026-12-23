package evento_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

var agora = time.Date(2030, 1, 15, 12, 0, 0, 0, evento.Fuso)

func formulario() evento.Formulario {
	return evento.Formulario{
		Nome: "Festa", Data: "2030-06-10T20:00", Local: "Salão", PrecoPacote: "1.234,56", IngressosNoPacote: "2", PrecoExtra: "50",
		Capacidade: "200", LimitePorComprador: "4", VendasInicio: "2030-01-01T00:00",
		VendasFim: "2030-06-10T18:00",
	}
}

func novoServico(t *testing.T) *evento.Servico {
	pool := testebanco.Migrado(t)
	return evento.Novo(pool, func() time.Time { return agora })
}

func campoComErro(t *testing.T, err error, campo string) {
	t.Helper()
	var erros evento.Erros
	if !errors.As(err, &erros) || erros[campo] == "" {
		t.Fatalf("queria erro em %q, veio %v %v", campo, err, erros)
	}
}

func TestCriarObterListarPublicar(t *testing.T) {
	ctx := context.Background()
	s := novoServico(t)

	id, err := s.Criar(ctx, formulario())
	if err != nil {
		t.Fatal(err)
	}
	e, err := s.Obter(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != evento.Rascunho || *e.PrecoPacoteCentavos != 123456 || *e.PrecoExtraCentavos != 5000 || e.ParaFormulario().Data != "2030-06-10T20:00" {
		t.Fatalf("evento salvo errado: %+v", e)
	}
	if err := s.Publicar(ctx, id); err != nil {
		t.Fatal(err)
	}
	lista, err := s.Listar(ctx)
	if err != nil || len(lista) != 1 || lista[0].Status != evento.Publicado {
		t.Fatalf("lista = %+v, %v", lista, err)
	}
	if err := s.VoltarParaRascunho(ctx, id); err != nil {
		t.Fatal(err)
	}
	if e, _ = s.Obter(ctx, id); e.Status != evento.Rascunho {
		t.Fatalf("status = %s", e.Status)
	}
}

func TestPublicarIncompletoOuNoPassado(t *testing.T) {
	ctx := context.Background()
	s := novoServico(t)

	id, err := s.Criar(ctx, evento.Formulario{Nome: "Só nome"})
	if err != nil {
		t.Fatal(err)
	}
	campoComErro(t, s.Publicar(ctx, id), "local")

	f := formulario()
	f.Data, f.VendasInicio, f.VendasFim = "2030-01-15T12:00", "2030-01-01T00:00", "2030-01-10T00:00"
	if err := s.Atualizar(ctx, id, f); err != nil {
		t.Fatalf("rascunho aceita data passada: %v", err)
	}
	campoComErro(t, s.Publicar(ctx, id), "data")
	if e, _ := s.Obter(ctx, id); e.Status != evento.Rascunho {
		t.Fatal("não deveria ter publicado")
	}
}

func TestEditarPublicado(t *testing.T) {
	ctx := context.Background()
	relogio := agora
	s := evento.Novo(testebanco.Migrado(t), func() time.Time { return relogio })
	id, err := s.Criar(ctx, formulario())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Publicar(ctx, id); err != nil {
		t.Fatal(err)
	}

	incompleto := formulario()
	incompleto.Local = ""
	campoComErro(t, s.Atualizar(ctx, id, incompleto), "local")

	passado := formulario()
	passado.Data, passado.VendasInicio, passado.VendasFim = "2030-01-02T00:00", "2029-12-01T00:00", "2030-01-01T00:00"
	campoComErro(t, s.Atualizar(ctx, id, passado), "data")

	// Depois que o evento acontece, ainda dá para corrigir o resto.
	relogio = time.Date(2031, 1, 1, 0, 0, 0, 0, evento.Fuso)
	corrigido := formulario()
	corrigido.Nome = "Festa corrigida"
	if err := s.Atualizar(ctx, id, corrigido); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Obter(ctx, id); e.Nome != "Festa corrigida" || e.Status != evento.Publicado || e.Local != "Salão" {
		t.Fatalf("evento = %+v", e)
	}
}

func TestEventoInexistente(t *testing.T) {
	ctx := context.Background()
	s := novoServico(t)
	_, errObter := s.Obter(ctx, 999)
	for _, err := range []error{errObter, s.Atualizar(ctx, 999, formulario()), s.Publicar(ctx, 999), s.VoltarParaRascunho(ctx, 999)} {
		if !errors.Is(err, evento.ErrNaoEncontrado) {
			t.Errorf("erro = %v", err)
		}
	}
}

// Antecipar o evento para antes do fim das vendas de antes, mudando os dois na
// mesma edição, não esbarra na regra do banco.
func TestAnteciparEventoEVendasJuntos(t *testing.T) {
	ctx := context.Background()
	s := novoServico(t)
	id, err := s.Criar(ctx, formulario())
	if err != nil {
		t.Fatal(err)
	}
	f := formulario()
	f.Data, f.VendasInicio, f.VendasFim = "2029-12-20T20:00", "2029-12-01T00:00", "2029-12-20T18:00"
	if err := s.Atualizar(ctx, id, f); err != nil {
		t.Fatal(err)
	}
	if e, err := s.Obter(ctx, id); err != nil || e.ParaFormulario().Data != f.Data || e.ParaFormulario().VendasFim != f.VendasFim {
		t.Fatalf("evento = %+v, %v", e, err)
	}
}
