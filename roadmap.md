# Sistema de cobrança e ingressos (MVP)

Stack: Go + PostgreSQL. Telas com templ + HTMX (sugestão). Valores em centavos (inteiros). Datas em America/Sao_Paulo.

## Fluxo
1. Venda combinada no WhatsApp. O admin gera no painel um link de compra do evento e o envia ao comprador pelo WhatsApp (manual por enquanto). ADR 0009.
2. O comprador preenche o formulário de compra: o pacote do evento, com ou sem ingressos extras (ADR 0012). A checagem automática (pacote único por CPF, limite de extras, capacidade, período) cria a venda pendente ou recusa com o motivo.
3. Aprovação manual: a vendedora confere se o comprador pode comprar (ex.: se estuda na escola do evento).
4. E-mail com formulário: nome e CPF de cada titular
5. Cobrança: e-mail com um link de pagamento fixo por parcela (ADR 0001). O pedido no PagBank só é criado quando o comprador abre o link.
   - Cartão: o link redireciona para um Checkout (24h; parcelamento escolhido na página); vencido, cria outro.
   - Pix à vista: QR da API de Pedidos com o valor do dia, válido até 23:59; reaproveitado no mesmo dia. Criado na última hora do dia, vale até 23:59 do dia seguinte, com o mesmo valor (ADR 0014).
   - Pix parcelado: parcela 1 na hora; as demais, um e-mail com o link 7 dias antes de cada vencimento (ADR 0008).
6. Webhook confirma o pagamento; uma consulta periódica dos pedidos em aberto recupera webhook perdido.
7. Após o 1º pagamento: um PDF por ingresso, em e-mails separados, só para o comprador
8. Portaria faz o check-in pelo QR

Extras depois do pacote: quem tem o pacote com o 1º pagamento feito recebe do admin um link de extras; a venda de extras é própria, ligada à do pacote, e segue do passo 3 em diante (com aprovação manual).

## Acesso ao painel
- Usuários criados pelo comando `criar-usuario`, com papel admin ou portaria; não há cadastro pela web. `trocar-senha` e `desativar-usuario` (com `-reativar`) encerram as sessões abertas. O papel é conferido a cada acesso.
- Portaria só acessa o leitor de QR e a busca por CPF, que mostra nome do titular, CPF mascarado e se o ingresso está liberado, usado ou bloqueado (sem valores, motivo do bloqueio nem dados do comprador). O resto do painel responde 403. O admin também usa a portaria.
- Senha de 8 caracteres no mínimo e 72 bytes no máximo. Sessão de 12 horas.
- Limite de 10 senhas erradas em 15 minutos por IP; acima disso, o login recusa até a senha certa. Login certo não conta. Não há limite por e-mail: qualquer um poderia trancar a conta do admin.

## Eventos
- Rascunho exige só o nome e pode ter data passada; o que for preenchido precisa ser válido.
- Publicado exige tudo, menos a descrição.
- Um único pacote por evento (vários pacotes: Futuro): preço do pacote maior que zero (não há evento gratuito) e ingressos no pacote de pelo menos 1, contando o do comprador (os demais são brindes). Preço do ingresso extra maior que zero.
- Todo evento oferece extras. Capacidade maior que os ingressos do pacote; limite de extras por comprador entre 1 e a capacidade menos os ingressos do pacote.
- Início das vendas antes do fim; fim até a data e hora do evento.
- Não publica evento com data passada, nem muda a data de um publicado para o passado. Os outros campos de um evento já realizado podem ser corrigidos.
- Evento é editado pelo detalhe e pode voltar a rascunho; não há exclusão. Travas com vendas: ver abaixo.
- Evento: nome, descrição, data, local, preço do pacote, ingressos no pacote, preço do extra, capacidade, limite de extras por comprador (somado por CPF), início e fim das vendas, rascunho ou publicado.
- Evento com vendas: preços novos, ingressos no pacote diferentes e limite menor valem só para vendas novas; capacidade não fica abaixo do vendido; voltar a rascunho mantém as vendas e faz os links de compra recusarem envios até a nova publicação.

## Link de compra (ADR 0009)
- Gerado pelo admin no detalhe de um evento publicado, com um apelido interno opcional (ex.: nome do contato no WhatsApp), sem dados do comprador. Identificado por um UUID aleatório, guardado em texto para o admin poder copiar de novo (só abre o formulário de compra).
- Um link gera no máximo uma venda: usado com sucesso, não aceita outro envio.
- Expira 48 horas depois de gerado; o admin pode revogar e gerar outro.
- Link desconhecido, usado, expirado, revogado, de evento em rascunho ou fora do período de vendas: o formulário não abre, com mensagem genérica.

