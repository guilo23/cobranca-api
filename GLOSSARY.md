# Cobrança e ingressos

Venda de ingressos combinada no WhatsApp e registrada pelo próprio comprador num formulário de compra, com cobrança, entrega e entrada no evento.

## Language

**Venda**:
Compra de uma quantidade de ingressos de um único evento por um comprador.
_Avoid_: Pedido, solicitação

**Link de compra**:
Endereço de uso único, gerado pelo admin para um evento e enviado ao comprador pelo WhatsApp, que abre o formulário de compra. Usado com sucesso, vira uma venda pendente.
_Avoid_: Convite, link de venda, link do formulário (ambíguo com o formulário dos titulares)

**Formulário de compra**:
Página pública em que o comprador informa os próprios dados, a quantidade e a forma de pagamento. Não confundir com o formulário dos titulares, enviado depois da aprovação.
_Avoid_: Cadastro, pedido

**Comprador**:
Quem faz a venda, paga e recebe os ingressos.
_Avoid_: Cliente (nas conversas sobre a venda)

**Titular**:
Pessoa, identificada por nome e CPF, em nome de quem um ingresso é emitido. Tem no máximo um ingresso ativo por evento.
_Avoid_: Convidado, participante

**Ingresso**:
Direito de uma entrada no evento, em nome de um titular.
_Avoid_: Bilhete, convite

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
Uso de um ingresso na portaria. Acontece uma única vez por ingresso.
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
E-mail pedido pelo admin com um link novo ("Reenviar link", "Novo link de pagamento"). Tem a menor prioridade da fila e invalida o link anterior.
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
