# Produção

Supõe um servidor Linux com Docker Compose, o repositório clonado e um domínio
apontando para ele. O que falta para abrir está em "Lançamento", no `roadmap.md`.

## Configuração

No `.env` do servidor (permissão 600), a partir do `.env.example`:

| Variável | Valor |
|---|---|
| `POSTGRES_PASSWORD` | senha longa, só letras e números |
| `COOKIE_SECURE` | `true` |
| `PROXY_REVERSO` | `true`, com o Caddy abaixo |
| `MOSTRAR_LINKS` | `false` |
| `PAGBANK_AMBIENTE` | `producao` |
| `URL_PUBLICA` | `https://` + domínio |
| `VERSAO` | commit publicado (ver Deploy) |

`PROXY_REVERSO` errado quebra os limites por IP (login e formulário de compra):
`false` atrás do proxy faz todos os visitantes dividirem o mesmo limite; `true`
sem proxy deixa forjar o IP.

O `.env` não entra no backup: guarde uma cópia num gerenciador de senhas.

A aplicação só escuta em `127.0.0.1`. O HTTPS fica com um proxy no servidor,
por exemplo o Caddy, que cuida do certificado e do `X-Forwarded-For`:

```
ingressos.exemplo.com.br {
	reverse_proxy 127.0.0.1:8080
}
```

## Deploy

Fora do horário de pico e nunca perto de um evento.

```sh
scripts/backup.sh                                        # antes de qualquer migration
docker compose logs --no-color app > ~/app-$(date +%F-%H%M).log   # o deploy apaga os logs
git pull --ff-only
sed -i "s/^VERSAO=.*/VERSAO=$(git rev-parse --short HEAD)/" .env
docker compose up -d --build --wait
curl -fsS https://DOMINIO/saude
```

As migrations rodam sozinhas na subida.

### Voltar à versão anterior

Ponha em `VERSAO` o commit anterior e suba sem construir:

```sh
docker image ls cobranca-api        # versões disponíveis
docker compose up -d --no-build --wait
```

Isso volta o código, não o banco: a versão antiga sobe com as migrations novas
aplicadas. Se a migration nova só acrescentou coisas, basta. Se mudou ou apagou
algo que a versão antiga usa, restaure também o backup feito antes do deploy; as
vendas e os pagamentos registrados depois dele se perdem e precisam ser
conferidos com o PagBank.

Não apague a imagem anterior (`docker image prune -a`) até confiar na nova.

## Backup

`scripts/backup.sh` criptografa o banco e envia com o rclone. Guarda 30 dias de
backups diários e 12 meses do primeiro de cada mês. O backup tem CPFs, e-mails e
links de pagamento: por isso a criptografia, e por isso a retenção precisa caber
no prazo de guarda dos dados pessoais.

### Preparar

1. Na **sua máquina**, não no servidor, crie o par de chaves com uma senha:

   ```sh
   gpg --quick-generate-key "backup cobranca" default default never
   gpg --armor --export "backup cobranca" > backup-publica.asc
   gpg --armor --export-secret-keys "backup cobranca" > backup-privada.asc
   ```

   Guarde `backup-privada.asc` e a senha em dois lugares seguros. **Sem elas,
   nenhum backup pode ser aberto.** Só `backup-publica.asc` vai para o servidor.
2. No servidor, instale `gpg` e `rclone` e crie o remoto com `rclone config`.
3. Preencha `BACKUP_DESTINO` (ex.: `drive:cobranca`) e `BACKUP_CHAVE_PUBLICA`
   no `.env` e rode `scripts/backup.sh` uma vez à mão.
4. Agende no `crontab -e`, com o usuário que acessa o Docker:

   ```
   0 3 * * * cd /caminho/cobranca-api && scripts/backup.sh >> $HOME/backup.log 2>&1 && curl -fsS -m 10 URL_DO_MONITOR > /dev/null
   ```

   O `curl` avisa um monitor de tarefas agendadas (ex.: Healthchecks.io), que
   alerta quando o aviso **não** chega. Sem isso, um backup que parou de
   funcionar passa despercebido.

### Testar a restauração

Antes do lançamento e a cada poucos meses, de preferência na sua máquina, com a
chave privada no gpg e o Postgres local no ar (`make banco`):

```sh
rclone copy drive:cobranca/diarios/ARQUIVO.dump.gpg .
scripts/restaurar.sh ARQUIVO.dump.gpg
```

O script cria um banco novo ao lado do atual e mostra quantos eventos, vendas e
pagamentos voltaram: compare com o painel. Depois, apague o banco (o comando
aparece no fim) e o arquivo.

### Restaurar de verdade

No servidor, com a chave privada importada só durante o procedimento:

```sh
docker compose stop app
scripts/restaurar.sh ARQUIVO.dump.gpg      # anote o nome restauracao_...
docker compose exec postgres psql -U cobranca -d postgres \
  -c "ALTER DATABASE cobranca RENAME TO cobranca_antigo" \
  -c "ALTER DATABASE restauracao_AAAAMMDD_HHMMSS RENAME TO cobranca"
docker compose up -d --wait app
gpg --delete-secret-and-public-key "backup cobranca"
```

Antes de subir a aplicação, lembre que ela volta a agir na hora: e-mails que
estavam na fila no momento do backup saem de novo, e os cancelamentos por atraso
rodam. Pagamentos feitos depois do backup precisam ser conferidos com o extrato
do PagBank.

## Portaria

- Crie um usuário por pessoa, com `-papel portaria`, e desative depois do evento:
  `docker compose run --rm app desativar-usuario -email X`.
- A câmera só abre com HTTPS. Teste antes no celular e na internet do local.
- No dia, baixe e imprima a "Lista da portaria (PDF)" na página do evento, o mais
  perto possível da abertura: ela mostra os bloqueios da hora em que foi gerada.

## Monitoramento

- Monitor externo em `https://DOMINIO/saude`: 200 se a aplicação e o banco
  respondem, 503 se o banco não responde.
- Os contêineres voltam sozinhos se caírem ou se o servidor reiniciar. Um
  contêiner "unhealthy", porém, não é reiniciado pelo Docker: quem avisa é o
  monitor.
- Logs: `docker compose logs app`, até 200 MB por contêiner.
- Depois de uma parada, a aplicação recupera o atraso ao subir: calendário,
  inadimplência, links, cancelamentos e pagamentos Pix. Pagamento com cartão só
  chega por webhook: confira no PagBank os do período parado.
