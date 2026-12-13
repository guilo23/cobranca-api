-- +goose Up

-- Um ingresso por titular, emitido no 1º pagamento. O token é o conteúdo do
-- QR, em texto para o reenvio levar o mesmo QR (ADR 0015).
CREATE TABLE ingressos (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    venda_id           bigint      NOT NULL REFERENCES vendas (id),
    titular_id         bigint      NOT NULL REFERENCES titulares (id),
    token              text        NOT NULL UNIQUE CHECK (token <> ''),
    emitido_em         timestamptz NOT NULL,
    -- Correção do titular ou cancelamento da venda.
    invalidado_em      timestamptz,
    motivo_invalidacao text,
    -- Check-in (Fase 8).
    usado_em           timestamptz,
    -- Data e local do evento impressos no último PDF enviado; nulos até o envio.
    enviado_data       timestamptz,
    enviado_local      text,
    CONSTRAINT invalidacao_completa CHECK ((invalidado_em IS NULL) = (motivo_invalidacao IS NULL)),
    CONSTRAINT envio_completo CHECK ((enviado_data IS NULL) = (enviado_local IS NULL))
);
CREATE UNIQUE INDEX um_ingresso_ativo ON ingressos (titular_id) WHERE invalidado_em IS NULL;
CREATE INDEX ingressos_venda ON ingressos (venda_id);

-- O e-mail do ingresso não guarda token: o PDF é montado na hora do envio.
ALTER TABLE emails
    ADD COLUMN ingresso_id bigint REFERENCES ingressos (id),
    DROP CONSTRAINT emails_tipo_check,
    ADD CONSTRAINT emails_tipo_check CHECK (tipo IN ('formulario', 'pagamento', 'cancelamento', 'ingresso')),
    ADD CONSTRAINT ingresso_do_email CHECK ((tipo = 'ingresso') = (ingresso_id IS NOT NULL)),
    DROP CONSTRAINT token_ate_o_envio,
    ADD CONSTRAINT token_ate_o_envio CHECK (
        CASE WHEN tipo IN ('cancelamento', 'ingresso') THEN token IS NULL
             ELSE (status IN ('pendente', 'enviando')) = (token IS NOT NULL) END);
CREATE INDEX emails_ingresso ON emails (ingresso_id) WHERE ingresso_id IS NOT NULL;

-- +goose Down
DELETE FROM emails WHERE tipo = 'ingresso';
ALTER TABLE emails
    DROP CONSTRAINT ingresso_do_email,
    DROP COLUMN ingresso_id,
    DROP CONSTRAINT emails_tipo_check,
    ADD CONSTRAINT emails_tipo_check CHECK (tipo IN ('formulario', 'pagamento', 'cancelamento')),
    DROP CONSTRAINT token_ate_o_envio,
    ADD CONSTRAINT token_ate_o_envio CHECK (
        CASE WHEN tipo = 'cancelamento' THEN token IS NULL
             ELSE (status IN ('pendente', 'enviando')) = (token IS NOT NULL) END);
DROP TABLE ingressos;
