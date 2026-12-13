# O QR criado na última hora do dia vale até o fim do dia seguinte

Substitui, no ADR 0001, a validade do QR Pix só neste caso. Um QR vale até 23:59 do dia em que foi criado, e o PagBank cancela a cobrança na validade: quem abrisse o link às 23:59:52 teria sete segundos para pagar. Por isso, o QR criado a menos de 1 hora da meia-noite vale até 23:59 do dia seguinte. Se já houver um QR do próprio dia, a página troca por um estendido nessa última hora.

O QR estendido mantém o valor do momento em que foi criado, sem multa nem juros pelo dia a mais. Reaberta no dia seguinte, a página mostra o mesmo QR e o mesmo valor, até a última hora desse dia.

O cancelamento automático, no 91º dia de atraso, espera vencer um QR ainda válido da venda. No 91º dia, o link mostra só o QR já criado e não gera outro; assim a espera acaba, no máximo, no fim desse dia.

## Considered Options

- Manter 23:59 sempre: regra mais simples, mas o QR da última hora pode vencer antes de o comprador pagar.
- Cobrar no QR estendido o valor do dia seguinte: cobraria um encargo ainda não devido de quem paga na hora.
- Mostrar no dia seguinte um QR novo com o valor atualizado: deixaria dois QRs válidos, com valores diferentes, para a mesma parcela.

## Consequences

- Quem abre o link na última hora do vencimento pode pagar no dia seguinte sem multa. A parcela conta em atraso nesse dia mesmo assim, até o pagamento.
- Na última hora, o QR comum e o estendido da mesma parcela podem valer juntos até 23:59. Pagos os dois, o segundo é registrado, não quita e gera alerta.
- A venda pode ser cancelada algumas horas depois do 91º dia, em vez de no começo dele.
