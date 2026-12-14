# Corrigir o e-mail do comprador troca os QRs não usados

Um e-mail errado pode ter entregado a outra pessoa os links e os PDFs dos ingressos. Por isso, corrigir o e-mail do comprador invalida os links do formulário e de pagamento já enviados e os ingressos ainda não usados, e envia tudo de novo para o endereço novo, com QRs novos. Completa o ADR 0015, em que só a correção do titular e o cancelamento trocavam o QR. A correção alcança as vendas ativas do mesmo pacote, que usam o mesmo endereço, e o cadastro do cliente; vendas de outros eventos não mudam.

## Considered Options

- Só reenviar, com os mesmos QRs: quem recebeu o PDF por engano poderia entrar antes do titular verdadeiro.
- Perguntar a cada correção se troca os QRs: mais uma decisão para o admin, e o erro de não trocar só aparece na portaria.

## Consequences

Um PDF que o comprador já tinha repassado aos titulares deixa de valer, mesmo que a correção seja só uma troca de endereço. A tela avisa antes de confirmar.
