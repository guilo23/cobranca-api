# Sistema de cobrança e ingressos (MVP)

Stack: Go + PostgreSQL. Telas com templ + HTMX (sugestão). Valores em centavos (inteiros). Datas em America/Sao_Paulo.

## Fluxo
1. Venda feita no WhatsApp (cliente já escolhe o método) e registrada no Google Sheets
2. Sincronização registra a venda
3. Aprovação manual
4. E-mail com formulário: nome e CPF de cada titular
5. Cobrança: e-mail com um link de pagamento fixo por parcela (ADR 0001). O pedido no PagBank só é criado quando o comprador abre o link.
   - Cartão: o link redireciona para um Checkout (24h; parcelamento escolhido na página); vencido, cria outro.
   - Pix à vista: QR da API de Pedidos com o valor do dia, válido até 23:59; reaproveitado no mesmo dia.
   - Pix parcelado: parcela 1 na hora; as demais, um e-mail com o link 7 dias antes de cada vencimento (ADR 0008).
6. Webhook confirma o pagamento; uma consulta periódica dos pedidos em aberto recupera webhook perdido.
7. Após o 1º pagamento: um PDF por ingresso, em e-mails separados, só para o comprador
8. Portaria faz o check-in pelo QR

## Acesso ao painel
- Usuários criados pelo comando `criar-usuario`, com papel admin ou portaria; não há cadastro pela web.
- Portaria só acessa o leitor de QR e a busca por CPF, que mostra nome do titular, CPF mascarado e se o ingresso está liberado, usado ou bloqueado (sem valores nem dados do comprador).
- Senha de 8 caracteres no mínimo e 72 bytes no máximo. Sessão de 12 horas.
- Não há limite de tentativas de login.

## Eventos e planilha
- Rascunho exige só o nome e pode ter data passada; o que for preenchido precisa ser válido.
- Publicado exige tudo, menos a descrição.
- Preço maior que zero (não há evento gratuito); capacidade de pelo menos 1; limite por comprador entre 1 e a capacidade.
- Início das vendas antes do fim; fim até a data e hora do evento.
- Não publica evento com data passada, nem muda a data de um publicado para o passado. Os outros campos de um evento já realizado podem ser corrigidos.
- Planilha: aceita link ou ID, guarda o ID, única por evento.
- Evento é editado pelo detalhe e pode voltar a rascunho; não há exclusão. Travas com vendas: ver abaixo.
- Evento: nome, descrição, data, local, preço, capacidade, limite por comprador (somado por CPF), início e fim das vendas, planilha, rascunho ou publicado.
- Uma planilha por evento; só eventos publicados sincronizam.
- Colunas: id, nome, cpf, email, telefone, quantidade, valor_total, metodo (pix | cartao), parcelas, dia_pagamento.
- valor_total = preço x quantidade; e-mail obrigatório; CPF validado.
- parcelas: 1 a 12 (Pix). dia_pagamento obrigatório no parcelado (29 a 31: último dia em meses menores).
- Sincronização: gatilho instalável do Apps Script chama endpoint autenticado; reconciliação a cada 5 min.
- Reimportar não duplica. Linha alterada ou apagada após aprovação só gera alerta.

## Regras da sincronização
- Primeira aba; colunas reconhecidas pelo nome, em qualquer ordem; extras ignoradas. Linhas totalmente vazias são puladas.
- `id` é preenchido pelo vendedor; vazio ou repetido torna a linha inválida.
- Todos os campos são obrigatórios, salvo `parcelas` e `dia_pagamento`. No Pix, `parcelas` vazio vale 1 e `dia_pagamento` (1 a 31) é exigido a partir de 2. No cartão, os dois são ignorados.
- `metodo` aceita maiúsculas e "cartão". CPF em célula numérica é completado com zeros até 11 dígitos.
- Mínimo de R$ 1,00 por parcela do Pix, validado na importação.
- A venda guarda o preço unitário da importação e é conferida por ele.
- Venda nova só entra dentro do período de vendas.
- Sem vaga ou acima do limite: a linha fica com erro e é tentada de novo, na ordem da planilha.
- O limite soma as vendas ativas do CPF da linha no evento.
- O cliente (por CPF) fica com os dados mais recentes; cada venda guarda os da própria linha.
- Antes da aprovação: linha alterada atualiza a venda (se ficar inválida, mantém a anterior e mostra o erro); linha apagada cancela.
- Venda cancelada, rejeitada ou expirada cuja linha muda ou reaparece: só alerta; para vender de novo, usar `id` novo.
- Planilha sem nenhuma linha com `id`, havendo vendas, é tratada como falha e nada muda.
- Evento com vendas: preço novo e limite menor valem só para vendas novas; capacidade não fica abaixo do vendido; a planilha não pode ser trocada; voltar a rascunho pausa a sincronização e mantém as vendas.
- Tela de sincronização: por evento, última execução, total importado, erros por linha, alertas e botão "Sincronizar agora".

