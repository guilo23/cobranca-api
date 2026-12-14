-- +goose Up
-- Devolução feita no painel do PagBank e registrada aqui (ADR 0003).
CREATE TABLE reembolsos (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    pagamento_id   bigint      NOT NULL REFERENCES pagamentos (id),
    valor_centavos bigint      NOT NULL CHECK (valor_centavos > 0),
    feito_em       date        NOT NULL,
    motivo         text        NOT NULL CHECK (motivo <> ''),
    registrado_em  timestamptz NOT NULL,
    registrado_por bigint      NOT NULL REFERENCES usuarios (id)
);
CREATE INDEX reembolsos_pagamento ON reembolsos (pagamento_id);

-- Pagamento que não quitou sozinho e o admin aceitou, perdoando a diferença
-- (ADR 0002). quitou e motivo continuam contando o que houve na chegada.
ALTER TABLE pagamentos
    ADD COLUMN aceito_em  timestamptz,
    ADD COLUMN aceito_por bigint REFERENCES usuarios (id),
    ADD CONSTRAINT aceite_completo CHECK ((aceito_em IS NULL) = (aceito_por IS NULL)),
    ADD CONSTRAINT aceite_do_que_nao_quitou CHECK (aceito_em IS NULL OR NOT quitou);

ALTER TABLE alertas
    ADD COLUMN resolvido_em  timestamptz,
    ADD COLUMN resolvido_por bigint REFERENCES usuarios (id),
    ADD CONSTRAINT resolucao_completa CHECK ((resolvido_em IS NULL) = (resolvido_por IS NULL));
CREATE INDEX alertas_abertos ON alertas (id) WHERE resolvido_em IS NULL;

-- +goose Down
DROP INDEX alertas_abertos;
ALTER TABLE alertas
    DROP CONSTRAINT resolucao_completa,
    DROP COLUMN resolvido_por,
    DROP COLUMN resolvido_em;
ALTER TABLE pagamentos
    DROP CONSTRAINT aceite_do_que_nao_quitou,
    DROP CONSTRAINT aceite_completo,
    DROP COLUMN aceito_por,
    DROP COLUMN aceito_em;
DROP TABLE reembolsos;
