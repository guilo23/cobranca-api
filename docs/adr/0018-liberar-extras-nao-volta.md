# Liberar os extras tira o limite de vez e avisa quem já tem o pacote

Perto do evento sobram vagas, e o limite de extras por comprador impede vendê-las a quem já vai. O admin pode liberar os extras de um evento, na hora ou programando para N dias antes: o limite deixa de valer e só a capacidade segura as vendas. Cada comprador com pacote ativo e o 1º pagamento feito, inclusive o inadimplente, recebe por e-mail um link de extras de uso único, que vale até o fim das vendas em vez das 48 horas do ADR 0012. A compra continua passando pela aprovação manual.

A liberação não volta, porque os e-mails já prometeram a compra sem limite. Por isso nada a dispara por acidente: a programada acontece às 9h, só com vagas e com as vendas abertas; se não puder acontecer, é encerrada com um alerta, sem tentar de novo; e se a data do evento mudar de modo que a hora dela já tenha passado, ela é cancelada com um alerta, em vez de liberar na mesma hora.

Tudo acontece numa transação com a linha do evento travada: a liberação manual e a programada simultâneas liberam uma vez, e quem compra ao mesmo tempo vê o limite antigo ou nenhum, nunca um estado intermediário. O evento guarda os dias, e não a hora, para a programação acompanhar a data.

## Considered Options

- Aumentar o limite em vez de tirar: o admin teria de adivinhar um número e repetir a operação.
- Permitir desfazer: os links já enviados passariam a recusar o que o e-mail ofereceu.
- Tentar de novo a programada que não pôde acontecer: uma vaga aberta por um cancelamento dispararia os e-mails dias depois, sem o admin esperar.
- Enviar o link também a quem fizer o 1º pagamento depois da liberação: o admin usa "Link de extras", como antes.

## Consequences

- Sem limite, um só comprador pode ocupar todas as vagas com uma venda pendente até o admin rejeitar. É a aprovação manual que protege.
- O link da liberação acompanha o fim das vendas do evento, se ele mudar; o prazo escrito no e-mail já enviado, não.
- Com os extras liberados, o admin pode gerar link de extras também para o inadimplente, para repor um link perdido ou usado.
- A correção do e-mail do comprador (ADR 0016) revoga o link da liberação ainda não usado e envia outro.
- Os e-mails da liberação têm a menor prioridade da fila: num evento grande podem levar mais de um dia, pelo limite do Gmail, mas não atrasam pagamentos nem ingressos.
