# cobranca-api

`roadmap.md` é a fonte da verdade. Implemente uma fase por vez, não invente regra
de negócio (pergunte) e só marque a fase com os testes passando.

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
- `docker compose run --rm app criar-usuario -email X -nome Y`

## Convenções

- Código, mensagens e nomes de domínio em português.
- Dinheiro em centavos `int64` (`internal/dinheiro`); nunca float.
- Datas em America/Sao_Paulo (`evento.Fuso`); no banco, `timestamptz`.
- SQL à mão com pgx. Migrations goose em `internal/banco/migrations`; nunca edite
  uma já aplicada, crie outra. Cada fase cria só as tabelas que usa.
- Rotas só na lista `rotas()` de `internal/web`. Exigem login por padrão.
- Formulários POST comuns; CSRF por `http.CrossOriginProtection`. A CSP não
  permite script nem estilo inline. HTMX ainda não foi incluído.
- Os `*_templ.go` gerados vão para o git.
- Testes junto com o código, contra Postgres real (`internal/testebanco`).
  APIs externas ficam atrás de interfaces com falsos.
- Segredos só em variáveis de ambiente; toda variável nova entra no `.env.example`.
