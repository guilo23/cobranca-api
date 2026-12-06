-- +goose Up

-- Fila de e-mails. O token fica guardado só até o Gmail confirmar o envio
-- (ou o e-mail ser cancelado ou falhar), para um reenvio levar o mesmo link
-- (ADR 0005).
CREATE TABLE emails (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    venda_id       bigint      NOT NULL REFERENCES vendas (id),
    tipo           text        NOT NULL CHECK (tipo IN ('formulario', 'pagamento')),
    parcela        int         CHECK (parcela >= 1),
    -- 1 link de parcela, 2 formulário, 3 ingresso, 4 reenvio
    prioridade     smallint    NOT NULL CHECK (prioridade BETWEEN 1 AND 4),
    para           text        NOT NULL CHECK (para <> ''),
    token          text,
    status         text        NOT NULL DEFAULT 'pendente'
                   CHECK (status IN ('pendente', 'enviando', 'enviado', 'falhou', 'cancelado')),
    tentativas     int         NOT NULL DEFAULT 0,
    proxima_em     timestamptz NOT NULL DEFAULT now(),
    enviando_desde timestamptz,
    enviado_em     timestamptz,
    ultimo_erro    text,
    criado_em      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT parcela_do_pagamento CHECK ((tipo = 'pagamento') = (parcela IS NOT NULL)),
    CONSTRAINT token_ate_o_envio CHECK ((status IN ('pendente', 'enviando')) = (token IS NOT NULL)),
    CONSTRAINT enviando_desde CHECK ((status = 'enviando') = (enviando_desde IS NOT NULL)),
    CONSTRAINT enviado_em CHECK ((status = 'enviado') = (enviado_em IS NOT NULL))
);
CREATE INDEX emails_na_fila ON emails (prioridade, id) WHERE status IN ('pendente', 'enviando');
CREATE INDEX emails_venda ON emails (venda_id);

-- Estado da fila: uma linha só. Pausada por cota, 429 ou autorização.
CREATE TABLE fila_de_email (
    unica       boolean PRIMARY KEY DEFAULT true CHECK (unica),
    pausada_ate timestamptz,
    motivo      text
);
INSERT INTO fila_de_email DEFAULT VALUES;

-- As 24h do formulário contam do envio: até o Gmail confirmar, o link existe
-- sem validade (e não abre).
ALTER TABLE vendas
    DROP CONSTRAINT formulario_completo,
    ADD CONSTRAINT formulario_completo CHECK (formulario_valido_ate IS NULL OR formulario_token_hash IS NOT NULL);

-- Alertas gerais (cota e autorização do Gmail) não têm venda.
ALTER TABLE alertas ALTER COLUMN venda_id DROP NOT NULL;

-- +goose Down
DELETE FROM alertas WHERE venda_id IS NULL;
ALTER TABLE alertas ALTER COLUMN venda_id SET NOT NULL;

-- Formulário ainda não enviado: ganha as 24h a partir de agora.
UPDATE vendas SET formulario_valido_ate = now() + interval '24 hours'
    WHERE formulario_token_hash IS NOT NULL AND formulario_valido_ate IS NULL;
ALTER TABLE vendas
    DROP CONSTRAINT formulario_completo,
    ADD CONSTRAINT formulario_completo CHECK ((formulario_token_hash IS NULL) = (formulario_valido_ate IS NULL));

DROP TABLE fila_de_email, emails;
