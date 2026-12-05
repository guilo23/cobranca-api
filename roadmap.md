# Sistema de cobrança e ingressos (MVP)

Stack: Go + PostgreSQL. Telas com templ + HTMX (sugestão). Valores em centavos (inteiros). Datas em America/Sao_Paulo.

## Fluxo
1. Venda feita no WhatsApp (cliente já escolhe o método) e registrada no Google Sheets
2. Sincronização registra a venda
3. Aprovação manual
4. E-mail com formulário: nome e CPF de cada titular
5. Cobrança no PagBank, enviada por e-mail
   - Cartão: Checkout (link de 24h; parcelamento escolhido na página)
   - Pix à vista: API de Pedidos (QR)
   - Pix parcelado: parcela 1 na hora; as demais, uma cobrança avulsa (API de Pedidos) por mês no dia escolhido
6. Webhook confirma o pagamento
7. Após o 1º pagamento: um PDF por ingresso, em e-mails separados, só para o comprador
8. Portaria valida o QR

## Acesso ao painel
- Um único perfil de usuário, criado pelo comando `criar-usuario`; não há cadastro pela web. Perfil de portaria: decidir na Fase 8.
- Senha de 8 caracteres no mínimo e 72 bytes no máximo. Sessão de 12 horas.
- Não há limite de tentativas de login.

## Eventos e planilha
- Rascunho exige só o nome e pode ter data passada; o que for preenchido precisa ser válido.
- Publicado exige tudo, menos a descrição.
- Preço maior que zero (não há evento gratuito); capacidade de pelo menos 1; limite por comprador entre 1 e a capacidade.
- Início das vendas antes do fim; fim até a data e hora do evento.
- Não publica evento com data passada, nem muda a data de um publicado para o passado. Os outros campos de um evento já realizado podem ser corrigidos.
- Planilha: aceita link ou ID, guarda o ID, única por evento.
- Evento é editado pelo detalhe e pode voltar a rascunho; não há exclusão. Travas ligadas a vendas: decidir na Fase 2.
- Evento: nome, descrição, data, local, preço, capacidade, limite por comprador (somado por CPF), início e fim das vendas, planilha, rascunho ou publicado.
- Uma planilha por evento; só eventos publicados sincronizam.
- Colunas: id, nome, cpf, email, telefone, quantidade, valor_total, metodo (pix | cartao), parcelas, dia_pagamento.
- valor_total = preço x quantidade; e-mail obrigatório; CPF validado.
- parcelas: 1 a 12 (Pix). dia_pagamento obrigatório no parcelado (29 a 31: último dia em meses menores).
- Sincronização: gatilho instalável do Apps Script chama endpoint autenticado; reconciliação a cada 5 min.
- Reimportar não duplica. Linha alterada ou apagada após aprovação só gera alerta.

## Status da venda
pendente -> aguardando_titulares -> aguardando_pagamento -> parcelando -> paga
Saídas: rejeitada, expirada, inadimplente (volta a parcelando ao pagar), cancelada

## Regras
- Vendas ativas contam no limite e na capacidade; rejeitada, expirada ou cancelada libera a vaga.
- Formulário: token aleatório, link de 24h, uso único. A venda NÃO expira sozinha: só o admin expira. Reenviar gera token novo e invalida o anterior.
- Centavos restantes na 1ª parcela. Mínimo por QR de R$ 1,00 (confirmar no sandbox).
- Em dia: sem juros. Atraso: multa de 2% (uma vez) + juros simples de 1% ao mês (mês de 30 dias), proporcionais aos dias, arredondando ao centavo. Gerar novo QR com o valor atualizado.
- Casos de teste (parcela de R$ 100): 1 dia = 102,03; 30 = 103,00; 60 = 104,00; 90 = 105,00.
- Cancelamento após 3 meses de inadimplência, contados da parcela vencida mais antiga.
- Reembolso: o negócio não quer devolver. PENDENTE de validação jurídica (CDC arts. 49 e 53); o sistema deve registrar reembolsos.
- Webhooks idempotentes e com origem verificada.

## Ingressos e portaria
- PDF com evento, data, local, titular, CPF mascarado e QR (apenas token aleatório).
- Somente online; uso único; bloqueia quem tem parcela em atraso; cancelamento invalida o QR.

## Telas
Painel: login, visão geral, eventos (lista, novo, detalhe), aprovações, cobranças (lista, detalhe, formulários pendentes com "Reenviar link" e "Expirar venda" com confirmação), inadimplentes, sincronização.
Comprador: formulário dos titulares. Portaria: leitor de QR, busca por CPF.
Visual: menu lateral escuro, azul de destaque (#0a5fe0), fundo claro, cartões brancos.

## Tabelas
usuarios, eventos, clientes, vendas, titulares, cobrancas, parcelas, pagamentos, reembolsos, ingressos, webhooks_recebidos, envios

## Pendências externas
- [ ] Conta PagBank, chave Pix e token de sandbox
- [ ] Gmail dedicado; Gmail API (escopo gmail.send; modo "Teste" expira o acesso em 7 dias)
- [ ] Sheets API com conta de serviço
- [ ] Domínio com HTTPS

## Fases e testes
Só avançar com `go test ./...` e `go test -race ./...` passando. PostgreSQL real em contêiner; APIs externas atrás de interfaces com falsos. Segredos só em variáveis de ambiente.

- [x] 1. Base, migrations, login e cadastro de eventos. Testes: banco vazio sobe; validações do evento; acesso sem login recusado.
- [ ] 2. Sheets. Testes: não duplica; linhas inválidas com motivo; limite e capacidade com concorrência.
- [ ] 3. Aprovação e formulário. Testes: aprovação dupla gera um efeito; token expirado ou usado recusado; venda não expira sozinha.
- [ ] 4. PagBank e webhooks. Testes: soma das parcelas = total; timeout não duplica; webhook repetido ou fora de ordem; QR antigo pago gera alerta.
- [ ] 5. Gmail com fila. Testes: nova tentativa não duplica; erro 429 mantém na fila.
- [ ] 6. Parcelas, atraso e cancelamento. Testes: agendador duas vezes não duplica; meses curtos; casos de multa e juros; cancelamento aos 3 meses.
- [ ] 7. PDF dos ingressos. Testes: um por ingresso; QR sem dados pessoais; reenvio.
- [ ] 8. Portaria. Testes: segundo uso e check-ins simultâneos recusados; atraso bloqueia, pagamento libera.
- [ ] 9. Visão geral, inadimplentes e reembolsos. Validação manual no sandbox e em celular real.

## Futuro
WhatsApp automático.
