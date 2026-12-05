package sincronizacao

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Situacao é o que a tela mostra de cada evento.
type Situacao struct {
	EventoID     int64
	Nome         string
	Publicado    bool
	ExecutadaEm  *time.Time
	Origem       string
	Falha        string
	Novas        int
	Atualizadas  int
	Canceladas   int
	TotalDeVenda int
	Erros        []ErroNaTela
	Alertas      []Alerta
}

type ErroNaTela struct {
	Linha           int
	LinhaID, Motivo string
}

type Alerta struct {
	LinhaID, Mensagem string
	CriadoEm          time.Time
}

// Painel lista os eventos publicados e os que já têm vendas.
func Painel(ctx context.Context, pool *pgxpool.Pool) ([]Situacao, error) {
	linhas, err := pool.Query(ctx, `SELECT e.id, e.nome, e.status = 'publicado', s.executada_em,
		coalesce(s.origem, ''), coalesce(s.falha, ''), coalesce(s.novas, 0), coalesce(s.atualizadas, 0),
		coalesce(s.canceladas, 0), (SELECT count(*) FROM vendas v WHERE v.evento_id = e.id)
		FROM eventos e LEFT JOIN sincronizacoes s ON s.evento_id = e.id
		WHERE e.status = 'publicado' OR EXISTS (SELECT 1 FROM vendas v WHERE v.evento_id = e.id)
		ORDER BY e.id DESC`)
	if err != nil {
		return nil, err
	}
	situacoes, err := pgx.CollectRows(linhas, func(l pgx.CollectableRow) (s Situacao, err error) {
		err = l.Scan(&s.EventoID, &s.Nome, &s.Publicado, &s.ExecutadaEm, &s.Origem, &s.Falha,
			&s.Novas, &s.Atualizadas, &s.Canceladas, &s.TotalDeVenda)
		return s, err
	})
	if err != nil {
		return nil, err
	}
	for i := range situacoes {
		s := &situacoes[i]
		l, err := pool.Query(ctx,
			"SELECT linha, linha_id, motivo FROM erros_de_linha WHERE evento_id = $1 ORDER BY linha", s.EventoID)
		if err != nil {
			return nil, err
		}
		if s.Erros, err = pgx.CollectRows(l, pgx.RowToStructByPos[ErroNaTela]); err != nil {
			return nil, err
		}
		l, err = pool.Query(ctx, `SELECT v.linha_id, a.mensagem, a.criado_em FROM alertas a
			JOIN vendas v ON v.id = a.venda_id WHERE v.evento_id = $1 ORDER BY a.id DESC`, s.EventoID)
		if err != nil {
			return nil, err
		}
		if s.Alertas, err = pgx.CollectRows(l, pgx.RowToStructByPos[Alerta]); err != nil {
			return nil, err
		}
	}
	return situacoes, nil
}
