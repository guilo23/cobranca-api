package banco_test

import (
	"context"
	"sync"
	"testing"

	"github.com/guilo23/cobranca-api/internal/banco"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

func TestBancoVazioSobe(t *testing.T) {
	ctx := context.Background()
	url := testebanco.Vazio(t)
	if err := banco.Migrar(ctx, url); err != nil {
		t.Fatal(err)
	}
	pool, err := banco.Abrir(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	for _, tabela := range []string{"usuarios", "sessions", "eventos"} {
		var existe bool
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", tabela).Scan(&existe); err != nil {
			t.Fatal(err)
		}
		if !existe {
			t.Errorf("tabela %s não foi criada", tabela)
		}
	}

	contar := func() (n int) {
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM goose_db_version").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	antes := contar()
	if err := banco.Migrar(ctx, url); err != nil {
		t.Fatalf("segunda execução: %v", err)
	}
	if depois := contar(); depois != antes {
		t.Errorf("segunda execução mudou o histórico: %d -> %d", antes, depois)
	}
}

func TestMigrarEmParalelo(t *testing.T) {
	url := testebanco.Vazio(t)
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if err := banco.Migrar(context.Background(), url); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}
