# Cancelamento manual pelo admin; reembolso feito fora do sistema

Além do cancelamento automático por inadimplência, o admin pode cancelar qualquer venda ativa informando o motivo. A devolução, quando houver, é feita no painel do PagBank e apenas registrada no sistema (valor, data, motivo): o sistema não calcula nem decide quanto devolver. Escolhemos isso porque a política de reembolso está **pendente de validação jurídica** (CDC arts. 49 e 53; o negócio não quer devolver, mas o art. 49 prevê arrependimento em 7 dias para compra fora do estabelecimento) e este desenho funciona qualquer que seja o parecer.

## Considered Options

- Estornar pela API do PagBank: automatiza uma regra ainda indefinida; a documentação lida não afirma explicitamente que o estorno vale para Pix.
- Adiar o cancelamento manual até o parecer: deixaria o MVP sem como atender um pedido de arrependimento.

## Consequences

O registro pode divergir do que foi de fato devolvido no PagBank.
