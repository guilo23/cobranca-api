-- +goose Up
-- O PagBank não assina os avisos (ADR 0013): o aviso só aponta o pedido, que
-- é consultado na API.
ALTER TABLE webhooks_recebidos DROP COLUMN assinatura_valida;

-- +goose Down
ALTER TABLE webhooks_recebidos ADD COLUMN assinatura_valida boolean NOT NULL DEFAULT false;