## Status da venda
pendente -> aguardando_titulares -> aguardando_pagamento -> parcelando -> paga
Saídas: rejeitada, expirada, inadimplente (volta a parcelando quando nenhuma parcela estiver em atraso), cancelada

## Regras
- Vendas ativas contam no limite e na capacidade; rejeitada, expirada ou cancelada libera a vaga.
- Formulário: token aleatório, link de 24h, uso único. A venda NÃO expira sozinha: só o admin expira. Reenviar gera token novo e invalida o anterior.
- Aprovar e rejeitar valem só para venda pendente; a rejeição exige motivo. Evento em rascunho não aprova; o período de vendas não conta na aprovação.
- Expirar vale para venda aguardando titulares ou aguardando o 1º pagamento, com confirmação.
- O CPF do titular fica reservado no evento desde o envio do formulário, enquanto a venda estiver ativa. Em outro evento, o mesmo CPF é aceito.
- Formulário com erro não consome o link. Linha apagada na planilha antes da aprovação continua cancelando a venda.
- Até a Fase 5 (Gmail), as 24h do link contam da geração, e `MOSTRAR_LINKS=true` (só ambiente local) mostra o link no painel e no log.
- A cobrança (parcelas) é criada na Fase 4, inclusive para as vendas que já estiverem aguardando pagamento.
- Cada cobrança guarda a regra de encargos (multa, juros, mês de 30 dias) vigente na criação; uma regra nova vale só para vendas novas. O valor de uma parcela num dia é calculado num único lugar (`internal/encargos`).
- Fase 4 gera o link só da 1ª parcela; as demais ganham link na Fase 6. Até o Gmail, com `MOSTRAR_LINKS=true`, o link de pagamento aparece na página "Titulares recebidos" e no log; o admin pode gerar um link novo (invalida o anterior).
- Sem `PAGBANK_TOKEN`, a página de pagamento mostra "pagamento indisponível". Sem `URL_PUBLICA`, não há webhook e só a consulta periódica confirma pagamentos (o cartão depende do webhook: a consulta do Checkout não documenta os pedidos).
- Estorno ou `CANCELED` visto no pedido, sem registro do admin, bloqueia a entrada e alerta; "Liberar entrada" no painel desfaz o bloqueio.
- Pedido Pix: `customer.tax_id` é obrigatório; vai o CPF do comprador.
- Cobrança = conjunto das parcelas de uma venda, criada quando o comprador envia os titulares. Vocabulário em `GLOSSARY.md`.
- Centavos restantes na 1ª parcela. Mínimo por QR de R$ 1,00 (confirmar no sandbox).
- A 1ª parcela (ou o pagamento à vista, e o cartão) não tem vencimento, multa nem juros; sem pagamento, o admin expira a venda.
- A 2ª parcela vence no dia escolhido do mês seguinte ao do 1º pagamento; as demais, nos meses seguintes (ADR 0006).
- Parcelas podem vencer depois do evento (ADR 0007). Não há pagamento antecipado.
- Em atraso a partir do dia seguinte ao vencimento, sem tolerância. Multa de 2% (uma vez) + juros simples de 1% ao mês (mês de 30 dias), proporcionais aos dias, arredondando ao centavo. O link mostra sempre o QR com o valor do dia.
- Casos de teste (parcela de R$ 100): 1 dia = 102,03; 30 = 103,00; 60 = 104,00; 90 = 105,00.
- O valor é conferido pela data do pagamento informada pelo PagBank. QR pago depois da validade, parcela já quitada ou venda cancelada: registra o pagamento, não quita e gera alerta (ADR 0002).
- Inadimplente: venda com pelo menos uma parcela em atraso; volta a parcelando só quando nenhuma estiver em atraso.
- Cancelamento automático após 3 meses de inadimplência, contados da parcela em atraso mais antiga ainda aberta.
- Cancelamento manual pelo admin, com motivo, em qualquer venda ativa: invalida ingressos e links, libera vagas, inativa Checkout aberto (ADR 0003).
- Reembolso: o negócio não quer devolver. PENDENTE de validação jurídica (CDC arts. 49 e 53). Feito no painel do PagBank e só registrado no sistema (valor, data, motivo).
- Chargeback ou estorno avisado pelo PagBank e não registrado: bloqueia a entrada e alerta; o admin cancela ou libera (ADR 0004).
- Correção pelo admin: e-mail do comprador (invalida links enviados e reenvia) e nome/CPF do titular (invalida o QR e reenvia o PDF); ingresso usado não muda. A planilha continua só gerando alerta.
- Webhooks idempotentes e com origem verificada (assinatura `x-payload-signature`).

## E-mail
- Fila com prioridade: links de parcela, formulários, ingressos, reenvios; ordem de chegada dentro de cada grupo.
- Limite do Gmail (cerca de 500/dia) ou 429: pausa até a hora indicada e alerta. Falha de autorização também alerta.
- Resultado desconhecido é reenviado com o mesmo link e o mesmo QR (ADR 0005).
- As 24h do link do formulário contam do envio efetivo.
- Parcela cujo e-mail não saiu até o vencimento gera alerta.

