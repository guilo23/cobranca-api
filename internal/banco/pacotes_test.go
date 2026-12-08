package banco_test

import (
	"context"
	"database/sql"
	"io/fs"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/guilo23/cobranca-api/internal/banco"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

func provedor(t *testing.T) (*goose.Provider, *sql.DB) {
	t.Helper()
	db, err := sql.Open("pgx", testebanco.Vazio(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	dir, err := fs.Sub(banco.Arquivos, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, dir)
	if err != nil {
		t.Fatal(err)
	}
	return p, db
}

// ADR 0012: sem vendas reais, a migration dos pacotes não converte vendas e
// recusa rodar se houver alguma. Eventos já cadastrados são convertidos.
func TestMigrationDosPacotes(t *testing.T) {
	ctx := context.Background()
	p, db := provedor(t)
	if _, err := p.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO eventos (nome, data, local, preco_centavos, capacidade,
			limite_por_comprador, vendas_inicio, vendas_fim, status)
		VALUES ('Festa', '2030-06-10', 'Salão', 10000, 5, 5, '2030-01-01', '2030-06-01', 'publicado');
		INSERT INTO clientes (cpf, nome, email, telefone) VALUES ('52998224725', 'Ana', 'a@x.com', '11');
		INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade,
			preco_unitario_centavos, valor_total_centavos, metodo, parcelas)
		VALUES (1, 1, 'Ana', 'a@x.com', '11', 1, 10000, 10000, 'pix', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err == nil || !strings.Contains(err.Error(), "resete o banco") {
		t.Fatalf("migração com vendas: %v", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM vendas"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var pacote, extra int64
	var noPacote, capacidade, limite int
	if err := db.QueryRowContext(ctx, `SELECT preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos,
		capacidade, limite_por_comprador FROM eventos`).Scan(&pacote, &noPacote, &extra, &capacidade, &limite); err != nil {
		t.Fatal(err)
	}
	if pacote != 10000 || noPacote != 1 || extra != 10000 || capacidade != 5 || limite != 4 {
		t.Fatalf("evento = %d %d %d %d %d", pacote, noPacote, extra, capacidade, limite)
	}
	// E volta.
	if _, err := p.DownTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
}
