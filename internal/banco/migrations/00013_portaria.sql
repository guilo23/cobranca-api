-- +goose Up

-- Quem já existe continua com acesso ao painel inteiro.
ALTER TABLE usuarios
    ADD COLUMN papel text NOT NULL DEFAULT 'admin' CHECK (papel IN ('admin', 'portaria')),
    ADD COLUMN desativado_em timestamptz,
    -- Sobe ao trocar a senha ou desativar: sessões com outra versão não valem.
    ADD COLUMN versao_sessao int NOT NULL DEFAULT 0;
ALTER TABLE usuarios ALTER COLUMN papel DROP DEFAULT;

-- Check-in: quando, por quem e como (lendo o QR ou buscando o CPF).
ALTER TABLE ingressos
    ADD COLUMN usado_por bigint REFERENCES usuarios (id),
    ADD COLUMN usado_via text CHECK (usado_via IN ('qr', 'cpf')),
    ADD CONSTRAINT check_in_completo CHECK (
        (usado_em IS NULL) = (usado_por IS NULL) AND (usado_em IS NULL) = (usado_via IS NULL));

-- Check-ins desfeitos pelo admin.
CREATE TABLE check_ins_desfeitos (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ingresso_id  bigint      NOT NULL REFERENCES ingressos (id),
    usado_em     timestamptz NOT NULL,
    usado_por    bigint      NOT NULL REFERENCES usuarios (id),
    usado_via    text        NOT NULL,
    desfeito_em  timestamptz NOT NULL,
    desfeito_por bigint      NOT NULL REFERENCES usuarios (id),
    motivo       text        NOT NULL CHECK (motivo <> '')
);
CREATE INDEX check_ins_desfeitos_ingresso ON check_ins_desfeitos (ingresso_id);

-- +goose Down
DROP TABLE check_ins_desfeitos;
ALTER TABLE ingressos
    DROP CONSTRAINT check_in_completo,
    DROP COLUMN usado_via,
    DROP COLUMN usado_por;
ALTER TABLE usuarios
    DROP COLUMN versao_sessao,
    DROP COLUMN desativado_em,
    DROP COLUMN papel;
