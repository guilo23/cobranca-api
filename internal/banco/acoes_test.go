package banco_test

import (
	"context"
	"testing"
)

// A migration das ações do admin sobe num banco com pagamentos e alertas,
// volta e vai, sem mexer neles.
func TestMigrationDasAcoesDoAdmin(t *testing.T) {
	ctx := context.Background()
	p, db := provedor(t)
	if _, err := p.UpTo(ctx, 14); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO usuarios (email, nome, senha_hash, papel) VALUES ('a@x.com', 'Ana', 'x', 'admin');
		INSERT INTO eventos (nome, data, local, preco_pacote_centavos, ingressos_no_pacote,
			preco_extra_centavos, capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status)
		VALUES ('Festa', '2030-06-10', 'Salão', 10000, 1, 10000, 5, 2, '2030-01-01', '2030-06-01', 'publicado');
		INSERT INTO clientes (cpf, nome, email, telefone) VALUES ('52998224725', 'Ana', 'a@x.com', '11');
		INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo, preco_pacote_centavos,
			ingressos_no_pacote, preco_extra_centavos, quantidade_extras, valor_total_centavos, metodo, parcelas, status)
		VALUES (1, 1, 'Ana', 'a@x.com', '11', 1, 'pacote', 10000, 1, 10000, 0, 10000, 'pix', 1, 'paga');
		INSERT INTO cobrancas (venda_id, multa_bp, juros_mes_bp, dias_no_mes) VALUES (1, 200, 100, 30);
		INSERT INTO parcelas (cobranca_id, numero, valor_centavos, quitada_em) VALUES (1, 1, 10000, now());
		INSERT INTO pedidos_pagbank (parcela_id, tipo, reference_id, valor_centavos, valido_ate) VALUES (1, 'pix', 'R', 10000, now());
		INSERT INTO pagamentos (parcela_id, pedido_id, transacao_id, valor_centavos, pago_em, quitou, motivo)
		VALUES (1, 1, 'CHAR_1', 10000, now(), true, ''), (1, 1, 'CHAR_2', 10000, now(), false, 'a parcela já estava quitada');
		INSERT INTO alertas (venda_id, mensagem) VALUES (1, 'x'), (NULL, 'geral')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := p.UpTo(ctx, 15); err != nil {
			t.Fatal(err)
		}
		var abertos, naoAceitos int
		if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM alertas WHERE resolvido_em IS NULL),
			(SELECT count(*) FROM pagamentos WHERE aceito_em IS NULL)`).Scan(&abertos, &naoAceitos); err != nil ||
			abertos != 2 || naoAceitos != 2 {
			t.Fatalf("alertas abertos = %d, pagamentos não aceitos = %d, %v", abertos, naoAceitos, err)
		}
		// Só se aceita o que não quitou, e sempre com quem aceitou.
		for _, sql := range []string{
			"UPDATE pagamentos SET aceito_em = now(), aceito_por = 1 WHERE transacao_id = 'CHAR_1'",
			"UPDATE pagamentos SET aceito_em = now() WHERE transacao_id = 'CHAR_2'",
			"UPDATE alertas SET resolvido_em = now()",
		} {
			if _, err := db.ExecContext(ctx, sql); err == nil {
				t.Errorf("aceito: %s", sql)
			}
		}
		// Com as ações em uso, ainda volta.
		if _, err := db.ExecContext(ctx, `UPDATE pagamentos SET aceito_em = now(), aceito_por = 1 WHERE transacao_id = 'CHAR_2';
			UPDATE alertas SET resolvido_em = now(), resolvido_por = 1;
			INSERT INTO reembolsos (pagamento_id, valor_centavos, feito_em, motivo, registrado_em, registrado_por)
			VALUES (1, 5000, '2030-01-01', 'x', now(), 1)`); err != nil {
			t.Fatal(err)
		}
		if _, err := p.DownTo(ctx, 14); err != nil {
			t.Fatal(err)
		}
	}
}
