# Dia de pagamento a partir do dia 5 e 15 dias até a 2ª parcela

Complementa o ADR 0006. O comprador escolhe o dia de pagamento entre 5 e 31; os dias 1 a 4 só aparecem num link de compra que o admin gera com "permitir dias 1 a 4", para um caso combinado antes. E a 2ª parcela precisa vencer a pelo menos 15 dias do 1º pagamento: se o dia escolhido no mês seguinte cair antes disso, ela e as demais passam um mês para a frente.

Sem isso, o calendário do ADR 0006 podia dar um prazo de um dia (1º pagamento em 31/01, dia 1, 2ª em 01/02), com o e-mail do link saindo já dentro da semana de antecedência (ADR 0008).

## Considered Options

- Manter o ADR 0006 como está: aceita prazos de poucos dias.
- O admin trocar o dia numa venda já feita: abre uma exceção à regra de que o admin não muda a venda depois de criada.

## Consequences

- O intervalo até a 2ª parcela vai de 15 dias a quase dois meses.
- Vendas antigas com dia 1 a 4 continuam valendo; a regra dos 15 dias vale para todas as vendas que ainda não têm vencimentos.
