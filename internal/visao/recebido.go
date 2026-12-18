package visao

import (
	"context"
	"time"
)

// Dia é o recebido num dia (data civil em America/Sao_Paulo).
type Dia struct {
	Data             time.Time // meia-noite UTC do dia, só a data importa
	RecebidoCentavos int64
}

// MaxDiasRecebido limita o período do gráfico de recebido por dia.
const MaxDiasRecebido = 366

// RecebidoPorDia soma o recebido de cada dia, de de a ate (datas civis,
// inclusive), com os dias sem pagamento zerados. O recebido é o mesmo do
// resumo do evento: sem os juros do cartão e descontado o que foi devolvido,
// no dia do pagamento original (a data da devolução não é guardada).
// eventoID zero soma todos os eventos.
func (s *Servico) RecebidoPorDia(ctx context.Context, eventoID int64, de, ate time.Time) ([]Dia, error) {
	rows, err := s.pool.Query(ctx, `SELECT d::date, coalesce(sum(x.valor), 0)::bigint
		FROM generate_series($1::date, $2::date, interval '1 day') d
		LEFT JOIN (SELECT (pg.pago_em AT TIME ZONE 'America/Sao_Paulo')::date AS dia, `+recebido+` AS valor
			FROM pagamentos pg JOIN parcelas p ON p.id = pg.parcela_id JOIN cobrancas c ON c.id = p.cobranca_id
			JOIN vendas w ON w.id = c.venda_id
			WHERE ($3 = 0 OR w.evento_id = $3)
				AND pg.pago_em >= ($1::date - 1) AND pg.pago_em < ($2::date + 2)) x ON x.dia = d::date
		GROUP BY 1 ORDER BY 1`, de.Format(time.DateOnly), ate.Format(time.DateOnly), eventoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var dias []Dia
	for rows.Next() {
		var d Dia
		if err := rows.Scan(&d.Data, &d.RecebidoCentavos); err != nil {
			return nil, err
		}
		dias = append(dias, d)
	}
	return dias, rows.Err()
}