## Formulário de compra
- O formulário mostra o pacote do evento: preço e o que inclui (o ingresso do comprador e os brindes).
- Campos: nome, CPF, e-mail, telefone e forma de pagamento, todos obrigatórios. A caixa "Quero ingressos extras" revela a quantidade de extras (de 1 até o limite), só com CSS; desmarcada, a venda é só do pacote.
- Forma de pagamento com três opções prontas: **cartão**, **Pix à vista** e **Pix parcelado**. Só no Pix parcelado aparecem, também obrigatórios, o número de parcelas (2 a 12) e o dia de pagamento (5 a 31; 29 a 31: último dia em meses menores). Os dias 1 a 4 só aparecem no link de compra gerado com "permitir dias 1 a 4" (ADR 0011). Os campos aparecem e somem só com CSS, sem depender de JavaScript; o servidor ignora parcelas e dia nas outras opções.
- O comprador não digita valor: o formulário mostra os preços e calcula, enquanto ele preenche, o total (pacote + extra x extras; na venda de extras, pacote = 0) e, no Pix parcelado, o valor de cada parcela (centavos restantes na 1ª). O cálculo na tela é só informativo (script em `/static`, permitido pela CSP); o servidor recalcula ao salvar. Mínimo de R$ 1,00 por parcela.
- No cartão, o número de parcelas é escolhido no Checkout, depois da aprovação e dos titulares.
- Checagem e criação na mesma transação, com o evento travado antes (`evento.Bloquear`):
  - período de vendas;
  - pacote: um por CPF no evento, entre as vendas ativas (rejeitadas, expiradas e canceladas liberam o CPF). CPF com pacote ativo: recusa e orienta a falar com quem enviou o link;
  - limite de extras: soma dos extras de todas as vendas ativas do CPF no evento (de pacote e de extras) mais os pedidos. Os ingressos do pacote não contam. Acima do limite, recusa e informa só quantos extras o CPF ainda pode comprar (0 incluído);
  - capacidade: conta todos os ingressos das vendas ativas (do comprador, brindes e extras); informa quantas vagas restam.
- Recusa não cria venda e não gasta o link: o comprador corrige e envia de novo enquanto o link valer. O link guarda só a última recusa (motivo e hora), visível na lista de links.
- Limite de 10 envios por hora por IP e por link.
- A venda criada fica pendente e guarda uma cópia da época: preço do pacote, ingressos no pacote, preço do extra e quantidade de extras. A quantidade de ingressos da venda (ingressos do pacote + extras) define os titulares e os PDFs. O cliente (por CPF) fica com os dados mais recentes; cada venda guarda os do próprio envio.
- Depois de enviada, o comprador não edita a venda: a vendedora rejeita com motivo e gera um link novo.
- Proteção: validação no servidor, CSRF por `http.CrossOriginProtection`, a mesma CSP e o limite de envios. Nenhuma mensagem revela dados de outras vendas.
- Vendas importadas da planilha antes da troca continuam valendo, sem link de compra de origem.

## Link de extras (ADR 0012)
- Extras na mesma hora do pacote: pela caixa do formulário de compra. Depois, só pelo link de extras.
- Gerado pelo admin na lista de vendas ("Link de extras", ao lado do comprador), só para uma venda de pacote ativa com o 1º pagamento feito (parcelando ou paga; inadimplente, só com os extras do evento liberados). Fica preso ao CPF do comprador, ao evento e à venda do pacote.
- Mesmas regras do link de compra: UUID em texto, uso único, 48 horas, revogável; o admin pode marcar "permitir dias 1 a 4".
- O formulário mostra o evento, o preço do extra e o primeiro nome do comprador, e pede só a quantidade de extras (pelo menos 1) e a forma de pagamento (parcelas e dia escolhidos de novo). E-mail e telefone vêm do cliente.
- Recusa a quantidade acima do limite, informando quantos extras ainda cabem, e acima das vagas. Pacote que deixou de estar ativo, ou link desconhecido, usado, expirado, revogado, de evento em rascunho ou fora do período: o formulário não abre, com mensagem genérica.
- A venda de extras nasce pendente e passa pela aprovação manual, como a do pacote: a vendedora confere as vagas e a ordem dos pedidos.

