-- +goose Up
-- Rascunho pode ficar incompleto (só o nome é obrigatório);
-- publicado exige tudo, menos a descrição.
CREATE TABLE eventos (
    id                   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    nome                 text        NOT NULL CHECK (nome <> ''),
    descricao            text        NOT NULL DEFAULT '',
    data                 timestamptz,
    local                text        NOT NULL DEFAULT '',
    preco_centavos       bigint      CHECK (preco_centavos > 0),
    capacidade           integer     CHECK (capacidade >= 1),
    limite_por_comprador integer     CHECK (limite_por_comprador >= 1),
    vendas_inicio        timestamptz,
    vendas_fim           timestamptz,
    planilha_id          text        UNIQUE CHECK (planilha_id <> ''),
    status               text        NOT NULL DEFAULT 'rascunho'
                                     CHECK (status IN ('rascunho', 'publicado')),
    criado_em            timestamptz NOT NULL DEFAULT now(),
    atualizado_em        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT limite_ate_capacidade CHECK (limite_por_comprador <= capacidade),
    CONSTRAINT vendas_em_ordem CHECK (vendas_inicio < vendas_fim),
    CONSTRAINT vendas_ate_o_evento CHECK (vendas_fim <= data),
    CONSTRAINT publicado_completo CHECK (
        status <> 'publicado' OR (
            data IS NOT NULL AND local <> '' AND preco_centavos IS NOT NULL
            AND capacidade IS NOT NULL AND limite_por_comprador IS NOT NULL
            AND vendas_inicio IS NOT NULL AND vendas_fim IS NOT NULL
            AND planilha_id IS NOT NULL
        )
    )
);

-- +goose Down
DROP TABLE eventos;
