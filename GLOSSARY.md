# Cobrança e ingressos

Venda de ingressos combinada no WhatsApp e registrada pelo próprio comprador num formulário de compra, com cobrança, entrega e entrada no evento.

## Language

**Venda**:
Compra feita por um comprador num único evento: do pacote, com ou sem ingressos extras, ou só de ingressos extras, ligada a uma venda de pacote ativa do mesmo comprador.
_Avoid_: Pedido, solicitação

**Pacote**:
O que se compra num evento por um preço fixo: o ingresso do comprador mais os brindes. Um evento tem um pacote; um CPF tem no máximo um pacote ativo por evento.
_Avoid_: Kit, combo, ingresso (para o conjunto)

**Brinde**:
Ingresso incluído no pacote além do ingresso do comprador, sem preço próprio. Precisa de titular como qualquer ingresso e conta na capacidade, mas não no limite por comprador.
_Avoid_: Cortesia, ingresso grátis

**Ingresso extra**:
Ingresso comprado por unidade, além do pacote, por quem tem o pacote ativo no evento. É o único que conta no limite por comprador.
_Avoid_: Ingresso avulso, adicional

**Link de extras**:
Link de uso único, gerado pelo admin para o comprador de um pacote ativo ou enviado a ele na liberação do limite de extras, que abre o formulário de compra só de ingressos extras, já preso ao CPF, ao evento e à venda do pacote.
_Avoid_: Link de compra (que é do pacote), link adicional

**Liberação do limite de extras**:
Decisão do admin, na hora ou programada para alguns dias antes do evento, de tirar o limite por comprador de um evento com vagas sobrando. Não volta, e manda um link de extras, válido até o fim das vendas, a cada comprador com pacote ativo e 1º pagamento feito.
_Avoid_: Liberar ingressos, abrir vendas, remover limite (na tela)

**Link de compra**:
Endereço de uso único, gerado pelo admin para um evento e enviado ao comprador pelo WhatsApp, que abre o formulário de compra do pacote. Usado com sucesso, vira uma venda pendente.
_Avoid_: Convite, link de venda, link do formulário (ambíguo com o formulário dos titulares)

**Formulário de compra**:
Página pública em que o comprador informa os próprios dados, se quer ingressos extras e a forma de pagamento. Não confundir com o formulário dos titulares, enviado depois da aprovação.
_Avoid_: Cadastro, pedido

**Comprador**:
Quem faz a venda, paga e recebe os ingressos.
_Avoid_: Cliente (nas conversas sobre a venda)

**Titular**:
Pessoa, identificada por nome e CPF, em nome de quem um ingresso é emitido. Tem no máximo um ingresso ativo por evento.
_Avoid_: Convidado, participante

**Ingresso**:
Direito de uma entrada no evento, em nome de um titular. É emitido no 1º pagamento da venda e entregue em PDF; tem no máximo um válido por titular.
_Avoid_: Bilhete, convite

**QR do ingresso**:
Código do PDF lido na portaria, com um token aleatório e nenhum dado pessoal. Não muda no reenvio; muda na correção do titular e na do e-mail.
_Avoid_: QR (sem qualificar), código do ingresso

**Correção do titular**:
Mudança, pelo admin, do nome ou do CPF de um titular. Invalida o ingresso emitido e emite outro.
_Avoid_: Transferência, troca de titular

**Correção do e-mail**:
Mudança, pelo admin, do e-mail do comprador. Invalida os links e os QRs não usados que já saíram e envia outros para o endereço novo.
_Avoid_: Reenvio (que não invalida o QR)

**Cobrança**:
O conjunto das parcelas de uma venda, criado quando o comprador envia os titulares. No cartão e no Pix à vista, tem uma única parcela.
_Avoid_: Usar para um QR, um Checkout ou o e-mail enviado

**Link de pagamento**:
Endereço fixo de uma parcela, enviado ao comprador, por onde ele chega ao QR ou ao Checkout.
_Avoid_: Link do PagBank

