# A fila de e-mail guarda o token até o envio

O banco guarda só o hash dos tokens dos links (formulário e pagamento). A fila de e-mail, porém, precisa do link aberto: o e-mail é escrito na hora do envio, e uma nova tentativa tem de levar exatamente o mesmo link (ADR 0005). Por isso o e-mail na fila guarda o token em texto, e só enquanto está pendente ou em envio: ao ser enviado, cancelado ou dar falha, o token é apagado (a tabela impõe isso). Descartamos montar o texto completo na hora de enfileirar, porque também guardaria o link, e gerar um token novo a cada tentativa, porque invalidaria um e-mail que talvez já tenha chegado.

## Consequences

- Quem lê o banco vê os links dos e-mails ainda na fila, por minutos (ou por horas, com a fila pausada). Depois do envio, só restam os hashes.
- O texto do e-mail é escrito na hora do envio, com os dados da venda daquele momento; o link é o mesmo de quando foi enfileirado.
