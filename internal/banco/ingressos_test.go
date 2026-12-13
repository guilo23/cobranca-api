package banco_test

import (
	"context"
	"testing"
)

// A migration dos ingressos volta e vai sem perder os outros e-mails.
func TestMigrationDosIngressosVoltaEVai(t *testing.T) {
	ctx := context.Background()
	p, db := provedor(t)
	if _, err := p.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO eventos (nome, data, local, preco_pacote_centavos, ingressos_no_pacote,
			preco_extra_centavos, capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status)
		VALUES ('Festa', '2030-06-10', 'Salão', 10000, 1, 10000, 5, 2, '2030-01-01', '2030-06-01', 'publicado');
		INSERT INTO clientes (cpf, nome, email, telefone) VALUES ('52998224725', 'Ana', 'a@x.com', '11');
		INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo, preco_pacote_centavos,
			ingressos_no_pacote, preco_extra_centavos, quantidade_extras, valor_total_centavos, metodo, parcelas)
		VALUES (1, 1, 'Ana', 'a@x.com', '11', 1, 'pacote', 10000, 1, 10000, 0, 10000, 'pix', 1);
		INSERT INTO titulares (venda_id, nome, cpf) VALUES (1, 'Ana', '52998224725');
		INSERT INTO ingressos (venda_id, titular_id, token, emitido_em) VALUES (1, 1, 'T', now());
		INSERT INTO emails (venda_id, tipo, prioridade, para, ingresso_id) VALUES (1, 'ingresso', 3, 'a@x.com', 1);
		INSERT INTO emails (venda_id, tipo, prioridade, para) VALUES (1, 'cancelamento', 4, 'a@x.com')`); err != nil {
		t.Fatal(err)
	}
	// Um titular não tem dois ingressos válidos.
	if _, err := db.ExecContext(ctx, "INSERT INTO ingressos (venda_id, titular_id, token, emitido_em) VALUES (1, 1, 'U', now())"); err == nil {
		t.Fatal("segundo ingresso válido aceito")
	}
	if _, err := p.DownTo(ctx, 11); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM emails").Scan(&n); err != nil || n != 1 {
		t.Fatalf("e-mails = %d, %v", n, err)
	}
}

// Quem já tinha login vira admin, e a migration da portaria volta e vai.
func TestMigrationDaPortaria(t *testing.T) {
	ctx := context.Background()
	p, db := provedor(t)
	if _, err := p.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO usuarios (email, nome, senha_hash) VALUES ('a@x.com', 'Ana', 'x')"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := p.UpTo(ctx, 13); err != nil {
			t.Fatal(err)
		}
		var papel string
		if err := db.QueryRowContext(ctx, "SELECT papel FROM usuarios").Scan(&papel); err != nil || papel != "admin" {
			t.Fatalf("papel = %q, %v", papel, err)
		}
		if _, err := db.ExecContext(ctx, "INSERT INTO usuarios (email, nome, senha_hash) VALUES ('b@x.com', 'B', 'x')"); err == nil {
			t.Fatal("usuário novo sem papel aceito")
		}
		if _, err := p.DownTo(ctx, 12); err != nil {
			t.Fatal(err)
		}
	}
}
