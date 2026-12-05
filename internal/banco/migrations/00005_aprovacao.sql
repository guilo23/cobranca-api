-- +goose Up
-- O formulário dos titulares é um só por venda: reenviar troca o token, o que
-- invalida o anterior. Só o hash do token é guardado.
ALTER TABLE vendas
    ADD COLUMN motivo_rejeicao       text,
    ADD COLUMN formulario_token_hash bytea UNIQUE,
    ADD COLUMN formulario_valido_ate timestamptz,
    ADD CONSTRAINT rejeicao_tem_motivo CHECK ((status = 'rejeitada') = (motivo_rejeicao IS NOT NULL)),
    ADD CONSTRAINT formulario_completo CHECK ((formulario_token_hash IS NULL) = (formulario_valido_ate IS NULL)),
    ADD CONSTRAINT formulario_so_aguardando CHECK (formulario_token_hash IS NULL OR status = 'aguardando_titulares');

-- Um CPF não pode ser titular em duas vendas ativas do mesmo evento. Como
-- depende do status da venda, quem grava trava o evento antes (evento.Bloquear).
CREATE TABLE titulares (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    venda_id  bigint      NOT NULL REFERENCES vendas (id),
    nome      text        NOT NULL CHECK (nome <> ''),
    cpf       text        NOT NULL CHECK (cpf ~ '^[0-9]{11}$'),
    criado_em timestamptz NOT NULL DEFAULT now(),
    UNIQUE (venda_id, cpf)
);
CREATE INDEX titulares_cpf_idx ON titulares (cpf);

-- +goose Down
DROP TABLE titulares;
ALTER TABLE vendas
    DROP CONSTRAINT formulario_so_aguardando,
    DROP CONSTRAINT formulario_completo,
    DROP CONSTRAINT rejeicao_tem_motivo,
    DROP COLUMN formulario_valido_ate,
    DROP COLUMN formulario_token_hash,
    DROP COLUMN motivo_rejeicao;
