// Package alerta encerra os alertas do painel. Quem os cria é cada pacote, na
// transação do que aconteceu.
package alerta

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNaoEncontrado: o alerta não existe.
var ErrNaoEncontrado = errors.New("alerta não encontrado")

// Resolver marca o alerta como resolvido, com quem e quando, e devolve a
// venda dele, se houver. Repetir não muda o primeiro registro.
func Resolver(ctx context.Context, pool *pgxpool.Pool, id, usuarioID int64, agora time.Time) (vendaID *int64, err error) {
	err = pool.QueryRow(ctx, `UPDATE alertas SET resolvido_por = coalesce(resolvido_por, $2),
		resolvido_em = coalesce(resolvido_em, $3) WHERE id = $1 RETURNING venda_id`, id, usuarioID, agora).Scan(&vendaID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNaoEncontrado
	}
	return vendaID, err
}
