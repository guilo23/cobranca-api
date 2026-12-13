# O webhook do PagBank vale só como aviso

A Fase 4 aceitava o webhook do PagBank só com a assinatura ECDSA do cabeçalho `x-payload-signature`, conferida com a chave pública de `/public-keys/webhook`, e conciliava o pedido pelo corpo do aviso. No teste no sandbox, em 12/12/2026, os avisos de pedidos (`X-Product-Origin: ORDER`) chegaram sem assinatura nenhuma: nem `x-payload-signature` nem `x-authenticity-token`, o método antigo da documentação. Todos foram recusados, e o pagamento só foi confirmado pela consulta periódica. A documentação descreve os dois métodos e não diz qual vale para cada conta ou produto.

Por isso o webhook passa a ser só um aviso de que um pedido mudou. Do corpo sai só o `id` do pedido. O sistema consulta o pedido em `GET /orders/{id}` com o próprio token e concilia pelo que a API devolve. O corpo continua guardado em `webhooks_recebidos`, para conferência. Se o PagBank não conhece o pedido, o aviso é recusado com 400 e não volta. Se a consulta falha por outro motivo, a resposta é 500, e o PagBank tenta de novo.

## Considered Options

- Exigir a assinatura ECDSA: recusa todos os avisos reais do sandbox.
- Aceitar o corpo sem assinatura: qualquer um que conheça a URL poderia quitar uma parcela.
- Usar o método antigo (`x-authenticity-token`, SHA-256 de `token-corpo`): o cabeçalho também não veio.
- Confirmar só pela consulta periódica, sem webhook: o Pix demora até 5 minutos para ser confirmado, e o cartão fica sem confirmação.

## Consequences

- Um aviso forjado não muda nada. No máximo provoca uma consulta ao PagBank, com o nosso token.
- Cada aviso custa uma chamada à API. O volume é pequeno: alguns avisos por pagamento.
- A conciliação passa a depender só do estado atual do pedido. Aviso repetido, antigo ou fora de ordem dá no mesmo resultado.
- Se o PagBank passar a assinar os avisos, a consulta continua valendo. A assinatura poderia voltar como filtro barato antes da consulta, mas isso precisa de um ADR novo.
- Ainda falta confirmar o Checkout: o aviso de um Checkout pago precisa trazer o id de um pedido (`ORDE_`) que `GET /orders` aceite.
