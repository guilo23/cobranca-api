package banco_test

import (
	"context"
	"testing"
)

// A migration da liberação sobe sobre eventos e e-mails, impõe as regras novas,
// e volta mesmo com um evento liberado cujo limite já não caberia.
func TestMigrationDaLiberacaoDosExtras(t *testing.T) {
	ctx := context.Background()
	p, db := provedor(t)
	if _, err := p.UpTo(ctx, 16); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO eventos (nome, data, local, preco_pacote_centavos, ingressos_no_pacote,
			preco_extra_centavos, capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status)
		VALUES ('Festa', '2030-06-10', 'Salão', 10000, 1, 10000, 10, 5, '2030-01-01', '2030-06-01', 'publicado');
		INSERT INTO clientes (cpf, nome, email, telefone) VALUES ('52998224725', 'Ana', 'a@x.com', '11');
		INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo, preco_pacote_centavos,
			ingressos_no_pacote, preco_extra_centavos, quantidade_extras, valor_total_centavos, metodo, parcelas, status)
		VALUES (1, 1, 'Ana', 'a@x.com', '11', 1, 'pacote', 10000, 1, 10000, 0, 10000, 'pix', 1, 'paga');
		INSERT INTO emails (venda_id, tipo, prioridade, para) VALUES (1, 'cancelamento', 4, 'a@x.com')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := p.UpTo(ctx, 17); err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{
			"UPDATE eventos SET limite_por_comprador = 10",
			"UPDATE eventos SET liberar_extras_dias = 0",
			"UPDATE eventos SET liberar_extras_dias = 3, extras_liberados_em = now()",
		} {
			if _, err := db.ExecContext(ctx, sql); err == nil {
				t.Errorf("aceito: %s", sql)
			}
		}
		if _, err := db.ExecContext(ctx, `UPDATE eventos SET extras_liberados_em = now(), capacidade = 3;
			INSERT INTO emails (venda_id, tipo, prioridade, para, token) VALUES (1, 'extras', 5, 'a@x.com', 't')`); err != nil {
			t.Fatal(err)
		}
		if _, err := p.DownTo(ctx, 16); err != nil {
			t.Fatal(err)
		}
		var limite, emails int
		if err := db.QueryRowContext(ctx, "SELECT limite_por_comprador, (SELECT count(*) FROM emails) FROM eventos").Scan(
			&limite, &emails); err != nil || limite != 2 || emails != 1 {
			t.Fatalf("limite = %d, e-mails = %d, %v", limite, emails, err)
		}
	}
}