## Liberação do limite de extras (ADR 0018)
- Para vender as vagas que sobram perto do evento, o admin tira o limite de extras por comprador de um evento publicado: cada CPF passa a comprar quantos extras quiser, até acabarem as vagas. A capacidade continua valendo.
- No detalhe do evento, com vagas sobrando e as vendas abertas: "Liberar extras" na hora, ou programar a liberação para N dias antes do evento, às 9h (acompanha a data se ela mudar). A programação pode ser alterada ou cancelada até acontecer. Se a data nova deixar a hora dela no passado, a programação é cancelada e gera alerta, sem liberar.
- Não volta: liberado, o evento fica sem limite de extras até o fim das vendas; o campo do limite deixa de valer e a tela diz desde quando está liberado.
- Ao liberar, cada comprador com pacote ativo e 1º pagamento feito (parcelando, paga ou inadimplente) recebe por e-mail um link de extras novo, válido até o fim das vendas (acompanha, se ele mudar) e de uso único. Quem fizer o 1º pagamento depois não recebe sozinho: o admin usa "Link de extras", que no evento liberado vale também para inadimplente. Links enfileirados na mesma transação que libera, depois de travar o evento.
- Programada: o agendador libera na hora marcada; se o evento estiver sem vagas, fora do período de vendas ou em rascunho, não libera nem manda e-mail, avisa o admin em Alertas e não tenta de novo. Rodar de novo não libera duas vezes nem duplica e-mails.
- A venda de extras segue igual: nasce pendente e passa pela aprovação manual.

## Status da venda
pendente -> aguardando_titulares -> aguardando_pagamento -> parcelando -> paga
Saídas: rejeitada, expirada, inadimplente (volta a parcelando quando nenhuma parcela estiver em atraso), cancelada

## Regras
- Vendas ativas contam no pacote por CPF, no limite de extras e na capacidade; rejeitada, expirada ou cancelada libera a vaga e o CPF.
- Venda é de pacote (com ou sem extras) ou só de extras, ligada à venda do pacote. Valor total = preço do pacote + preço do extra x extras, com pacote = 0 na venda de extras; calculado numa única função e conferido por constraint no banco.
- Cancelar a venda do pacote, manual ou automático, cancela junto as vendas de extras ativas ligadas a ela, cada uma com o próprio e-mail de cancelamento. A venda de extras pode ser cancelada sozinha.
- No formulário dos titulares da venda do pacote, o 1º titular é o comprador (nome e CPF da venda, sem edição); a aprovação manual confere que quem compra é o formando.
- Formulário dos titulares: token aleatório, link de 24h, uso único. A venda NÃO expira sozinha: só o admin expira. Reenviar gera token novo e invalida o anterior.
- Aprovar e rejeitar valem só para venda pendente; a rejeição exige motivo. Evento em rascunho não aprova; o período de vendas não conta na aprovação.
- Expirar vale para venda aguardando titulares ou aguardando o 1º pagamento, com confirmação.
- O CPF do titular fica reservado no evento desde o envio do formulário, enquanto a venda estiver ativa. Em outro evento, o mesmo CPF é aceito.
- Formulário dos titulares com erro não consome o link.
- As 24h do link do formulário contam do envio efetivo do e-mail; antes disso o link não abre. `MOSTRAR_LINKS=true` (só ambiente local) mostra os links no painel e, sem Gmail configurado, faz os e-mails "saírem" só no log.
- A cobrança (parcelas) é criada na Fase 4, inclusive para as vendas que já estiverem aguardando pagamento.
- Cada cobrança guarda a regra de encargos (multa, juros, mês de 30 dias) vigente na criação; uma regra nova vale só para vendas novas. O valor de uma parcela num dia é calculado num único lugar (`internal/encargos`).
- Fase 4 gera o link só da 1ª parcela; as demais ganham link na Fase 6. Com `MOSTRAR_LINKS=true`, o link de pagamento também aparece na página "Titulares recebidos" e no log; o admin pode gerar um link novo (invalida o anterior).
- Sem `PAGBANK_TOKEN`, a página de pagamento mostra "pagamento indisponível". Sem `URL_PUBLICA`, não há webhook e só a consulta periódica confirma pagamentos (o cartão depende do webhook: a consulta do Checkout não documenta os pedidos).
- Estorno ou `CANCELED` visto no pedido, sem registro do admin, bloqueia a entrada e alerta; "Liberar entrada" no painel desfaz o bloqueio.
- Pedido Pix: `customer.tax_id` é obrigatório; vai o CPF do comprador.
- Cobrança = conjunto das parcelas de uma venda, criada quando o comprador envia os titulares. Vocabulário em `GLOSSARY.md`.
- Centavos restantes na 1ª parcela. Mínimo por QR de R$ 1,00 (confirmar no sandbox).
- A 1ª parcela (ou o pagamento à vista, e o cartão) não tem vencimento, multa nem juros; sem pagamento, o admin expira a venda.
- A 2ª parcela vence no dia escolhido do mês seguinte ao do 1º pagamento; as demais, nos meses seguintes (ADR 0006). Se a 2ª cair a menos de 15 dias do 1º pagamento, ela e as demais passam um mês para a frente (ADR 0011). Os vencimentos são gravados quando a 1ª parcela é quitada, pela data do pagamento.
- Parcelas podem vencer depois do evento (ADR 0007). Não há pagamento antecipado.
- Em atraso a partir do dia seguinte ao vencimento, sem tolerância. Multa de 2% (uma vez) + juros simples de 1% ao mês (mês de 30 dias), proporcionais aos dias, arredondando sempre para cima ao centavo (qualquer fração de centavo sobe). O link mostra sempre o QR com o valor do dia.
- Casos de teste (parcela de R$ 100): 1 dia = 102,04; 30 = 103,00; 60 = 104,00; 90 = 105,00.
- O valor é conferido pela data do pagamento informada pelo PagBank. QR pago depois da validade, parcela já quitada ou venda cancelada: registra o pagamento, não quita e gera alerta (ADR 0002).
- Inadimplente: venda com pelo menos uma parcela em atraso; volta a parcelando só quando nenhuma estiver em atraso.
- Cancelamento automático depois de 90 dias de atraso da parcela em atraso mais antiga ainda aberta (no 91º dia; até o 90º o link ainda cobra). Antes de cancelar, o sistema consulta no PagBank os pedidos em aberto da venda, para não perder um pagamento cujo aviso não chegou; sem resposta do PagBank, tenta de novo na próxima hora. Se houver um QR ainda válido, criado na última hora do 90º dia, espera ele vencer; no 91º dia o link não gera QR novo (ADR 0014).
- Cancelamento manual pelo admin, com motivo e confirmação, em qualquer venda ativa (pendente, aguardando titulares, aguardando pagamento, parcelando, inadimplente ou paga): invalida ingressos e links, tira os e-mails da fila, libera vagas, inativa Checkout aberto (ADR 0003). Manual ou automático, o comprador recebe um e-mail de cancelamento, sem o motivo (PENDENTE: confirmar com o cliente).
- Reembolso: o negócio não quer devolver. PENDENTE de validação jurídica (CDC arts. 49 e 53). Feito no painel do PagBank e só registrado no sistema (valor, data, motivo), ligado a um pagamento, parcial ou total, até o valor pago. O registro não cancela a venda, vale também para venda encerrada e não é apagado.
- Chargeback ou estorno avisado pelo PagBank e não registrado: bloqueia a entrada e alerta; o admin cancela ou libera (ADR 0004). Reembolso registrado antes do aviso não bloqueia nem alerta, até o valor registrado; registrado depois, a entrada continua bloqueada até "Liberar entrada".
- Pagamento que não quitou (ADR 0002): "Quitar perdoando a diferença", com confirmação, só com a parcela aberta, a venda cobrável e o pagamento não devolvido. Quita na data do pagamento, com os mesmos efeitos de um pagamento normal.
- "Novo link de pagamento" vale para qualquer parcela aberta que já tenha link; o anterior deixa de valer.
- Correção do e-mail do comprador, pelo admin, em venda ativa: vale para a venda, as outras vendas ativas do mesmo pacote (pacote e extras) e o cadastro do cliente; outros eventos não mudam. Invalida os links do formulário, de pagamento e da liberação dos extras já enviados e os QRs não usados, e envia tudo de novo para o endereço novo (ADR 0016).
- Correção pelo admin do nome/CPF do titular (invalida o QR e reenvia o PDF); ingresso usado não muda. O admin não cria vendas nem muda quantidade, forma de pagamento ou parcelas, e não ignora o limite.
- Webhooks idempotentes. O aviso não é assinado no sandbox: vale só como aviso, e o pedido citado é consultado na API do PagBank, que é a fonte do estado (ADR 0013).
- A chamada que cria o pedido no PagBank continua mesmo se o comprador fechar a página, e o resultado é gravado. Assim o QR criado é reaproveitado, em vez de virar pedido órfão.

