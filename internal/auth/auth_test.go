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

	if err := u.Criar(ctx, " Admin@Exemplo.com ", "Admin", "senha-correta"); err != nil {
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
		if err := u.Criar(ctx, c.email, c.nome, c.senha); !errors.Is(err, c.quer) {
			t.Errorf("Criar(%q, %q) = %v; quer %v", c.email, c.nome, err, c.quer)
		}
	}
}
