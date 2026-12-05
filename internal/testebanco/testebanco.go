// Package testebanco sobe um PostgreSQL real em contêiner para os testes.
// Há um contêiner por pacote testado e um banco novo por teste.
package testebanco

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/guilo23/cobranca-api/internal/banco"
)

var (
	subir   sync.Once
	urlBase string
	errBase error
	contado atomic.Int64
)

// Vazio devolve a URL de um banco recém-criado, sem nenhuma tabela.
func Vazio(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	subir.Do(func() {
		// O contêiner é removido pelo próprio testcontainers ao fim do processo.
		c, err := postgres.Run(ctx, "postgres:16-alpine", postgres.BasicWaitStrategies())
		if err != nil {
			errBase = err
			return
		}
		urlBase, errBase = c.ConnectionString(ctx, "sslmode=disable")
	})
	if errBase != nil {
		t.Fatalf("subir PostgreSQL (o Docker está rodando?): %v", errBase)
	}

	nome := fmt.Sprintf("teste_%d", contado.Add(1))
	conn, err := pgx.Connect(ctx, urlBase)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+nome); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(urlBase)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + nome
	return u.String()
}

// Migrado devolve um pool para um banco novo com as migrations aplicadas.
func Migrado(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	u := Vazio(t)
	if err := banco.Migrar(ctx, u); err != nil {
		t.Fatal(err)
	}
	pool, err := banco.Abrir(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