## E-mail
- Envio pela Gmail API (escopo gmail.send) com a conta dedicada; o refresh token é gerado pelo comando `autorizar-gmail`. HTML com versão em texto; remetente com o nome de `GMAIL_NOME_REMETENTE`.
- Fila com prioridade: links de parcela, formulários, ingressos, reenvios, liberação dos extras; ordem de chegada dentro de cada grupo. Reenvio é o que o admin pede ("Reenviar link", "Novo link de pagamento").
- O e-mail é enfileirado na mesma transação que gera o link. Link novo (reenvio) cancela o e-mail anterior ainda na fila; venda expirada tira os seus da fila. Se o anterior já estava em envio e falhar, não é tentado de novo.
- O e-mail guarda o token só até o envio (ou até falhar ou ser cancelado), para o reenvio levar o mesmo link (ADR 0010).
- Limite do Gmail (cerca de 500/dia) ou 429: pausa a fila até a hora indicada (sem hora, 1 hora), mantém o e-mail na fila e alerta.
- Falha de autorização: pausa a fila, alerta e tenta de novo sozinha a cada hora. O alerta não se repete enquanto o motivo for o mesmo; um envio certo encerra a pausa. Reiniciar a aplicação (necessário para trocar o token) também encerra a pausa por autorização; a de cota continua.
- Endereço recusado pelo Gmail: o e-mail falha e alerta na venda. Falha temporária: tenta de novo em 1, 2, 4… minutos (até 1 hora); na 10ª falha seguida, desiste e alerta.
- Resultado desconhecido é reenviado com o mesmo link e o mesmo QR (ADR 0005). Envio interrompido (processo caiu) volta para a fila depois de 5 minutos.
- As 24h do link do formulário contam do envio efetivo.
- A partir da 2ª parcela, o link é gerado e o e-mail enfileirado 7 dias antes do vencimento (ADR 0008), ou na hora, se já estiver mais perto. Parcela cujo e-mail não saiu até o vencimento gera alerta (uma vez).
- O e-mail de cancelamento entra na fila com a prioridade dos reenvios.

