#!/usr/bin/env bash
# Backup do banco: pg_dump criptografado com a chave pública e enviado para
# fora do servidor com o rclone. Guarda 30 dias de backups diários e 12 meses
# do primeiro backup de cada mês. Ver docs/producao.md.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."

falhar() { echo "backup: $*" >&2; exit 1; }

# do_env lê uma variável do .env sem executar o arquivo.
do_env() { [ -f .env ] && sed -n "s/^$1=//p" .env | tail -n 1 || true; }

destino=${BACKUP_DESTINO:-$(do_env BACKUP_DESTINO)}
chave=${BACKUP_CHAVE_PUBLICA:-$(do_env BACKUP_CHAVE_PUBLICA)}
[ -n "$destino" ] || falhar "defina BACKUP_DESTINO (ex.: remoto:pasta)"
[ -n "$chave" ] || falhar "defina BACKUP_CHAVE_PUBLICA"
[ -r "$chave" ] || falhar "chave pública não encontrada: $chave"
destino=${destino%/}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

export TZ=America/Sao_Paulo
nome="cobranca-$(date +%Y-%m-%d-%H%M%S).dump.gpg"

# O dump nunca toca o disco sem criptografia. pipefail: se o pg_dump falhar no
# meio, nada é enviado.
docker compose exec -T postgres pg_dump -U cobranca -d cobranca -Fc |
	gpg --batch --quiet --no-tty --compress-algo none --recipient-file "$chave" --encrypt >"$tmp/$nome"

rclone copyto "$tmp/$nome" "$destino/diarios/$nome"
mes=$(date +%Y-%m)
rclone mkdir "$destino/mensais"
mensais=$(rclone lsf --files-only "$destino/mensais")
if ! grep -q "^cobranca-$mes-" <<<"$mensais"; then
	rclone copyto "$tmp/$nome" "$destino/mensais/$nome"
fi

# A limpeza só acontece depois do envio e só toca nos arquivos deste script. A
# idade vem da data no nome.
limpar() { # pasta, data de corte
	local lista arquivo data
	lista=$(rclone lsf --files-only "$destino/$1")
	while read -r arquivo; do
		[[ $arquivo =~ ^cobranca-([0-9]{4}-[0-9]{2}-[0-9]{2})-[0-9]{6}\.dump\.gpg$ ]] || continue
		data=${BASH_REMATCH[1]}
		if [[ $data < $2 ]]; then
			rclone deletefile "$destino/$1/$arquivo"
			echo "apagado: $1/$arquivo"
		fi
	done <<<"$lista"
}
limpar diarios "$(date -d '30 days ago' +%Y-%m-%d)"
limpar mensais "$(date -d "$mes-01 12 months ago" +%Y-%m-%d)"

echo "backup enviado: $destino/diarios/$nome"
