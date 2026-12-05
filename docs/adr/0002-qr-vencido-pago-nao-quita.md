# Pagamento de QR vencido não quita a parcela

Um pagamento é conferido pela data de pagamento informada pelo PagBank, não pela chegada do webhook: feito dentro da validade do QR, quita normalmente. Feito depois, é registrado, **não** quita e gera alerta para o admin decidir entre quitar perdoando a diferença ou devolver; o mesmo vale para pagamento de parcela já quitada ou de venda cancelada. Preferimos isso a perdoar automaticamente ou manter saldo parcial (a diferença costuma ser de centavos, abaixo do mínimo por QR).

## Consequences

A parcela de quem já pagou continua em aberto, e pode bloquear a entrada, até o admin resolver.
