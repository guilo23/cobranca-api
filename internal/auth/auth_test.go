package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/guilo23/cobranca-api/internal/auth"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

func TestUsuarios(t *testing.T) {
	ctx := context.Background()
	pool := testebanco.Migrado(t)
	u := auth.Novo(pool)

	if err := u.Criar(ctx, " Admin@Exemplo.com ", "Admin", "senha-correta", auth.Admin); err != nil {
		t.Fatal(err)
	}

	var hash string
	if err := pool.QueryRow(ctx, "SELECT senha_hash FROM usuarios").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, "senha-correta") {
		t.Fatal("senha gravada em texto puro")
	}

	if _, err := u.Autenticar(ctx, "ADMIN@exemplo.com", "senha-correta"); err != nil {
		t.Fatalf("login válido: %v", err)
	}
	for _, c := range [][2]string{{"admin@exemplo.com", "errada"}, {"outro@exemplo.com", "senha-correta"}, {"", ""}} {
		if _, err := u.Autenticar(ctx, c[0], c[1]); !errors.Is(err, auth.ErrCredenciais) {
			t.Errorf("Autenticar(%q, %q) = %v", c[0], c[1], err)
		}
	}

	erros := []struct {
		email, nome, senha string
		quer               error
	}{
		{"admin@exemplo.com", "Outro", "senha-correta", auth.ErrEmailEmUso},
		{"sem-arroba", "A", "senha-correta", auth.ErrEmail},
		{"b@exemplo.com", " ", "senha-correta", auth.ErrNome},
		{"b@exemplo.com", "B", "1234567", auth.ErrSenhaCurta},
		{"b@exemplo.com", "B", strings.Repeat("a", 73), auth.ErrSenhaLonga},
	}
	for _, c := range erros {
		if err := u.Criar(ctx, c.email, c.nome, c.senha, auth.Admin); !errors.Is(err, c.quer) {
			t.Errorf("Criar(%q, %q) = %v; quer %v", c.email, c.nome, err, c.quer)
		}
	}
}

func TestPapelSenhaEDesativacao(t *testing.T) {
	ctx := context.Background()
	u := auth.Novo(testebanco.Migrado(t))
	if err := u.Criar(ctx, "p@x.com", "Porteiro", "senha-antiga", "gerente"); !errors.Is(err, auth.ErrPapel) {
		t.Fatalf("papel inválido: %v", err)
	}
	if err := u.Criar(ctx, "p@x.com", "Porteiro", "senha-antiga", auth.Portaria); err != nil {
		t.Fatal(err)
	}
	antes, err := u.Autenticar(ctx, "p@x.com", "senha-antiga")
	if err != nil || antes.Papel != auth.Portaria || antes.Nome != "Porteiro" {
		t.Fatalf("%+v %v", antes, err)
	}

	if err := u.TrocarSenha(ctx, "p@x.com", "curta"); !errors.Is(err, auth.ErrSenhaCurta) {
		t.Fatalf("senha curta: %v", err)
	}
	if err := u.TrocarSenha(ctx, " P@X.com ", "senha-nova"); err != nil {
		t.Fatal(err)
	}
	if _, err := u.Autenticar(ctx, "p@x.com", "senha-antiga"); !errors.Is(err, auth.ErrCredenciais) {
		t.Fatalf("senha antiga: %v", err)
	}
	depois, err := u.Autenticar(ctx, "p@x.com", "senha-nova")
	if err != nil || depois.Versao == antes.Versao {
		t.Fatalf("sessões antigas continuam valendo: %+v %v", depois, err)
	}

	if err := u.Desativar(ctx, "p@x.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := u.Autenticar(ctx, "p@x.com", "senha-nova"); !errors.Is(err, auth.ErrCredenciais) {
		t.Fatalf("desativado entrou: %v", err)
	}
	if _, achou, err := u.Obter(ctx, depois.ID); achou || err != nil {
		t.Fatalf("desativado: %v %v", achou, err)
	}
	if err := u.Reativar(ctx, "p@x.com"); err != nil {
		t.Fatal(err)
	}
	if us, achou, err := u.Obter(ctx, depois.ID); !achou || err != nil || us.Versao == depois.Versao {
		t.Fatalf("reativado: %+v %v %v", us, achou, err)
	}
	for _, err := range []error{u.TrocarSenha(ctx, "z@x.com", "senha-nova"), u.Desativar(ctx, "z@x.com"), u.Reativar(ctx, "z@x.com")} {
		if !errors.Is(err, auth.ErrDesconhecido) {
			t.Errorf("e-mail desconhecido: %v", err)
		}
	}
}
