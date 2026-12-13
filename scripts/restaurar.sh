#!/usr/bin/env bash
# Restaura um backup num banco novo, ao lado do atual, e mostra um resumo para
# conferência. Nunca escreve no banco em uso. Precisa da chave privada no gpg.
# Uso: scripts/restaurar.sh ARQUIVO.dump.gpg   (ver docs/producao.md)
set -euo pipefail

falhar() { echo "restaurar: $*" >&2; exit 1; }

[ $# -eq 1 ] || falhar "uso: scripts/restaurar.sh ARQUIVO.dump.gpg"
[ -r "$1" ] || falhar "arquivo não encontrado: $1"
arquivo=$(realpath "$1")
cd "$(dirname "$0")/.."

banco="restauracao_$(date +%Y%m%d_%H%M%S)"
no_postgres() { docker compose exec -T postgres "$@"; }

no_postgres createdb -U cobranca "$banco" </dev/null
if ! gpg --quiet --decrypt "$arquivo" |
	no_postgres pg_restore -U cobranca -d "$banco" --no-owner --exit-on-error; then
	no_postgres dropdb -U cobranca "$banco" </dev/null
	falhar "a restauração falhou; o banco $banco foi apagado"
fi

no_postgres psql -U cobranca -d "$banco" -v ON_ERROR_STOP=1 -P pager=off <<'SQL'
SELECT (SELECT max(version_id) FROM goose_db_version) AS migration,
	(SELECT count(*) FROM eventos) AS eventos,
	(SELECT count(*) FROM vendas) AS vendas,
	(SELECT count(*) FROM parcelas) AS parcelas,
	(SELECT count(*) FROM pagamentos) AS pagamentos,
	(SELECT coalesce(sum(valor_centavos), 0) FROM pagamentos) AS pago_centavos,
	(SELECT max(atualizado_em) AT TIME ZONE 'America/Sao_Paulo' FROM vendas) AS ultima_mudanca_em_venda;
SQL

echo "restaurado em: $banco"
echo "para apagar:   docker compose exec postgres dropdb -U cobranca $banco"
