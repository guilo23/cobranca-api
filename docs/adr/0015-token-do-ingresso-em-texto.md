# O token do QR do ingresso fica em texto no banco

O QR do ingresso leva só um token aleatório. Guardamos esse token em texto na tabela `ingressos`, ao contrário dos links do formulário e de pagamento, de que só resta o hash (ADR 0010). O PDF é montado de novo a cada envio ou download, com os dados do momento, e precisa levar sempre o mesmo QR: o comprador pode ter impresso ou repassado o PDF anterior, e reenviar não pode invalidar o que ele já entregou aos titulares.

Só a correção do titular e o cancelamento da venda invalidam o QR. A correção emite outro ingresso, com outro token; o antigo fica no banco com o motivo e os dados de antes.

## Considered Options

- Guardar só o hash: todo reenvio trocaria o QR, e um PDF já repassado deixaria de valer sem o titular saber.
- Guardar o PDF pronto: teria o mesmo token dentro, ocuparia espaço e ficaria com data e local antigos.
- Token derivado do id com uma chave secreta: nada a vazar pelo banco, mas trocar a chave invalidaria todos os ingressos.

## Consequences

- Quem lê o banco ou um backup consegue copiar ingressos. O backup é criptografado, e a portaria aceita cada QR uma vez só: uma cópia usada antes barra o titular verdadeiro.
- O PDF baixado no painel é igual ao enviado por e-mail, com os dados atuais do evento.