## Ingressos e portaria
- PDF com evento, data, local, titular, CPF mascarado (`***.456.789-**`) e QR (apenas token aleatório). Montado na hora do envio ou do download, com os dados atuais; o QR é sempre o mesmo (ADR 0015), até a correção do titular ou do e-mail do comprador (ADR 0016).
- Emitido na quitação da 1ª parcela da própria venda, um e-mail por ingresso; a venda de extras emite os dela. Inadimplência ou entrada bloqueada não impedem a emissão nem o envio: o bloqueio é na portaria. O agendador de hora em hora emite os que faltarem.
- "Ingressos" na lista de vendas: situação de cada ingresso, "Baixar PDF" (só admin), "Reenviar ingressos" (mesmos QRs) e "Corrigir" o titular. Ingresso usado não é reenviado nem corrigido.
- Correção do titular: nome ou CPF, com as mesmas validações do formulário. Invalida o QR antigo, guarda os dados de antes e envia um PDF novo. Do 1º titular do pacote (o comprador) só o nome muda; com o CPF errado, cancela e vende de novo. Antes do 1º pagamento, só corrige os dados.
- Somente online; uso único; cancelamento invalida o QR.
- Check-in em dois passos: ler o QR (ou buscar o CPF) só consulta; "Confirmar entrada" registra hora, quem registrou e se foi por QR ou CPF. A busca por CPF serve para quem está sem o QR, com o documento na mão.
- A portaria escolhe o evento (com um só, abre direto); ingresso de outro evento é recusado. Registra entradas de 12 horas antes a 24 horas depois do início do evento; fora disso, só consulta.
- Desfazer o check-in: só o admin, em "Ingressos", com motivo. O mesmo QR volta a valer, e o check-in desfeito fica registrado.
- Sem internet não há check-in: no evento, o admin baixa a "Lista da portaria (PDF)", com nome, CPF mascarado, bloqueios e um quadrado para marcar. As entradas marcadas no papel não voltam sozinhas para o sistema.
- O bloqueio é calculado na hora da leitura, sem esperar o agendador. Bloqueia só os ingressos da venda com parcela em atraso ou com devolução avisada pelo PagBank ainda não liberada.
- Um ingresso ativo por CPF de titular no evento (formulário e correção); venda cancelada ou expirada libera o CPF. A mensagem de recusa não revela quem usa o CPF.
- Mudança de data ou local com ingressos emitidos: alerta com o número de PDFs desatualizados e ação "Reenviar ingressos" na página do evento, que reenvia só os desatualizados (QRs não mudam). Cancelar o evento inteiro fica fora do MVP.

## Telas
Painel: login, visão geral, eventos (lista, novo com pacote e extra, detalhe com resumo de ocupação, "Reenviar ingressos"), vendas (lista com filtros e detalhe), aprovações, cobranças (lista, detalhe, formulários pendentes com "Reenviar link" e "Expirar venda" com confirmação, aguardando 1º pagamento com "Expirar venda", "Cancelar venda" com motivo, "Registrar reembolso", "Liberar entrada", correção de e-mail e titulares), inadimplentes, alertas (incluindo cota e autorização do Gmail).
- Detalhe do evento: dados do evento só para leitura, status (publicar ou voltar para rascunho) e botões "Novo link de compra" (só publicado), "Histórico de links", "Editar evento" e, quando é possível, "Liberar extras" (na hora ou programar, com quantas vagas sobram e quantos e-mails saem), cada um numa página própria. Abaixo, o resumo do evento, com gráficos do Chart.js; sem script, uma barra desenhada no servidor e os mesmos números (ADR 0017).
- Novo link de compra: gerar com apelido e, opcionalmente, "permitir dias 1 a 4"; o link gerado aparece na mesma página, pronto para copiar.
- Histórico de links: links de compra e de extras com situação (aberto, usado com a venda, expirado, revogado) e a última recusa; copiar e revogar os abertos.
- Vendas: todas as vendas, com filtros por evento, status e método e busca por nome, CPF ou e-mail; colunas comprador, tipo (pacote ou extras), ingressos, total, método, status, pago e em aberto; botão "Link de extras" ao lado do comprador com pacote ativo e 1º pagamento feito; exporta CSV do que estiver filtrado. Substitui a planilha como visão geral.
- Visão geral: página inicial do admin, com o que espera uma ação (aprovações, vendas sem titulares, sem o 1º pagamento, inadimplentes e com entrada bloqueada), os próximos eventos com ocupação e valores (gráficos comparando os eventos e a lista com os números), e os alertas em aberto.
- Detalhe da venda: comprador, titulares e ingressos, check-ins desfeitos com o motivo, parcelas (vencimento, valor, situação), pagamentos (com os juros do cartão à parte), vendas de extras do pacote, e-mails, alertas e as ações da venda num só lugar. Mostra só as ações que valem no status atual; a ação feita ali volta para ali.
- Resumo do evento: capacidade, ingressos por status (pendentes, aguardando, parcelando, inadimplentes, pagos), vagas livres, valor recebido e a receber.
  - Recebido: sem os juros do cartão, que ficam com o PagBank, e sem o devolvido; inclui o que ficou de vendas canceladas.
  - A receber: parcelas abertas das vendas aprovadas e ativas, sem multa e juros. O total das pendentes de aprovação aparece à parte.
