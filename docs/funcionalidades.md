# Funcionalidades do sistema

Sistema de venda, cobrança e entrada de eventos: o comprador preenche um formulário, a vendedora aprova, o PagBank recebe, os ingressos saem por e-mail e a portaria confere o QR.

Situação em 23/12/2026, com as fases 1 a 11 prontas (versão `ee92a8a`). As regras completas estão no `roadmap.md`.

## O caminho de uma venda

1. A vendedora gera um link de compra e envia pelo WhatsApp.
2. O comprador preenche o formulário.
3. A vendedora aprova ou rejeita.
4. O comprador recebe um e-mail e informa o nome e o CPF de cada titular.
5. O comprador recebe o link e paga por Pix ou cartão.
6. Confirmado o 1º pagamento, os ingressos chegam por e-mail, em PDF.
7. A portaria lê o QR e registra a entrada.

## Quem usa

| Perfil | O que acessa |
|---|---|
| Admin | Todo o painel e a portaria |
| Portaria | Só o leitor de QR e a busca por CPF, sem valores nem dados do comprador |
| Comprador | Só as páginas dos links que recebe, sem login |

## 1. Eventos

- **Cadastro:** nome, descrição, data, local, preços, capacidade, limite de extras e período de vendas.
- **Rascunho e publicado:** o rascunho exige só o nome. Para publicar, tudo menos a descrição é obrigatório.
- **Pacote:** preço fixo com o ingresso do comprador e os brindes. Cada CPF tem no máximo um pacote ativo por evento.
- **Ingressos extras:** vendidos por unidade, com limite por comprador.
- **Edição protegida:** a capacidade não fica abaixo do já vendido, e preços novos valem só para vendas novas.
- **Resumo do evento:** ocupação por situação, vagas livres, valor recebido e a receber, com gráficos.
- **Mudança de data ou local:** avisa quantos ingressos enviados ficaram desatualizados e reenvia só esses.
- **Liberar extras:** tira o limite por comprador, na hora ou em data programada, e envia um link de extras a quem já fez o 1º pagamento. Não tem volta.

## 2. Links de compra

- **Link de compra:** vale 48 horas e gera uma única venda. Pode ter um apelido para a vendedora se localizar.
- **Link de extras:** para quem já tem o pacote com o 1º pagamento feito. Já vem preso ao comprador.
- **Dias de pagamento 1 a 4:** só aparecem nos links em que o admin permitir.
- **Histórico de links:** mostra se cada link está aberto, usado, expirado ou revogado, e a última recusa.
- **Revogar:** desliga um link ainda não usado.

## 3. Compra

- **Formulário de compra:** dados do comprador, extras e forma de pagamento, com o total calculado na tela.
- **Formas de pagamento:** cartão, Pix à vista ou Pix parcelado de 2 a 12 vezes.
- **Conferência automática:** verifica período, CPF, limite de extras e vagas, mesmo com várias compras ao mesmo tempo. A recusa explica o motivo e não gasta o link.
- **Limite de envios:** 10 por hora, por visitante e por link.

## 4. Aprovação e titulares

- **Aprovar ou rejeitar:** toda compra passa pela vendedora. A rejeição exige motivo e devolve as vagas.
- **Formulário dos titulares:** link de 24 horas para informar o nome e o CPF de cada ingresso. No pacote, o comprador é sempre o 1º titular.
- **Um ingresso por CPF:** o mesmo titular não aparece duas vezes no evento.
- **Reenviar link:** gera um novo e desliga o anterior.
- **Expirar venda:** encerra a venda que ainda não teve pagamento e libera as vagas.

## 5. Pagamentos

- **Link fixo por parcela:** o comprador usa o mesmo link até pagar.
- **Pix:** QR e código para copiar, sempre com o valor do dia.
- **Cartão:** leva à página de pagamento do PagBank, onde se escolhem as parcelas.
- **Confirmação automática:** o PagBank avisa e o sistema confere. No Pix, uma consulta periódica recupera avisos perdidos.
- **Parcelas:** a 1ª é paga na hora; o link das outras chega 7 dias antes do vencimento.
- **Atraso:** multa de 2% e juros de 1% ao mês, calculados por dia.
- **Cancelamento por atraso:** automático no 91º dia, depois de conferir com o PagBank.
- **Novo link:** troca o link de uma parcela em aberto.
- **Aceitar pagamento:** quita uma parcela paga com valor diferente ou fora do prazo, perdoando a diferença.
- **Registrar reembolso:** anota uma devolução feita no PagBank. O sistema não devolve dinheiro.
- **Devolução ou contestação:** se o PagBank avisar e não houver reembolso registrado, bloqueia a entrada e gera um alerta. O admin pode liberar.

