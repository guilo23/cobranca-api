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

func formulario(planilha string) evento.Formulario {
	return evento.Formulario{
		Nome: "Festa", Data: "2030-06-10T20:00", Local: "Salão", Preco: "1.234,56",
		Capacidade: "200", LimitePorComprador: "4", VendasInicio: "2030-01-01T00:00",
		VendasFim: "2030-06-10T18:00", Planilha: planilha,
	}
}

const (
	planilhaA = "planilha-aaaaaaaaaaaaaaaa"
	planilhaB = "planilha-bbbbbbbbbbbbbbbb"
)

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

	id, err := s.Criar(ctx, formulario(planilhaA))
	if err != nil {
		t.Fatal(err)
	}
	e, err := s.Obter(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != evento.Rascunho || *e.PrecoCentavos != 123456 || e.ParaFormulario().Data != "2030-06-10T20:00" {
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
	campoComErro(t, s.Publicar(ctx, id), "planilha")

	f := formulario(planilhaA)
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
	id, err := s.Criar(ctx, formulario(planilhaA))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Publicar(ctx, id); err != nil {
		t.Fatal(err)
	}

	incompleto := formulario(planilhaA)
	incompleto.Local = ""
	campoComErro(t, s.Atualizar(ctx, id, incompleto), "local")

	passado := formulario(planilhaA)
	passado.Data, passado.VendasInicio, passado.VendasFim = "2030-01-02T00:00", "2029-12-01T00:00", "2030-01-01T00:00"
	campoComErro(t, s.Atualizar(ctx, id, passado), "data")

	// Depois que o evento acontece, ainda dá para corrigir o resto.
	relogio = time.Date(2031, 1, 1, 0, 0, 0, 0, evento.Fuso)
	corrigido := formulario(planilhaA)
	corrigido.Nome = "Festa corrigida"
	if err := s.Atualizar(ctx, id, corrigido); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Obter(ctx, id); e.Nome != "Festa corrigida" || e.Status != evento.Publicado || e.Local != "Salão" {
		t.Fatalf("evento = %+v", e)
	}
}

func TestPlanilhaUnica(t *testing.T) {
	ctx := context.Background()
	s := novoServico(t)
	if _, err := s.Criar(ctx, formulario(planilhaA)); err != nil {
		t.Fatal(err)
	}
	_, err := s.Criar(ctx, formulario(planilhaA))
	campoComErro(t, err, "planilha")

	id, err := s.Criar(ctx, formulario(planilhaB))
	if err != nil {
		t.Fatal(err)
	}
	campoComErro(t, s.Atualizar(ctx, id, formulario(planilhaA)), "planilha")

	// Vários rascunhos sem planilha são permitidos.
	for range 2 {
		if _, err := s.Criar(ctx, evento.Formulario{Nome: "x"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEventoInexistente(t *testing.T) {
	ctx := context.Background()
	s := novoServico(t)
	_, errObter := s.Obter(ctx, 999)
	for _, err := range []error{errObter, s.Atualizar(ctx, 999, formulario(planilhaA)), s.Publicar(ctx, 999), s.VoltarParaRascunho(ctx, 999)} {
		if !errors.Is(err, evento.ErrNaoEncontrado) {
			t.Errorf("erro = %v", err)
		}
	}
}