- Alertas: os em aberto e, à parte, os resolvidos. "Marcar como resolvido" guarda quem e quando; nenhuma ação resolve um alerta sozinha.
- Inadimplentes: vendas com parcela em atraso, calculado na hora, da mais atrasada para a menos: parcela mais antiga, dias de atraso, valor devido hoje com multa e juros, e a data do cancelamento automático.
Comprador: formulário de compra, formulário de extras, formulário dos titulares, página do link de pagamento. Portaria: leitor de QR, busca por CPF.
Visual: só tema escuro, com menu lateral, cartões de borda fina e uma única cor de destaque (amarelo, provisório) para a ação principal e o item atual. A marca do cliente entra depois: nome e símbolo em `marca()` (`telas.templ`), cores e fonte no primeiro bloco do `estilo.css`. No celular, o menu abre por um botão.

## Tabelas
usuarios, eventos, clientes, vendas, titulares, cobrancas, parcelas, pagamentos, reembolsos, ingressos, webhooks_recebidos, emails, fila_de_email, links_de_compra (inclui os links de extras), alertas

## Pendências externas
- [x] Token de sandbox (12/12). Pix até R$ 100 é pago sozinho em segundos; o pedido e a cobrança trazem o `reference_id` enviado.
- [ ] Conta PagBank de produção (do cliente) e chave Pix
- [x] Sandbox, Pix (13/12): QR vencido não é pago; o PagBank cancela a cobrança na validade (ADR 0001 e 0014).
- [ ] Sandbox, Pix: valor mínimo por QR e nome do cabeçalho de idempotência (não documentados).
- [x] Sandbox, Checkout (12/12): o Checkout pago gera um pedido `ORDE_` com o nosso `reference_id`, e o id do aviso é aceito por `GET /orders/{id}` (ADR 0013). No sandbox os avisos não vêm assinados; o sistema só lê o id e consulta o pedido. No estorno chega também um aviso no formato antigo (`notificationCode=...&notificationType=transaction`), que é guardado e ignorado.
- [ ] Formato do aviso de `CHARGEBACK` (não documentado; talvez chegue só no formato antigo) e se em produção os avisos vêm assinados. Só dá para conferir com a conta de produção.
- [ ] Cartão: máximo de parcelas no Checkout e quem paga os juros (`INSTALLMENTS_LIMIT`, `INTEREST_FREE_INSTALLMENTS`). Enquanto isso, vale a configuração da conta PagBank: no sandbox, os juros são do comprador (3x de R$ 60,00 = R$ 64,24). O PagBank informa esses juros à parte (`amount.fees.buyer.interest.total`), e o sistema os desconta antes de comparar o valor pago com o cobrado.
- [ ] PagBank: habilitar a notificação `CHARGEBACK`
- [x] Gmail API testada com conta real (13/12): formulário e link de pagamento entregues, e o ingresso com o PDF em anexo; token inválido pausa a fila e alerta; reiniciar com o token novo retoma o envio.
- [ ] Gmail dedicado em produção: o Google exige página inicial e política de privacidade num domínio próprio para publicar "Em produção" (em "Teste" o token expira em 7 dias). Política de privacidade é do cliente (dados: nome, CPF, e-mail, telefone).
- [ ] Cliente: confirmar o e-mail de cancelamento para o comprador
- [ ] Jurídico: política de reembolso e contrato com multa por inadimplência recorrente (CDC arts. 49, 52 e 53)
- [ ] Domínio com HTTPS

