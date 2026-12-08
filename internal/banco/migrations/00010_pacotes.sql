-- +goose Up

-- ADR 0012: o evento vende um pacote (preço fixo, com o ingresso do comprador
-- e os brindes) e ingressos extras por unidade. Ainda não há vendas reais:
-- esta migration não converte vendas e recusa rodar se houver alguma (resete
-- o banco).
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM vendas) THEN
        RAISE EXCEPTION 'ADR 0012: há vendas no banco; resete o banco antes desta migration';
    END IF;
END $$;
-- +goose StatementEnd

-- Eventos já cadastrados: o preço vira o do pacote, com um ingresso, e o do
-- extra começa igual.
ALTER TABLE eventos RENAME COLUMN preco_centavos TO preco_pacote_centavos;
ALTER TABLE eventos RENAME CONSTRAINT eventos_preco_centavos_check TO eventos_preco_pacote_centavos_check;
ALTER TABLE eventos
    ADD COLUMN ingressos_no_pacote  integer CHECK (ingressos_no_pacote >= 1),
    ADD COLUMN preco_extra_centavos bigint  CHECK (preco_extra_centavos > 0);
UPDATE eventos SET ingressos_no_pacote = 1, preco_extra_centavos = preco_pacote_centavos
    WHERE preco_pacote_centavos IS NOT NULL;
-- Para caber nas regras novas: capacidade acima do pacote, limite só de extras.
UPDATE eventos SET capacidade = greatest(capacidade, 2) WHERE capacidade IS NOT NULL;
UPDATE eventos SET limite_por_comprador = least(limite_por_comprador, capacidade - coalesce(ingressos_no_pacote, 1))
    WHERE limite_por_comprador IS NOT NULL AND capacidade IS NOT NULL;

-- O limite por comprador conta só os extras; todo evento oferece extras.
ALTER TABLE eventos
    DROP CONSTRAINT limite_ate_capacidade,
    ADD CONSTRAINT pacote_cabe CHECK (capacidade > ingressos_no_pacote),
    ADD CONSTRAINT limite_ate_capacidade CHECK (limite_por_comprador <= capacidade - ingressos_no_pacote),
    DROP CONSTRAINT publicado_completo,
    ADD CONSTRAINT publicado_completo CHECK (
        status <> 'publicado' OR (
            data IS NOT NULL AND local <> '' AND preco_pacote_centavos IS NOT NULL
            AND ingressos_no_pacote IS NOT NULL AND preco_extra_centavos IS NOT NULL
            AND capacidade IS NOT NULL AND limite_por_comprador IS NOT NULL
            AND vendas_inicio IS NOT NULL AND vendas_fim IS NOT NULL
        )
    );

-- A venda é do pacote (com ou sem extras) ou só de extras, ligada à venda do
-- pacote. Guarda a cópia dos preços da época. quantidade continua sendo o
-- total de ingressos (titulares e PDFs). As contas abaixo são as mesmas de
-- venda.Precos.
ALTER TABLE vendas
    DROP CONSTRAINT total_confere,
    DROP COLUMN preco_unitario_centavos,
    ADD COLUMN tipo                  text    NOT NULL CHECK (tipo IN ('pacote', 'extras')),
    ADD COLUMN preco_pacote_centavos bigint  NOT NULL CHECK (preco_pacote_centavos >= 0),
    ADD COLUMN ingressos_no_pacote   integer NOT NULL CHECK (ingressos_no_pacote >= 0),
    ADD COLUMN preco_extra_centavos  bigint  NOT NULL CHECK (preco_extra_centavos > 0),
    ADD COLUMN quantidade_extras     integer NOT NULL CHECK (quantidade_extras >= 0),
    ADD COLUMN venda_pacote_id       bigint  REFERENCES vendas (id),
    ADD CONSTRAINT tipo_confere CHECK (
        (tipo = 'pacote' AND venda_pacote_id IS NULL
            AND preco_pacote_centavos > 0 AND ingressos_no_pacote >= 1)
        OR (tipo = 'extras' AND venda_pacote_id IS NOT NULL
            AND preco_pacote_centavos = 0 AND ingressos_no_pacote = 0 AND quantidade_extras >= 1)
    ),
    ADD CONSTRAINT quantidade_confere CHECK (quantidade = ingressos_no_pacote + quantidade_extras),
    ADD CONSTRAINT total_confere CHECK (
        valor_total_centavos = preco_pacote_centavos + preco_extra_centavos * quantidade_extras);
CREATE INDEX vendas_pacote_idx ON vendas (venda_pacote_id);

-- Um pacote ativo por CPF no evento. A regra é conferida na transação que
-- trava o evento; o índice é a segunda barreira.
CREATE UNIQUE INDEX um_pacote_ativo ON vendas (evento_id, cliente_id)
    WHERE tipo = 'pacote' AND status NOT IN ('rejeitada', 'expirada', 'cancelada');

-- Link de extras: um link de compra preso à venda do pacote (e por ela ao CPF).
ALTER TABLE links_de_compra ADD COLUMN venda_pacote_id bigint REFERENCES vendas (id);
CREATE INDEX links_de_compra_pacote_idx ON links_de_compra (venda_pacote_id);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM vendas) THEN
        RAISE EXCEPTION 'há vendas no banco; resete o banco para voltar antes do ADR 0012';
    END IF;
END $$;
-- +goose StatementEnd
DELETE FROM links_de_compra WHERE venda_pacote_id IS NOT NULL;
DROP INDEX links_de_compra_pacote_idx;
ALTER TABLE links_de_compra DROP COLUMN venda_pacote_id;
DROP INDEX um_pacote_ativo;
DROP INDEX vendas_pacote_idx;
ALTER TABLE vendas
    DROP CONSTRAINT total_confere,
    DROP CONSTRAINT quantidade_confere,
    DROP CONSTRAINT tipo_confere,
    DROP COLUMN venda_pacote_id,
    DROP COLUMN quantidade_extras,
    DROP COLUMN preco_extra_centavos,
    DROP COLUMN ingressos_no_pacote,
    DROP COLUMN preco_pacote_centavos,
    DROP COLUMN tipo,
    ADD COLUMN preco_unitario_centavos bigint NOT NULL CHECK (preco_unitario_centavos > 0),
    ADD CONSTRAINT total_confere CHECK (valor_total_centavos = preco_unitario_centavos * quantidade);
ALTER TABLE eventos
    DROP CONSTRAINT publicado_completo,
    DROP CONSTRAINT limite_ate_capacidade,
    DROP CONSTRAINT pacote_cabe,
    DROP COLUMN preco_extra_centavos,
    DROP COLUMN ingressos_no_pacote;
ALTER TABLE eventos RENAME CONSTRAINT eventos_preco_pacote_centavos_check TO eventos_preco_centavos_check;
ALTER TABLE eventos RENAME COLUMN preco_pacote_centavos TO preco_centavos;
ALTER TABLE eventos
    ADD CONSTRAINT limite_ate_capacidade CHECK (limite_por_comprador <= capacidade),
    ADD CONSTRAINT publicado_completo CHECK (
        status <> 'publicado' OR (
            data IS NOT NULL AND local <> '' AND preco_centavos IS NOT NULL
            AND capacidade IS NOT NULL AND limite_por_comprador IS NOT NULL
            AND vendas_inicio IS NOT NULL AND vendas_fim IS NOT NULL
        )
    );
