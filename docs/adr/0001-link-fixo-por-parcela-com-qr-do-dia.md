# Link fixo por parcela, com o QR Pix gerado no dia do acesso

O e-mail de cada parcela leva a uma página nossa, protegida por token aleatório; ao abri-la, o comprador recebe um QR com o valor do dia, válido até 23:59 (America/Sao_Paulo), e um pedido novo é criado no PagBank só se ainda não houver um para aquele dia. Decidimos assim porque o valor em atraso muda diariamente, não há cancelamento de QR documentado e a validade padrão do PagBank vai até o dia seguinte. O que sai por agendamento é o e-mail com o link, não o pedido no PagBank. A partir da 2ª parcela, ele é enviado 3 dias antes do vencimento (o dia escolhido pelo comprador, que não muda), para que fila ou falha de envio não gere multa por culpa nossa; se não tiver saído até o vencimento, o admin é alertado. A 1ª parcela segue regra própria.

O cartão usa o mesmo link fixo: a página redireciona para um Checkout do PagBank válido (24h) e cria outro quando o anterior vence. Para o sistema é um pagamento só, sem vencimento, multa ou juros nossos. Expirar ou cancelar a venda desliga o link e inativa o Checkout ainda aberto.

## Considered Options

- Agendador gera um QR a cada mudança de valor e envia por e-mail: pode significar um e-mail por dia por parcela em atraso.
- Reenvio manual pelo admin: exige o admin a cada atraso.

## Consequences

- O comprador dá um clique a mais, e a página é pública.
- A documentação não afirma que um QR vencido deixa de ser pagável: **confirmar no sandbox**. O sistema precisa tratar esse pagamento de qualquer forma.
- A API de Pedidos não documenta cobrança avulsa por parcela nem Pix parcelado nativo; o controle das parcelas é todo nosso.