## 6. Gestão das vendas

- **Lista de vendas:** filtros por evento, situação e forma de pagamento, e busca por nome, CPF ou e-mail.
- **Exportar CSV:** baixa a lista filtrada, pronta para planilha.
- **Detalhe da venda:** titulares, ingressos, parcelas, pagamentos, reembolsos, e-mails e alertas num só lugar, com as ações possíveis no momento.
- **Corrigir e-mail:** troca o endereço, desliga os links e QRs não usados e envia novos.
- **Cancelar venda:** exige motivo, invalida ingressos e links, libera as vagas e avisa o comprador. Cancelar o pacote cancela também os extras ligados a ele.

## 7. Ingressos

- **Emissão automática:** um PDF por titular, em e-mails separados, com QR sem dados pessoais e CPF mascarado.
- **Baixar e reenviar:** o admin baixa o PDF ou reenvia os ainda não usados, com o mesmo QR.
- **Corrigir titular:** muda nome ou CPF. Se o ingresso já saiu, invalida o QR antigo e envia outro.

## 8. Portaria

- **Leitor de QR:** usa a câmera do celular, com resultado grande e colorido, vibração e bipe.
- **Busca por CPF:** para quem está sem o QR, com o documento na mão.
- **Confirmar entrada:** cada ingresso entra uma vez. Registra hora, quem confirmou e se foi por QR ou CPF.
- **Bloqueios na hora:** barra ingresso usado, inválido, de outro evento, com parcela em atraso ou com devolução.
- **Horário:** registra entradas de 12 horas antes a 24 horas depois do início do evento.
- **Desfazer check-in:** só o admin, com motivo.
- **Lista (PDF):** lista de titulares para imprimir, caso falte internet.

## 9. Acompanhamento

- **Visão geral:** o que espera uma ação, próximos eventos, valores e alertas.
- **Recebido por dia:** gráfico geral ou por evento, com escolha do período.
- **Inadimplentes:** dias de atraso, valor devido hoje e data do cancelamento automático.
- **Alertas:** o que aconteceu e o que fazer. Ao resolver, ficam registrados quem e quando.

## 10. E-mails

- **Envio pelo Gmail:** titulares, pagamento, ingressos, cancelamento e liberação dos extras.
- **Fila com prioridade:** links de pagamento saem primeiro; a liberação dos extras, por último.
- **Falhas:** tenta de novo sozinho. Se o Gmail atingir o limite ou perder a permissão, a fila pausa sem perder e-mails e gera um alerta.

## 11. Acesso e segurança

- **Usuários:** criados e desativados por comando no servidor, sem cadastro pela internet. A troca de senha também é por comando e encerra as sessões abertas.
- **Proteção do login:** 10 senhas erradas em 15 minutos bloqueiam novas tentativas daquele endereço de internet. A sessão dura 12 horas.
- **Celular e acessibilidade:** telas adaptadas ao celular, uso pelo teclado e erros ligados aos campos.

## 12. Operação técnica

- **Cópia de segurança:** script que criptografa o banco e envia para fora do servidor, e outro que restaura num banco separado. Falta configurar e agendar em produção.
- **Verificação de funcionamento:** o endereço `/saude` informa se o sistema e o banco respondem.
- **Versões:** é possível voltar à versão anterior do sistema.
- **Testes automáticos:** rodam a cada envio para a `main`, junto com a busca por falhas de segurança conhecidas.

## O que ainda não existe

- Vários pacotes no mesmo evento
- Envio automático pelo WhatsApp
- Pagamento antecipado de parcelas
- Cancelamento do evento inteiro
- Devolução de dinheiro feita pelo próprio sistema
- Check-in sem internet
- Marca da cliente (nome, cores e símbolo ainda são provisórios)

Para abrir ao público faltam ainda domínio próprio, conta PagBank de produção, Gmail definitivo e política de privacidade. A lista completa está em "Lançamento", no `roadmap.md`.
