-- +goose Up
-- No cartão parcelado, os juros são do comprador e ficam com o PagBank. O
-- pagamento guarda quanto do valor é juros, para não contar como recebido.
ALTER TABLE pagamentos ADD COLUMN juros_centavos bigint NOT NULL DEFAULT 0 CHECK (juros_centavos >= 0);

-- Só quita quando valor - juros = cobrado: nos já quitados, a diferença é juros.
UPDATE pagamentos pg SET juros_centavos = pg.valor_centavos - pp.valor_centavos
FROM pedidos_pagbank pp
WHERE pp.id = pg.pedido_id AND pp.tipo = 'checkout' AND pg.quitou AND pg.valor_centavos > pp.valor_centavos;

-- +goose Down
ALTER TABLE pagamentos DROP COLUMN juros_centavos;
