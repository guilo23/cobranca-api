# Pacote único por CPF, com ingressos extras em venda própria

Os eventos são de formatura, e o preço deixa de ser preço × quantidade. Cada evento tem um pacote, com preço fixo, que inclui o ingresso do comprador e alguns brindes, e um ingresso extra com preço por unidade. Cada CPF compra no máximo um pacote ativo por evento. Os extras vêm junto do pacote, no formulário de compra, ou depois, por um link de extras que o admin gera para quem já tem o pacote. A compra posterior vira uma venda própria, ligada à do pacote. O limite por comprador passa a contar só os extras. A capacidade conta todos os ingressos, porque cada um é uma entrada no evento.

A venda guarda uma cópia dos preços da época (pacote, ingressos no pacote, extra) e a quantidade de extras. O total é `pacote + extra × extras`, com pacote igual a 0 na venda de extras. Uma função pura calcula esse total, e uma constraint no banco confere a mesma conta. O pacote único é garantido na transação que trava o evento, como o limite e a capacidade. Um índice único parcial no banco serve de segunda barreira.

Os extras ficam em venda própria porque a venda é imutável depois de enviada: o admin não muda quantidade e o comprador não edita. A cobrança e os vencimentos já existem quando o comprador decide comprar mais. O link de extras segue o motivo do ADR 0009: é de uso único e fica preso ao CPF e à venda do pacote, para não virar um link geral que lota o evento ou revela compras de terceiros. A venda de extras passa pela aprovação manual, como a do pacote: com poucas vagas, a vendedora decide pela ordem dos pedidos. Extras na mesma hora vêm no formulário de compra; depois, o link só é gerado depois do 1º pagamento do pacote, que a partir daí não pode mais expirar. Cancelar o pacote cancela junto os extras ligados a ele, porque extra sem pacote não existe.

## Considered Options

- Manter preço × quantidade com um "kit" calculado na tela: não representa os brindes nem o limite só de extras.
- Acrescentar os extras à venda do pacote: quebra a regra de que a venda não muda depois de criada e obrigaria a refazer a cobrança e os vencimentos.
- Um link de extras geral do evento, em que o comprador digita o CPF: revela quem tem pacote e permite lotar o evento (ADR 0009).
- Vários pacotes por evento: fica para o futuro.

## Consequences

- O CPF com pacote ativo é recusado no formulário de compra. A mensagem confirma que aquele CPF tem pacote no evento, o mesmo nível de exposição já aceito no "este CPF ainda pode comprar N".
- A venda de extras tem cobrança, dia de pagamento e calendário próprios (ADR 0006 e 0011), contados do 1º pagamento dela.
- Uma venda de extras em atraso bloqueia só os próprios ingressos. Cancelada por atraso, ela não cancela o pacote.
- O formulário dos titulares do pacote já traz o comprador como 1º titular; a aprovação manual confere que quem compra é o formando.
- Todo evento oferece extras (limite de extras de pelo menos 1).
