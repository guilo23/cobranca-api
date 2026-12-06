-- +goose Up
-- ADR 0009: as vendas vêm do formulário de compra, não mais da planilha.

-- O token fica em texto: só abre o formulário de compra, e o admin precisa
-- poder copiá-lo de novo. O link é usado quando uma venda aponta para ele.
CREATE TABLE links_de_compra (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    evento_id     bigint      NOT NULL REFERENCES eventos (id),
    token         uuid        NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    apelido       text        NOT NULL DEFAULT '',
    valido_ate    timestamptz NOT NULL,
    revogado_em   timestamptz,
    -- Só a última recusa por regra do evento (limite, vagas), para o admin ver.
    ultima_recusa text,
    recusado_em   timestamptz,
    criado_em     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT recusa_completa CHECK ((ultima_recusa IS NULL) = (recusado_em IS NULL))
);
CREATE INDEX links_de_compra_evento_idx ON links_de_compra (evento_id);

-- Vendas importadas da planilha continuam valendo, sem link de origem.
ALTER TABLE vendas
    ADD COLUMN link_de_compra_id bigint UNIQUE REFERENCES links_de_compra (id),
    DROP COLUMN linha_vista,
    DROP COLUMN linha_id;

DROP TABLE erros_de_linha, sincronizacoes;

ALTER TABLE eventos
    DROP CONSTRAINT publicado_completo,
    DROP COLUMN planilha_id,
    ADD CONSTRAINT publicado_completo CHECK (
        status <> 'publicado' OR (
            data IS NOT NULL AND local <> '' AND preco_centavos IS NOT NULL
            AND capacidade IS NOT NULL AND limite_por_comprador IS NOT NULL
            AND vendas_inicio IS NOT NULL AND vendas_fim IS NOT NULL
        )
    );

-- +goose Down
-- Eventos publicados voltam a rascunho: não há planilha para recolocar.
UPDATE eventos SET status = 'rascunho' WHERE status = 'publicado';
ALTER TABLE eventos
    DROP CONSTRAINT publicado_completo,
    ADD COLUMN planilha_id text UNIQUE CHECK (planilha_id <> ''),
    ADD CONSTRAINT publicado_completo CHECK (
        status <> 'publicado' OR (
            data IS NOT NULL AND local <> '' AND preco_centavos IS NOT NULL
            AND capacidade IS NOT NULL AND limite_por_comprador IS NOT NULL
            AND vendas_inicio IS NOT NULL AND vendas_fim IS NOT NULL
            AND planilha_id IS NOT NULL
        )
    );

CREATE TABLE sincronizacoes (
    evento_id    bigint PRIMARY KEY REFERENCES eventos (id),
    executada_em timestamptz NOT NULL,
    origem       text        NOT NULL CHECK (origem IN ('gatilho', 'agendada', 'manual')),
    falha        text        NOT NULL DEFAULT '',
    novas        integer     NOT NULL DEFAULT 0,
    atualizadas  integer     NOT NULL DEFAULT 0,
    canceladas   integer     NOT NULL DEFAULT 0
);
CREATE TABLE erros_de_linha (
    evento_id bigint  NOT NULL REFERENCES eventos (id),
    linha     integer NOT NULL,
    linha_id  text    NOT NULL,
    motivo    text    NOT NULL,
    PRIMARY KEY (evento_id, linha)
);

-- O id da venda faz as vezes do id da linha.
ALTER TABLE vendas
    ADD COLUMN linha_id text,
    ADD COLUMN linha_vista text NOT NULL DEFAULT '';
UPDATE vendas SET linha_id = id::text;
ALTER TABLE vendas
    ALTER COLUMN linha_id SET NOT NULL,
    ADD CHECK (linha_id <> ''),
    ADD UNIQUE (evento_id, linha_id),
    DROP COLUMN link_de_compra_id;

DROP TABLE links_de_compra;
