# E-mail com resultado desconhecido é reenviado

Quando não dá para saber se o Gmail aceitou um envio (conexão caiu antes da resposta), reenviamos automaticamente, com exatamente o mesmo link e o mesmo QR de ingresso. Não temos idempotência no envio nem permissão para consultar os enviados (`gmail.send`), e preferimos o risco de duplicata ao de o comprador ficar sem o e-mail.

## Consequences

"Nova tentativa não duplica" (Fase 5) vale para falha confirmada e para execução repetida do agendador, não para resultado desconhecido.