## Fases e testes
Só avançar com `go test ./...` e `go test -race ./...` passando. PostgreSQL real em contêiner; APIs externas atrás de interfaces com falsos. Segredos só em variáveis de ambiente.

- [x] 1. Base, migrations, login e cadastro de eventos. Testes: banco vazio sobe; validações do evento; acesso sem login recusado.
- [x] 2. Sheets (substituída pela 2b; ADR 0009). Testes: não duplica; linhas inválidas com motivo; limite e capacidade com concorrência.
- [x] 3. Aprovação e formulário. Testes: aprovação dupla gera um efeito; aprovação concorrente com a sincronização não perde a venda; token expirado ou usado recusado; venda não expira sozinha; CPF de titular repetido (inclusive em formulários simultâneos) recusado.
- [x] 4. PagBank e webhooks. Testes: soma das parcelas = total; timeout pode deixar pedido órfão no PagBank, mas não duplica a parcela; mesmo QR reaproveitado no dia; webhook repetido ou fora de ordem; webhook perdido recuperado pela consulta; QR vencido pago não quita e gera alerta; chargeback bloqueia.
- [x] 2b. Formulário de compra (remove a planilha). Telas: links de compra, lista de vendas (com CSV) e alertas. Testes: envios simultâneos do mesmo CPF não passam do limite; capacidade com concorrência; CPF com compras anteriores recusado com o restante correto e limite exato aceito; vendas rejeitadas, expiradas ou canceladas liberam o limite; link desconhecido, usado, expirado, revogado, de evento em rascunho ou fora do período recusado; reenvio do mesmo formulário não duplica a venda; limite de envios por IP.
- [x] 5. Gmail com fila. Tela: situação da fila em Alertas. Testes: falha confirmada ou agendador repetido não duplica (resultado desconhecido pode duplicar); erro 429 mantém na fila; prioridade respeitada; falha de autorização alerta.
- [x] 6. Parcelas, atraso e cancelamento. Tela: "Cancelar venda" na lista de vendas. Testes: agendador duas vezes não duplica; calendário a partir do 1º pagamento; meses curtos; mínimo de 15 dias até a 2ª; dia 1 a 4 só pelo link que permite; e-mail 7 dias antes; casos de multa e juros; inadimplência só termina sem parcela em atraso; cancelamento aos 3 meses; cancelamento manual.
- [x] 6b. Pacotes e ingressos extras (ADR 0012). Sem vendas reais: o banco é resetado e a migration nova recusa rodar com vendas. O evento troca o preço por preço do pacote, ingressos no pacote e preço do extra; a venda ganha tipo, cópia dos preços, extras e a venda do pacote. Telas: evento, formulário de compra, link e formulário de extras, coluna e botão na lista de vendas. Testes: total (tabela: só pacote, pacote + N extras, só extras, Pix parcelado no mínimo por parcela); envios simultâneos do mesmo CPF compram um pacote só; segundo pacote recusado; pacote cancelado, rejeitado ou expirado libera o CPF; link de extras recusado sem pacote ativo; limite somando os extras de todas as vendas, com o restante correto e o limite exato aceito; extras simultâneos não estouram limite nem capacidade; brindes contam na capacidade; mudar preços do evento não altera vendas; cancelar o pacote cancela os extras; 1º titular é o comprador.
- [x] 7. PDF dos ingressos. Testes: um por ingresso; QR sem dados pessoais; reenvio; correção do titular invalida o QR antigo.
- [x] 8. Portaria. Testes: perfil de portaria sem acesso ao painel; segundo uso e check-ins simultâneos recusados; atraso bloqueia só a própria venda, pagamento libera.
- [x] 9a. Consultas: visão geral, detalhe da venda, resumo do evento e inadimplentes. Testes: ocupação e valores por status; juros do cartão e devolução fora do recebido; valor devido e data do cancelamento; atraso aparece sem esperar o agendador; cada status mostra só as ações que valem.
- [x] 9b. Ações: registrar reembolso, corrigir o e-mail do comprador, quitar perdoando a diferença (ADR 0002), novo link de qualquer parcela aberta e marcar alerta como resolvido. Testes: reembolsos simultâneos não passam do valor pago; reembolso registrado antes do aviso não bloqueia; quitar conta da data do pagamento; correção do e-mail troca links e QRs não usados do pacote e dos extras, e de mais nenhuma venda. Validação manual no sandbox e em celular real.

