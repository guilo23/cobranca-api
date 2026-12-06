# Link da parcela enviado uma semana antes do vencimento

Substitui, no ADR 0001, o prazo de envio: a partir da 2ª parcela, o e-mail com o link de pagamento sai **7 dias** antes do vencimento, e não mais 3. O resto do ADR 0001 continua valendo: o link é fixo, o QR é gerado quando o comprador abre a página, com o valor do dia e validade até 23:59. Escolhemos uma semana para dar mais folga ao comprador e mais tempo para o admin agir se o envio falhar.

## Consequences

- O alerta de "e-mail não saiu até o vencimento" continua igual; só a janela de envio fica maior.
- Quem abre o link antes do vencimento paga o valor nominal, sem encargos.
