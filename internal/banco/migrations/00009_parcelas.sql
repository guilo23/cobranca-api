-- +goose Up

-- Link de compra que deixa o comprador escolher os dias 1 a 4 (ADR 0011).
ALTER TABLE links_de_compra ADD COLUMN permite_dias_iniciais boolean NOT NULL DEFAULT false;

-- Cancelamento manual (com o motivo do admin) ou automático. Vendas canceladas
-- antes desta fase (linha apagada da planilha) ficam sem os dois.
ALTER TABLE vendas
    ADD COLUMN cancelada_em        timestamptz,
    ADD COLUMN motivo_cancelamento text,
    ADD CONSTRAINT cancelamento_completo CHECK ((cancelada_em IS NULL) = (motivo_cancelamento IS NULL));

-- Alerta de "o e-mail da parcela não saiu até o vencimento", dado uma vez.
ALTER TABLE parcelas ADD COLUMN alerta_sem_email_em timestamptz;
CREATE INDEX parcelas_abertas_com_vencimento ON parcelas (vencimento)
    WHERE quitada_em IS NULL AND vencimento IS NOT NULL;

-- E-mail de cancelamento: sem link, então sem token.
ALTER TABLE emails
    DROP CONSTRAINT emails_tipo_check,
    ADD CONSTRAINT emails_tipo_check CHECK (tipo IN ('formulario', 'pagamento', 'cancelamento')),
    DROP CONSTRAINT token_ate_o_envio,
    ADD CONSTRAINT token_ate_o_envio CHECK (
        CASE WHEN tipo = 'cancelamento' THEN token IS NULL
             ELSE (status IN ('pendente', 'enviando')) = (token IS NOT NULL) END);

-- +goose Down
ALTER TABLE emails
    DROP CONSTRAINT token_ate_o_envio,
    ADD CONSTRAINT token_ate_o_envio CHECK ((status IN ('pendente', 'enviando')) = (token IS NOT NULL)),
    DROP CONSTRAINT emails_tipo_check,
    ADD CONSTRAINT emails_tipo_check CHECK (tipo IN ('formulario', 'pagamento'));
DROP INDEX parcelas_abertas_com_vencimento;
ALTER TABLE parcelas DROP COLUMN alerta_sem_email_em;
ALTER TABLE vendas
    DROP CONSTRAINT cancelamento_completo,
    DROP COLUMN motivo_cancelamento,
    DROP COLUMN cancelada_em;
ALTER TABLE links_de_compra DROP COLUMN permite_dias_iniciais;