### Fase 10: repaginação do front
Segue os guias da Modern Web Guidance, do Chrome (https://github.com/GoogleChrome/modern-web-guidance, commit `f86bda7`). Não muda regra de negócio, rota, e-mail, PDF nem a CSP, e o que funciona sem JavaScript continua assim.

- [x] 10a. Base: cores, fonte, campos, botões, selos, avisos, foco visível, menu novo com a página atual, gráficos com o Chart.js na visão geral e no resumo do evento. Testes: menu marca a seção certa; gráfico com os dados do evento e reserva sem script; estáticos com ETag. Validação: aprovação do visual pelo usuário.
- [x] 10b. Comprador: compra, extras, titulares, pagamento Pix (com botão de copiar) e páginas de aviso, primeiro para o celular; erros ligados aos campos para leitores de tela.
- [x] 10c. Painel: vendas, detalhe da venda, aprovações, cobranças, inadimplentes, alertas, eventos e formulários; no celular, tabelas viram cartões com as ações à vista; cabeçalhos de tabela identificados. Textos em linguagem simples, para quem não é da área: sem jargão técnico (HTTP, código de erro, token, webhook, "operação"); dizer o que aconteceu e o que fazer. Mensagens de erro e alertas descritivos: o que aconteceu, por quê e o que fazer (ex.: a recusa do PagBank mostra "HTTP 400"; deve dizer que o e-mail do comprador é o da conta PagBank e que "Corrigir e-mail" envia um link novo). Botões curtos, com o detalhe no texto ao lado ou no título da página (ex.: "Marcar como resolvido" → "Resolver", "Confirmar cancelamento" → "Cancelar venda", "Novo link de pagamento" → "Novo link", "Lista da portaria (PDF)" → "Lista (PDF)").
- [x] 10d. Portaria e revisão: leitura do QR com resultado grande, inclusive ao sol; teste em celular real e só com o teclado.

### Fase 11: liberação do limite de extras
- [x] 11. Liberar extras na hora e programada (dias antes do evento), com e-mail e link de extras para quem tem pacote ativo com o 1º pagamento feito. Testes: depois de liberado, compra acima do antigo limite aceita e acima das vagas recusada; extras simultâneos não estouram a capacidade; só aparece com vagas e vendas abertas; não volta (editar o limite não o reativa); e-mail e link só para pacote ativo com 1º pagamento (inclui inadimplente, exclui aguardando pagamento, cancelada e rejeitada); link vale até o fim das vendas e uma vez só; programação acompanha a mudança de data, pode ser cancelada e não roda duas vezes; programada sem vagas pula e gera alerta; liberação manual e programada simultâneas liberam uma vez só.

## Lançamento

### Antes de abrir
- [ ] Deploy em produção com HTTPS, `COOKIE_SECURE=true`, `PROXY_REVERSO` conforme o servidor e `MOSTRAR_LINKS=false`
- [ ] `PAGBANK_AMBIENTE=producao`, webhook apontando para o domínio e notificação `CHARGEBACK` habilitada
- [ ] Gmail com o app OAuth "Em produção"; envio testado para Gmail, Outlook e iCloud (conferir spam)
- [ ] Ensaio com dinheiro real: uma compra Pix à vista, uma Pix parcelado e uma no cartão, de valor baixo; reembolso manual pelo PagBank
- [ ] Ensaio da portaria no celular e na internet do local do evento
- [ ] Política de privacidade (LGPD) no formulário de compra: dados coletados, finalidade, prazo de guarda e contato
- [ ] Usuários do painel criados só para quem precisa; senha da portaria separada da do admin
- [ ] Manual curto para a cliente: aprovar, reenviar link, cancelar, registrar reembolso, liberar entrada, alertas
- [ ] Combinado com a cliente: quem atende o comprador, prazo de resposta e o que é urgente (portaria parada no dia do evento)
- [ ] Piloto com um evento pequeno ou poucos compradores, acompanhando cada venda

### Dados e segurança
- [ ] Backup diário do Postgres fora do servidor, com retenção definida
- [ ] Restauração do backup testada antes do lançamento e depois a cada poucos meses
- [x] Limite de tentativas de login no painel, antes de expor o sistema na internet
- [ ] Segredos só no servidor, com acesso restrito; trocar quando alguém sair do projeto
- [ ] `govulncheck` no CI; atualizar Go, dependências e imagem do servidor periodicamente
- [ ] Prazo de guarda dos dados pessoais definido e aplicado após o evento

### Operação
- [ ] Health check externo avisando quando o sistema cai
- [ ] Logs do servidor guardados por tempo suficiente para investigar um problema
- [ ] Alguém responsável por olhar Alertas todo dia (fila do Gmail, autorização, pagamentos que não quitaram, chargebacks)
- [ ] Conferência periódica entre os pagamentos do sistema e o extrato do PagBank
- [ ] Agendadores conferidos após o servidor ficar fora do ar: parcelas, juros e cancelamentos recuperam o atraso
- [ ] Deploy fora de horário de pico e nunca perto de um evento; forma de voltar à versão anterior

## Futuro
Vários pacotes por evento. WhatsApp automático (envio do link de compra e do link de extras). Pagamento antecipado de parcelas. Cancelamento do evento inteiro. Contrato com multa por inadimplência recorrente.
