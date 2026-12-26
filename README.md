# cobranca-api

[![Testes](https://github.com/guilo23/cobranca-api/actions/workflows/testes.yml/badge.svg)](https://github.com/guilo23/cobranca-api/actions/workflows/testes.yml)
[![Vulnerabilidades](https://github.com/guilo23/cobranca-api/actions/workflows/vulnerabilidades.yml/badge.svg)](https://github.com/guilo23/cobranca-api/actions/workflows/vulnerabilidades.yml)

Sistema de venda, cobrança e entrada de eventos, em Go e PostgreSQL. O comprador
preenche um formulário, a vendedora aprova, o PagBank recebe, os ingressos saem
por e-mail e a portaria confere o QR.

![Painel com a ocupação do evento e os valores a receber](docs/imagens/visao-geral.png)

## O problema

A venda é combinada no WhatsApp, e o Pix pode ser parcelado em até 12 vezes. Sem
um sistema, alguém precisa anotar cada compra, lembrar cada parcela, conferir
cada pagamento e saber na porta quem está em dia. Aqui isso fica automático, e a
decisão de aprovar uma venda continua sendo de uma pessoa.

## O caminho de uma venda

```mermaid
flowchart LR
    A[Link de compra] --> B[Formulário]
    B --> C{Aprovação}
    C -->|aprovada| D[Nome e CPF<br/>dos titulares]
    D --> E[Pix ou cartão<br/>no PagBank]
    E -->|1º pagamento| F[Ingressos em PDF<br/>por e-mail]
    F --> G[Leitura do QR<br/>na portaria]
```

<img src="docs/imagens/compra.png" alt="Formulário de compra no celular, com ingressos extras e Pix à vista" width="300">

A lista completa do que o sistema faz está em [`docs/funcionalidades.md`](docs/funcionalidades.md).

## Como rodar

Precisa de Git e Docker com Compose.

```sh
git clone https://github.com/guilo23/cobranca-api
cd cobranca-api
cp .env.example .env
```

No `.env`, preencha `POSTGRES_PASSWORD` com letras e números e mude
`MOSTRAR_LINKS` para `true`. Assim, os links que iriam por e-mail aparecem no
painel. Depois:

```sh
docker compose up -d --build --wait
docker compose run --rm app criar-usuario -email admin@exemplo.test -nome Admin -papel admin
```

O segundo comando pede a senha do painel, com 8 caracteres ou mais. Entre em
<http://localhost:8080>, crie um evento, publique e gere um link de compra.

Sem configurar o PagBank e o Gmail, dá para testar até a etapa de pagamento, que
aparece como indisponível. O `.env.example` explica como ligar os dois; o PagBank
tem um ambiente de testes.

### Testes

```sh
make test
```

Precisa do Go, na versão do `go.mod`, e do Docker, porque os testes usam um
PostgreSQL real em contêiner. PagBank e Gmail são trocados por versões falsas.

## Como é organizado

Um único programa em Go, com telas geradas no servidor e SQL escrito à mão. Cada
pasta de `internal/` cuida de um assunto:

| Pasta | Papel |
| --- | --- |
| `evento`, `compra`, `venda`, `aprovacao` | Do cadastro do evento à venda aprovada |
| `cobranca`, `encargos`, `pagbank` | Parcelas, multa e juros, e a conversa com o PagBank |
| `email`, `ingresso` | Fila de e-mails, PDF, QR e check-in |
| `web`, `auth`, `visao` | Telas, login e consultas do painel |
| `banco` | Conexão e migrations |

## Decisões técnicas

- **Vagas com compras simultâneas.** Quem decide por vaga trava antes a linha do
  evento no banco. Duas compras ao mesmo tempo não vendem o mesmo lugar.
- **O aviso do PagBank não é a prova do pagamento.** Ele só faz o sistema consultar
  o PagBank. No Pix, uma consulta periódica recupera avisos perdidos ([ADR 0013](docs/adr/0013-webhook-do-pagbank-so-como-aviso.md)).
- **Um link por parcela, com o valor do dia.** O comprador usa sempre o mesmo link,
  e o QR é criado na hora, com multa e juros se houver atraso ([ADR 0001](docs/adr/0001-link-fixo-por-parcela-com-qr-do-dia.md)).
- **E-mail repetido é melhor que e-mail perdido.** Se o envio termina sem resposta,
  o sistema tenta de novo ([ADR 0005](docs/adr/0005-envio-com-resultado-desconhecido-e-reenviado.md)).
- **Dinheiro em centavos inteiros**, nunca em ponto flutuante.

O porquê das 18 decisões registradas está em [`docs/adr`](docs/adr).

## Situação e limitações

As 11 fases planejadas estão prontas, mas o sistema ainda não foi aberto ao
público. Faltam domínio, conta PagBank de produção, política de privacidade e um
piloto com um evento pequeno. O [`roadmap.md`](roadmap.md) tem a lista completa.

- O reembolso é feito no PagBank; o sistema só registra.
- O check-in precisa de internet. A lista em PDF serve de reserva.
- Cada evento tem um único tipo de pacote.
- O link de compra é enviado à mão pelo WhatsApp.

## Licença

[MIT](LICENSE). Fonte, ícones e bibliotecas em `internal/web/static` têm licenças próprias, nas respectivas pastas.
