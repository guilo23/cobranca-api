-- +goose Up
-- A cobrança guarda a regra de encargos da época da criação: uma regra nova
-- vale só para vendas novas. Percentuais em pontos-base (200 = 2%).
CREATE TABLE cobrancas (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    venda_id    bigint      NOT NULL UNIQUE REFERENCES vendas (id),
    multa_bp    integer     NOT NULL CHECK (multa_bp >= 0),
    juros_mes_bp integer    NOT NULL CHECK (juros_mes_bp >= 0),
    dias_no_mes integer     NOT NULL CHECK (dias_no_mes > 0),
    criado_em   timestamptz NOT NULL DEFAULT now()
);

-- O vencimento só existe a partir da 2ª parcela e depois do 1º pagamento (ADR 0006).
CREATE TABLE parcelas (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cobranca_id     bigint      NOT NULL REFERENCES cobrancas (id),
    numero          integer     NOT NULL CHECK (numero >= 1),
    valor_centavos  bigint      NOT NULL CHECK (valor_centavos > 0),
    vencimento      date,
    -- Link de pagamento fixo; só o hash do token. Gerar outro invalida o anterior.
    link_token_hash bytea UNIQUE,
    quitada_em      timestamptz,
    UNIQUE (cobranca_id, numero)
);

-- Cada tentativa de cobrar no PagBank: o QR Pix do dia ou um Checkout. A linha
-- é gravada antes da chamada à API, para um pedido criado sem resposta
-- (timeout) ainda ser reconhecido pelo reference_id.
CREATE TABLE pedidos_pagbank (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    parcela_id     bigint      NOT NULL REFERENCES parcelas (id),
    tipo           text        NOT NULL CHECK (tipo IN ('pix', 'checkout')),
    reference_id   text        NOT NULL UNIQUE,
    pagbank_id     text        UNIQUE, -- ORDE_ ou CHEC_; nulo se a criação não respondeu
    valor_centavos bigint      NOT NULL CHECK (valor_centavos > 0),
    valido_ate     timestamptz NOT NULL,
    qr_texto       text,
    link_checkout  text,
    falha          text,
    inativado_em   timestamptz,
    -- Não precisa mais ser consultado.
    encerrado_em   timestamptz,
    criado_em      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX pedidos_pagbank_parcela_idx ON pedidos_pagbank (parcela_id);

-- Um pagamento nem sempre quita a parcela (ADR 0002).
CREATE TABLE pagamentos (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    parcela_id         bigint      NOT NULL REFERENCES parcelas (id),
    pedido_id          bigint      NOT NULL REFERENCES pedidos_pagbank (id),
    transacao_id       text        NOT NULL UNIQUE, -- CHAR_ do PagBank
    valor_centavos     bigint      NOT NULL,
    pago_em            timestamptz NOT NULL,
    quitou             boolean     NOT NULL,
    motivo             text        NOT NULL DEFAULT '', -- por que não quitou
    devolvido_centavos bigint      NOT NULL DEFAULT 0,
    registrado_em      timestamptz NOT NULL DEFAULT now(),
    CHECK (quitou = (motivo = ''))
);
CREATE INDEX pagamentos_parcela_idx ON pagamentos (parcela_id);

CREATE TABLE webhooks_recebidos (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    recebido_em       timestamptz NOT NULL DEFAULT now(),
    corpo             text        NOT NULL,
    assinatura_valida boolean     NOT NULL,
    erro              text        NOT NULL DEFAULT ''
);

-- Bloqueio de entrada: a venda continua ativa (ADR 0004).
ALTER TABLE vendas
    ADD COLUMN entrada_bloqueada_em timestamptz,
    ADD COLUMN bloqueio_motivo      text,
    ADD CONSTRAINT bloqueio_tem_motivo CHECK ((entrada_bloqueada_em IS NULL) = (bloqueio_motivo IS NULL));

-- Vendas que já aguardavam pagamento ganham a cobrança, com a regra atual.
-- Os centavos restantes vão para a 1ª parcela.
INSERT INTO cobrancas (venda_id, multa_bp, juros_mes_bp, dias_no_mes)
SELECT id, 200, 100, 30 FROM vendas WHERE status = 'aguardando_pagamento';

INSERT INTO parcelas (cobranca_id, numero, valor_centavos)
SELECT c.id, n.numero,
    v.valor_total_centavos / q.total
        + CASE WHEN n.numero = 1 THEN v.valor_total_centavos % q.total ELSE 0 END
FROM cobrancas c
JOIN vendas v ON v.id = c.venda_id
CROSS JOIN LATERAL (SELECT CASE WHEN v.metodo = 'pix' THEN v.parcelas ELSE 1 END AS total) q
CROSS JOIN LATERAL generate_series(1, q.total) AS n (numero);

-- +goose Down
ALTER TABLE vendas
    DROP CONSTRAINT bloqueio_tem_motivo,
    DROP COLUMN bloqueio_motivo,
    DROP COLUMN entrada_bloqueada_em;
DROP TABLE webhooks_recebidos, pagamentos, pedidos_pagbank, parcelas, cobrancas;
