# Fluxo da venda

Do link de compra até o pagamento das parcelas. As regras estão no
`roadmap.md`, que é a fonte da verdade; as etapas marcadas com "(Fase N)" ainda
não estão implementadas.

```mermaid
flowchart TD
    %% ---------- Registro ----------
    subgraph REG["1. Registro"]
        A["Venda combinada no WhatsApp"] --> A2["Admin gera o link de compra do evento<br/>(uso único, expira em 48h)<br/>e envia pelo WhatsApp"]
        A2 --> B["Comprador preenche o formulário de compra<br/>nome, CPF, e-mail, telefone, quantidade e forma de pagamento<br/>(cartão, Pix à vista ou Pix parcelado: + parcelas e dia)<br/>total calculado na tela"]
    end

    %% ---------- Checagem ----------
    subgraph CHK["2. Checagem automática (evento travado)"]
        B --> D{"Período de vendas, limite do CPF<br/>(vendas ativas + pedido) e capacidade"}
        D -- "recusa" --> E1["Mensagem com o motivo<br/>(só quantos ingressos ainda pode comprar)<br/>link continua válido"]
        E1 -.-> B
        D -- "ok" --> F["Venda <b>pendente</b><br/>link marcado como usado"]
    end

    %% ---------- Aprovação ----------
    subgraph APR["3. Aprovação"]
        F --> G{"Vendedora aprova?<br/>(ex.: estuda na escola?)"}
        G -- "não (com motivo)" --> X2["<b>rejeitada</b>"]
        G -- sim --> H["<b>aguardando_titulares</b><br/>e-mail com o formulário (Fase 5)<br/>link válido por 24h"]
        H -->|"admin: Reenviar link"| H
        H -->|"admin: Expirar venda"| X3["<b>expirada</b>"]
    end

    %% ---------- Titulares ----------
    subgraph TIT["4. Formulário"]
        H --> I["Comprador informa nome e CPF<br/>de cada titular<br/>(CPF único no evento)"]
        I --> J["<b>aguardando_pagamento</b><br/>cria a cobrança e as parcelas<br/>e grava a regra de encargos vigente"]
        J --> K["E-mail com o link da 1ª parcela (Fase 5)"]
        J -->|"admin: Expirar venda<br/>(sem pagamento)"| X3
    end

    %% ---------- Pagamento ----------
    subgraph PAG["5. Pagamento (link fixo por parcela)"]
        K --> L{"Comprador abre /pagar/token<br/>método da venda"}
        L -- cartão --> M["Checkout PagBank (24h)<br/>vencido: cria outro"]
        L -- Pix --> N["QR da API de Pedidos<br/>valor do dia, válido até 23:59<br/>(na última hora, até o dia seguinte)<br/>reaproveitado enquanto vale"]
        M --> O["Comprador paga"]
        N --> O
        O --> P{"Confirmação<br/>webhook com assinatura verificada<br/>ou consulta a cada 5 min"}
        P -->|"QR vencido pago, parcela já quitada<br/>ou venda cancelada"| P1["Registra o pagamento, não quita<br/>e gera alerta (ADR 0002)"]
        P -->|"estorno ou chargeback não registrado"| P2["Bloqueia a entrada e alerta<br/>admin libera ou cancela (ADR 0004)"]
        P -->|"parcela quitada"| Q{"Qual pagamento?"}
    end

    %% ---------- Pós 1º pagamento ----------
    Q -->|"à vista (Pix 1x ou cartão)"| PAGA["<b>paga</b>"]
    Q -->|"1ª parcela do Pix parcelado"| R["<b>parcelando</b>"]
    Q -.->|"após o 1º pagamento"| T["PDF de cada ingresso por e-mail<br/>ao comprador, com QR de uso único"]

    %% ---------- Parcelas ----------
    subgraph PARC["6. Parcelas 2 em diante (Fase 6)"]
        R --> S["Vencimento no dia escolhido,<br/>a partir do mês seguinte ao 1º pagamento (ADR 0006)"]
        S --> U["E-mail com o link 7 dias antes<br/>do vencimento (ADR 0008)"]
        U --> V{"Pagou até o vencimento?"}
        V -- sim --> W{"Era a última?"}
        W -- não --> S
        W -- sim --> PAGA
        V -- não --> Y["<b>inadimplente</b><br/>ingressos da venda bloqueados<br/>multa 2% + juros 1% a.m. pro rata"]
        Y -->|"paga com o valor do dia e<br/>nenhuma parcela em atraso"| R
        Y -->|"mais de 90 dias da parcela<br/>mais antiga em atraso"| X4["<b>cancelada</b><br/>invalida ingressos e links, libera vagas"]
    end

    %% ---------- Portaria ----------
    PAGA --> Z["Check-in na portaria,<br/>pelo QR ou pelo CPF do titular"]
    R --> Z

    classDef fim fill:#fde2e2,stroke:#c0392b,color:#000
    classDef ok fill:#dff5e1,stroke:#2e7d32,color:#000
    class X2,X3,X4 fim
    class PAGA ok
```

Fora do diagrama, para não poluí-lo:

- O admin pode cancelar manualmente, com motivo, qualquer venda ativa (ADR 0003).
- Uma nova compra do mesmo CPF usa outro link de compra e percorre o fluxo
  inteiro; o limite soma as vendas ativas do CPF no evento.
