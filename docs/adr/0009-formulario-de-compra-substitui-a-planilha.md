# Formulário de compra substitui a planilha

As vendas deixam de vir do Google Sheets. O admin gera, no painel, um link de compra de uso único para um evento e o envia ao comprador pelo WhatsApp; o comprador preenche os próprios dados num formulário público e o sistema cria a venda pendente na hora, ou recusa dizendo o motivo. A aprovação manual continua: a vendedora confere se o comprador pode comprar (nos eventos escolares, se estuda na escola).

A planilha obrigava a ligar cada linha a uma venda entre sincronizações. Um `id` digitado pelo vendedor era trabalho e fonte de erro; gerá-lo pelo Apps Script ou pelo servidor mantinha uma coluna a proteger; usar o CPF impedia recompra no mesmo evento. Com o formulário, a venda nasce no banco com o `id` dele, recompra é outra venda, os erros chegam a quem digitou e saem do sistema a credencial do Google, o Apps Script, a reconciliação e os alertas de linha alterada ou apagada.

Escolhemos link por venda, e não um link geral do evento, porque venda pendente já ocupa vaga: um link geral vazado permitiria lotar o evento com envios falsos e descobrir, digitando o CPF de outra pessoa, quantos ingressos ela comprou. O link de uso único também torna trivial não duplicar a venda num reenvio.

## Consequences

- A Fase 2 é substituída pela 2b. Saem `internal/sincronizacao`, `internal/planilha`, `apps-script/`, `SYNC_TOKEN`, `GOOGLE_CREDENTIALS_BASE64`, a rota `/api/sincronizar`, a tela de Sincronização e as tabelas `sincronizacoes` e `erros_de_linha`; numa migration nova, saem `eventos.planilha_id`, `vendas.linha_id` e `vendas.linha_vista`.
- Os alertas de pagamento, que apareciam na tela de Sincronização, ganham uma tela própria.
- O vendedor perde a planilha como visão geral; o painel ganha a lista de vendas com filtros.
- O formulário é público: precisa de limite de envios, validação no servidor e mensagens que não revelem dados de outras vendas.
- Gerar e enviar o link continua manual; o envio automático pelo WhatsApp fica para o futuro.