## Ingressos e portaria
- PDF com evento, data, local, titular, CPF mascarado e QR (apenas token aleatório).
- Somente online; uso único; cancelamento invalida o QR.
- Bloqueia só os ingressos da venda com parcela em atraso ou com devolução avisada pelo PagBank ainda não liberada.
- Um ingresso ativo por CPF de titular no evento (formulário e correção); venda cancelada ou expirada libera o CPF. A mensagem de recusa não revela quem usa o CPF.
- Mudança de data ou local com ingressos emitidos: alerta com o número de PDFs desatualizados e ação "Reenviar ingressos" (QRs não mudam). Cancelar o evento inteiro fica fora do MVP.

## Telas
Painel: login, visão geral, eventos (lista, novo, detalhe, "Reenviar ingressos"), aprovações, cobranças (lista, detalhe, formulários pendentes com "Reenviar link" e "Expirar venda" com confirmação, aguardando 1º pagamento com "Expirar venda", "Cancelar venda" com motivo, "Registrar reembolso", "Liberar entrada", correção de e-mail e titulares), inadimplentes, sincronização, alertas (incluindo cota e autorização do Gmail).
Comprador: formulário dos titulares, página do link de pagamento. Portaria: leitor de QR, busca por CPF.
Visual: menu lateral escuro, azul de destaque (#0a5fe0), fundo claro, cartões brancos.

## Tabelas
usuarios, eventos, clientes, vendas, titulares, cobrancas, parcelas, pagamentos, reembolsos, ingressos, webhooks_recebidos, envios, sincronizacoes, erros_de_linha, alertas

## Pendências externas
- [ ] Conta PagBank, chave Pix e token de sandbox
- [ ] Sandbox: QR vencido ainda pode ser pago (a doc diz que a cobrança Pix não paga é cancelada na validade)? Mínimo por QR? Nome do cabeçalho de idempotência (não documentado)?
- [ ] Sandbox: o pedido criado pelo Checkout traz o `reference_id` do Checkout? Formato do aviso de `CHARGEBACK` (não documentado). Endpoint da chave pública (`/public-keys/webhook` ou `?type=webhook`) e codificação da assinatura (DER?).
- [ ] Cartão: máximo de parcelas no Checkout e quem paga os juros (`INSTALLMENTS_LIMIT`, `INTEREST_FREE_INSTALLMENTS`). Enquanto isso, vale a configuração da conta PagBank.
- [ ] PagBank: habilitar a notificação `CHARGEBACK`
- [ ] Gmail dedicado; Gmail API (escopo gmail.send; modo "Teste" expira o acesso em 7 dias: publicar em "Em produção")
- [ ] Jurídico: política de reembolso e contrato com multa por inadimplência recorrente (CDC arts. 49, 52 e 53)
- [ ] Sheets API com conta de serviço
- [ ] Domínio com HTTPS

## Fases e testes
Só avançar com `go test ./...` e `go test -race ./...` passando. PostgreSQL real em contêiner; APIs externas atrás de interfaces com falsos. Segredos só em variáveis de ambiente.

- [x] 1. Base, migrations, login e cadastro de eventos. Testes: banco vazio sobe; validações do evento; acesso sem login recusado.
- [x] 2. Sheets. Testes: não duplica; linhas inválidas com motivo; limite e capacidade com concorrência.
- [x] 3. Aprovação e formulário. Testes: aprovação dupla gera um efeito; aprovação concorrente com a sincronização não perde a venda; token expirado ou usado recusado; venda não expira sozinha; CPF de titular repetido (inclusive em formulários simultâneos) recusado.
- [x] 4. PagBank e webhooks. Testes: soma das parcelas = total; timeout pode deixar pedido órfão no PagBank, mas não duplica a parcela; mesmo QR reaproveitado no dia; webhook repetido ou fora de ordem; webhook perdido recuperado pela consulta; QR vencido pago não quita e gera alerta; chargeback bloqueia.
- [ ] 5. Gmail com fila. Testes: falha confirmada ou agendador repetido não duplica (resultado desconhecido pode duplicar); erro 429 mantém na fila; prioridade respeitada; falha de autorização alerta.
- [ ] 6. Parcelas, atraso e cancelamento. Testes: agendador duas vezes não duplica; calendário a partir do 1º pagamento; meses curtos; e-mail 7 dias antes; casos de multa e juros; inadimplência só termina sem parcela em atraso; cancelamento aos 3 meses; cancelamento manual.
- [ ] 7. PDF dos ingressos. Testes: um por ingresso; QR sem dados pessoais; reenvio; correção do titular invalida o QR antigo.
- [ ] 8. Portaria. Testes: perfil de portaria sem acesso ao painel; segundo uso e check-ins simultâneos recusados; atraso bloqueia só a própria venda, pagamento libera.
- [ ] 9. Visão geral, inadimplentes e reembolsos. Validação manual no sandbox e em celular real.

## Futuro
WhatsApp automático. Pagamento antecipado de parcelas. Cancelamento do evento inteiro. Contrato com multa por inadimplência recorrente.
