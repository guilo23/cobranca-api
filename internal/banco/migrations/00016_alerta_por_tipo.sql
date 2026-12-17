-- +goose Up
-- O tipo identifica alertas que não devem se repetir: no máximo um em aberto
-- por venda e tipo. Os alertas sem tipo continuam livres.
ALTER TABLE alertas ADD COLUMN tipo text;
CREATE UNIQUE INDEX alertas_um_aberto_por_tipo ON alertas (venda_id, tipo)
    WHERE resolvido_em IS NULL AND tipo IS NOT NULL;

-- +goose Down
DROP INDEX alertas_um_aberto_por_tipo;
ALTER TABLE alertas DROP COLUMN tipo;