**QR de pagamento**:
Código Pix de validade curta para pagar uma parcela. Não é o QR do ingresso.
_Avoid_: Cobrança, QR (sem qualificar)

**Checkout**:
Página do PagBank, de validade curta, para o pagamento no cartão.
_Avoid_: Cobrança

**Check-in**:
Uso de um ingresso na portaria. Acontece uma única vez por ingresso, a não ser que o admin desfaça.
_Avoid_: Validação, baixa do ingresso

**Portaria**:
Quem faz o check-in na entrada do evento. Só vê o que precisa para liberar ou barrar.
_Avoid_: Admin, recepção

**Parcela**:
Cada fração do valor total da venda, com vencimento próprio.
_Avoid_: Mensalidade, boleto

**Vencimento**:
Último dia para pagar uma parcela sem multa e juros. A partir da 2ª parcela, cai no dia de pagamento escolhido pelo comprador, contado do 1º pagamento (ADR 0006 e 0011); a 1ª parcela (ou o pagamento à vista) não tem vencimento.
_Avoid_: Data da cobrança, data do envio

**Parcela em atraso**:
Parcela não quitada a partir do dia seguinte ao vencimento. Bloqueia a entrada apenas dos ingressos da própria venda.
_Avoid_: Parcela vencida (inclui o próprio dia do vencimento em algumas leituras)

**Inadimplência**:
Situação da venda com pelo menos uma parcela em atraso; termina só quando nenhuma estiver. Passados 90 dias de atraso da parcela em atraso mais antiga ainda aberta, a venda é cancelada sozinha.
_Avoid_: Calote, atraso (para a venda)

**Dia de pagamento**:
Dia do mês escolhido pelo comprador no Pix parcelado, de 5 a 31 (1 a 4 só por um link de compra que os permite). Não muda depois da compra.
_Avoid_: Data de vencimento (que é a data de cada parcela)

**Pagamento**:
Dinheiro recebido pelo PagBank. Um pagamento nem sempre quita uma parcela.
_Avoid_: Baixa

**Cancelamento**:
Encerramento definitivo de uma venda: invalida os ingressos, libera as vagas e para de cobrar. Não implica devolver dinheiro.
_Avoid_: Estorno, expiração (que é outro desfecho)

**Fila de e-mail**:
E-mails à espera de envio pelo Gmail, por prioridade e ordem de chegada. Pausa por limite do Gmail ou falha de autorização, sem perder nenhum e-mail.
_Avoid_: Envio (para o e-mail que ainda não saiu)

**Reenvio**:
E-mail pedido pelo admin: com um link novo, que invalida o anterior ("Reenviar link", "Novo link de pagamento"), ou com os PDFs dos ingressos, com os mesmos QRs ("Reenviar ingressos"). Tem a menor prioridade da fila.
_Avoid_: Nova tentativa (que reenvia o mesmo link, sozinha)

**Expiração**:
Encerramento, só por ação do admin, de uma venda que ainda não teve nenhum pagamento. Libera as vagas.
_Avoid_: Cancelamento

**Rejeição**:
Recusa, pelo admin e com motivo, de uma venda ainda não aprovada. Libera as vagas.
_Avoid_: Cancelamento, expiração

**Reembolso**:
Devolução de dinheiro ao comprador, total ou parcial. É um fato registrado à parte do cancelamento.
_Avoid_: Cancelamento

**Bloqueio de entrada**:
Impedimento de usar os ingressos de uma venda que continua ativa, por parcela em atraso ou por devolução de dinheiro ainda não avaliada pelo admin.
_Avoid_: Cancelamento, invalidação

**Quitar**:
Considerar uma parcela totalmente paga, sem saldo a cobrar.
_Avoid_: Baixar, liquidar

**Perdoar a diferença**:
Decisão do admin de quitar uma parcela com um pagamento que não a quitou sozinho, por atraso ou valor diferente.
_Avoid_: Desconto, abono
