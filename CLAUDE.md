# cobranca-api

`roadmap.md` é a fonte da verdade. Implemente uma fase por vez, não invente regra
de negócio (pergunte) e só marque a fase com os testes passando.

- `GLOSSARY.md`: vocabulário do domínio. Use esses termos no código e nas
  mensagens, e evite os listados em _Avoid_.
- `docs/adr/`: o porquê das decisões difíceis. Leia antes de mudar o que elas
  cobrem; para mudar uma decisão, crie um ADR novo em vez de editar o antigo.

## Fluxo de branches

- Cada fase nova começa em uma branch própria, criada a partir da principal
  (`main`), por exemplo `fase-2-sheets`.
- A próxima fase só começa depois que a branch da fase atual for mesclada na
  principal. Confira com `git branch --merged main` antes de começar.

## Comandos

- `make test`: `go vet`, `go test ./...` e `go test -race ./...` (precisa do Docker)
- `make run`: sobe o Postgres e roda a aplicação local (lê o `.env`)
- `make gerar`: regenera os `*_templ.go` depois de editar um `.templ`
- `docker compose up -d --build`: aplicação e banco em contêiner
- `docker compose run --rm app criar-usuario -email X -nome Y -papel admin|portaria`
- `docker compose run --rm app trocar-senha -email X` e `desativar-usuario -email X [-reativar]`:
  encerram as sessões abertas
- `docker compose run --rm app autorizar-gmail`: gera o `GMAIL_REFRESH_TOKEN`
- `scripts/backup.sh` e `scripts/restaurar.sh ARQUIVO`: ver `docs/producao.md`

## Convenções

- Código, mensagens e nomes de domínio em português.
- Dinheiro em centavos `int64` (`internal/dinheiro`); nunca float.
- Datas em America/Sao_Paulo (`evento.Fuso`); no banco, `timestamptz`.
- SQL à mão com pgx. Migrations goose em `internal/banco/migrations`; nunca edite
  uma já aplicada, crie outra. Cada fase cria só as tabelas que usa.
- Rotas só na lista `rotas()` de `internal/web`. Só o admin acessa, por padrão;
  `logados` abre também para a portaria, e `todos` dispensa o login.
- Formulários POST comuns; CSRF por `http.CrossOriginProtection`. A CSP não
  permite script nem estilo inline. HTMX ainda não foi incluído.
- Visual: cores só pelas variáveis do `estilo.css`, ícones por `@icone` e marca por
  `@marca`. Fonte, ícones e Chart.js ficam embutidos em `static/`, com a licença.
  Gráfico sempre com os números em HTML (ADR 0017).
- Os `*_templ.go` gerados vão para o git.
- Testes junto com o código, contra Postgres real (`internal/testebanco`).
  APIs externas ficam atrás de interfaces com falsos (ex.: `pagbank.Cliente`, `email.Enviador`).
- Quem decide por vaga trava a linha do evento antes (`evento.Bloquear`), e só
  depois o link ou a venda; mantenha essa ordem.
- Todo link para o comprador sai por e-mail: enfileire (`email.Enfileirar`) na
  mesma transação que gera o token, depois de travar a venda.
- O formulário de compra é público: valide tudo no servidor e não revele dados
  de outras vendas nas mensagens.
- Segredos só em variáveis de ambiente; toda variável nova entra no `.env.example`.
