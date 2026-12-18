package cobranca

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/venda"
)

const (
	// Folga mínima entre o 1º pagamento e o vencimento da 2ª parcela (ADR 0011).
	folgaSegundaParcela = 15
	// O link da parcela sai uma semana antes do vencimento (ADR 0008).
	antecedenciaDoLink = 7
	// Depois disso, a venda inadimplente é cancelada sozinha.
	diasAteCancelar = 90
	maxMotivo       = 500
)

// CancelaEm é o dia em que a venda é cancelada sozinha se a parcela em atraso
// mais antiga, com este vencimento, continuar aberta: o 91º dia de atraso.
func CancelaEm(vencimento time.Time) time.Time { return vencimento.AddDate(0, 0, diasAteCancelar+1) }

// Vencimentos devolve as datas (civis, meia-noite UTC) das parcelas 2 a n.
// A 2ª vence no dia escolhido do mês seguinte ao do 1º pagamento (ADR 0006),
// ou um mês depois, se ficaria a menos de 15 dias dele (ADR 0011); as demais
// nos meses seguintes. Dias 29 a 31 caem no último dia dos meses menores.
func Vencimentos(primeiroPagamento time.Time, dia, parcelas int) []time.Time {
	pago := encargos.Data(primeiroPagamento)
	noMes := func(meses int) time.Time {
		inicio := time.Date(pago.Year(), pago.Month()+time.Month(meses), 1, 0, 0, 0, 0, time.UTC)
		ultimo := inicio.AddDate(0, 1, -1).Day()
		return inicio.AddDate(0, 0, min(dia, ultimo)-1)
	}
	primeiro := 1
	if noMes(1).Sub(pago) < folgaSegundaParcela*24*time.Hour {
		primeiro = 2
	}
	var v []time.Time
	for i := range parcelas - 1 {
		v = append(v, noMes(primeiro+i))
	}
	return v
}

// definirVencimentos grava o calendário quando a 1ª parcela está quitada.
// Chame com a venda travada. Não muda vencimentos já gravados.
func definirVencimentos(ctx context.Context, tx pgx.Tx, vendaID int64) error {
	var dia *int
	var parcelas int
	var pago *time.Time
	err := tx.QueryRow(ctx, `SELECT v.dia_pagamento, coalesce(v.parcelas, 1), p.quitada_em
		FROM vendas v JOIN cobrancas c ON c.venda_id = v.id
		JOIN parcelas p ON p.cobranca_id = c.id AND p.numero = 1 WHERE v.id = $1`, vendaID).Scan(&dia, &parcelas, &pago)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (dia == nil || pago == nil || parcelas < 2) {
		return nil
	}
	if err != nil {
		return err
	}
	for i, v := range Vencimentos(*pago, *dia, parcelas) {
		if _, err := tx.Exec(ctx, `UPDATE parcelas p SET vencimento = $3 FROM cobrancas c
			WHERE c.id = p.cobranca_id AND c.venda_id = $1 AND p.numero = $2 AND p.vencimento IS NULL`,
			vendaID, i+2, v); err != nil {
			return err
		}
	}
	return nil
}

// emAtraso é a condição SQL de "a venda v tem parcela vencida e aberta em $1".
const emAtraso = `EXISTS (SELECT 1 FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
	WHERE c.venda_id = v.id AND p.quitada_em IS NULL AND p.vencimento < $1)`

// ProcessarParcelas faz o trabalho diário das parcelas: grava calendários que
// e ingressos que faltam, atualiza inadimplência, cancela aos 90 dias de atraso, gera os links
// que entram na semana do vencimento e alerta o e-mail que não saiu até o
// vencimento. Pode rodar repetida ou em paralelo sem duplicar nada.
func (s *Servico) ProcessarParcelas(ctx context.Context) error {
	hoje := encargos.Data(s.agora())
	return errors.Join(
		s.cadaVenda(ctx, `SELECT DISTINCT c.venda_id FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
			JOIN vendas v ON v.id = c.venda_id
			WHERE p.numero > 1 AND p.vencimento IS NULL AND v.dia_pagamento IS NOT NULL
				AND v.status IN ('parcelando', 'inadimplente')
				AND EXISTS (SELECT 1 FROM parcelas um WHERE um.cobranca_id = c.id AND um.numero = 1
					AND um.quitada_em IS NOT NULL)`, nil, nil, func(tx pgx.Tx, id int64, _ venda.Status) error {
			return definirVencimentos(ctx, tx, id)
		}),
		// Vendas pagas antes de os ingressos existirem no sistema.
		s.cadaVenda(ctx, `SELECT v.id FROM vendas v WHERE v.status IN ('parcelando', 'inadimplente', 'paga')
			AND EXISTS (SELECT 1 FROM titulares t WHERE t.venda_id = v.id AND NOT EXISTS (
				SELECT 1 FROM ingressos i WHERE i.titular_id = t.id AND i.invalidado_em IS NULL))
			ORDER BY v.id`, nil, nil, func(tx pgx.Tx, id int64, st venda.Status) error {
			if !st.Ativa() {
				return nil
			}
			return ingresso.Emitir(ctx, tx, id, s.agora())
		}),
		s.atualizarInadimplencia(ctx, hoje),
		s.cadaVenda(ctx, `SELECT v.id FROM vendas v WHERE v.status = 'inadimplente'
			AND EXISTS (SELECT 1 FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
				WHERE c.venda_id = v.id AND p.quitada_em IS NULL AND p.vencimento < $1::date - $2::int)`,
			[]any{hoje, diasAteCancelar},
			// O aviso de um pagamento feito no prazo pode ter se perdido (servidor
			// fora do ar): consulta o PagBank antes de cancelar. Se a consulta
			// falhar, a venda fica para a próxima execução.
			s.consultarVenda,
			func(tx pgx.Tx, id int64, st venda.Status) error {
				if st != venda.Inadimplente {
					return nil
				}
				return s.cancelarPorAtraso(ctx, tx, id, hoje)
			}),
		s.gerarLinks(ctx, hoje),
		s.alertarSemEmail(ctx, hoje),
	)
}

// cadaVenda roda f, numa transação com a venda travada, para cada venda da
// consulta. Um erro numa venda não impede as outras. antes, se houver, roda
// fora da transação; com erro, f não roda para essa venda.
func (s *Servico) cadaVenda(ctx context.Context, consulta string, args []any,
	antes func(ctx context.Context, vendaID int64) error,
	f func(tx pgx.Tx, vendaID int64, st venda.Status) error) error {
	linhas, err := s.pool.Query(ctx, consulta, args...)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(linhas, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	var erros []error
	for _, id := range ids {
		if antes != nil {
			if err := antes(ctx, id); err != nil {
				erros = append(erros, fmt.Errorf("venda %d: %w", id, err))
				continue
			}
		}
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			st, _, err := travarVenda(ctx, tx, id)
			if err != nil {
				return err
			}
			return f(tx, id, st)
		})
		if err != nil {
			erros = append(erros, fmt.Errorf("venda %d: %w", id, err))
		}
	}
	return errors.Join(erros...)
}

// atualizarInadimplencia: parcela vencida e aberta leva a inadimplente. A
// volta a parcelando acontece no pagamento que quita a última parcela em
// atraso (registrarPagamento). O UPDATE trava só a própria venda.
func (s *Servico) atualizarInadimplencia(ctx context.Context, hoje time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE vendas v SET status = 'inadimplente', atualizado_em = now()
		WHERE v.status = 'parcelando' AND `+emAtraso, hoje)
	return err
}

// gerarLinks cria o link das parcelas que vencem em até 7 dias (ou já
// venceram) e ainda não têm link, e enfileira o e-mail na mesma transação.
func (s *Servico) gerarLinks(ctx context.Context, hoje time.Time) error {
	linhas, err := s.pool.Query(ctx, `SELECT c.venda_id, p.numero FROM parcelas p
		JOIN cobrancas c ON c.id = p.cobranca_id JOIN vendas v ON v.id = c.venda_id
		WHERE p.vencimento IS NOT NULL AND p.quitada_em IS NULL AND p.link_token_hash IS NULL
			AND p.vencimento <= $1::date + $2::int AND v.status IN ('parcelando', 'inadimplente')
		ORDER BY p.vencimento, p.id`, hoje, antecedenciaDoLink)
	if err != nil {
		return err
	}
	type devida struct {
		VendaID int64
		Numero  int
	}
	devidas, err := pgx.CollectRows(linhas, pgx.RowToStructByPos[devida])
	if err != nil {
		return err
	}
	var erros []error
	for _, d := range devidas {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			st, _, err := travarVenda(ctx, tx, d.VendaID)
			if err != nil || !st.Cobravel() {
				return err
			}
			token := rand.Text()
			tag, err := tx.Exec(ctx, `UPDATE parcelas p SET link_token_hash = $3 FROM cobrancas c
				WHERE c.id = p.cobranca_id AND c.venda_id = $1 AND p.numero = $2
					AND p.link_token_hash IS NULL AND p.quitada_em IS NULL`, d.VendaID, d.Numero, hash(token))
			if err != nil || tag.RowsAffected() == 0 { // outra execução já gerou
				return err
			}
			return email.Enfileirar(ctx, tx, email.Pedido{VendaID: d.VendaID, Tipo: email.Pagamento,
				Parcela: d.Numero, Prioridade: email.PrioridadeParcela, Token: token})
		})
		if err != nil {
			erros = append(erros, fmt.Errorf("link da parcela %d da venda %d: %w", d.Numero, d.VendaID, err))
		}
	}
	return errors.Join(erros...)
}

// alertarSemEmail avisa, uma vez por parcela, quando chega o vencimento sem
// que o e-mail do link tenha saído. Marca a parcela e grava o alerta num
// comando só.
func (s *Servico) alertarSemEmail(ctx context.Context, hoje time.Time) error {
	_, err := s.pool.Exec(ctx, `WITH marcadas AS (
			UPDATE parcelas p SET alerta_sem_email_em = $2
			FROM cobrancas c JOIN vendas v ON v.id = c.venda_id
			WHERE c.id = p.cobranca_id AND p.vencimento <= $1 AND p.quitada_em IS NULL
				AND p.alerta_sem_email_em IS NULL AND v.status IN ('parcelando', 'inadimplente')
				AND NOT EXISTS (SELECT 1 FROM emails e WHERE e.venda_id = v.id AND e.tipo = 'pagamento'
					AND e.parcela = p.numero AND e.status = 'enviado')
			RETURNING v.id, p.numero, p.vencimento)
		INSERT INTO alertas (venda_id, mensagem)
		SELECT id, 'O e-mail com o link de pagamento da parcela ' || numero || ', que vence em ' ||
			to_char(vencimento, 'DD/MM/YYYY') || ', não foi enviado a tempo, e o comprador pode não saber que precisa pagar. ' ||
			'O que fazer: veja no topo da página de Alertas se o envio de e-mails está parado, confira o e-mail do ' ||
			'comprador na venda e use "Novo link".' FROM marcadas`,
		hoje, s.agora())
	return err
}

// passouDoPrazo diz se a venda tem parcela aberta com mais de 90 dias de atraso.
func passouDoPrazo(ctx context.Context, tx pgx.Tx, vendaID int64, hoje time.Time) (passou bool, err error) {
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE c.venda_id = $1 AND p.quitada_em IS NULL AND p.vencimento < $2::date - $3::int)`,
		vendaID, hoje, diasAteCancelar).Scan(&passou)
	return passou, err
}

// cancelarPorAtraso cancela a venda cuja parcela aberta mais antiga passou de
// 90 dias de atraso. Com um QR ainda válido (criado na última hora do 90º
// dia), espera ele vencer (ADR 0014). Pagar trava a venda ao criar o QR, e
// aqui ela já está travada: nenhum QR escapa.
func (s *Servico) cancelarPorAtraso(ctx context.Context, tx pgx.Tx, vendaID int64, hoje time.Time) error {
	var numero int
	var vencimento time.Time
	err := tx.QueryRow(ctx, `SELECT p.numero, p.vencimento FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE c.venda_id = $1 AND p.quitada_em IS NULL AND p.vencimento < $2::date - $3::int
		ORDER BY p.vencimento LIMIT 1`, vendaID, hoje, diasAteCancelar).Scan(&numero, &vencimento)
	if errors.Is(err, pgx.ErrNoRows) { // pagou enquanto esperava a trava
		return nil
	}
	if err != nil {
		return err
	}
	var qrValido bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pedidos_pagbank pp
		JOIN parcelas p ON p.id = pp.parcela_id JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE c.venda_id = $1 AND pp.tipo = 'pix' AND pp.qr_texto IS NOT NULL
			AND pp.encerrado_em IS NULL AND pp.valido_ate > $2)`, vendaID, s.agora()).Scan(&qrValido); err != nil {
		return err
	}
	if qrValido {
		return nil
	}
	motivo := fmt.Sprintf("Cancelada automaticamente: a parcela %d, vencida em %s, passou de %d dias de atraso.",
		numero, vencimento.Format("02/01/2006"), diasAteCancelar)
	if err := s.cancelar(ctx, tx, vendaID, motivo); err != nil {
		return err
	}
	return alertar(ctx, tx, vendaID, motivo)
}

// Cancelar encerra a venda por decisão do admin, com motivo (ADR 0003).
func (s *Servico) Cancelar(ctx context.Context, vendaID int64, motivo string) error {
	motivo = strings.Join(strings.Fields(motivo), " ")
	switch {
	case motivo == "":
		return venda.Recusa("Informe o motivo do cancelamento.")
	case len(motivo) > maxMotivo:
		return venda.Recusa("Motivo muito longo.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		st, _, err := travarVenda(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		if !st.Ativa() {
			return venda.Recusa(fmt.Sprintf("Nada foi feito: a venda está %s.", st.Texto()))
		}
		return s.cancelar(ctx, tx, vendaID, motivo)
	})
}

// cancelar muda a venda para cancelada, com a venda já travada: libera as
// vagas e os CPFs (só vendas ativas contam), desliga o formulário e os links
// de pagamento (Pagar recusa venda encerrada), tira os e-mails da fila e avisa
// o comprador. O Checkout aberto é inativado por InativarCheckouts.
//
// Na venda do pacote, as vendas de extras ativas ligadas a ela são canceladas
// junto, cada uma com o próprio e-mail: extra sem pacote não existe (ADR
// 0012). Travar o pacote antes dos extras é a mesma ordem da compra de
// extras, que trava o pacote; assim nenhuma venda de extras escapa.
func (s *Servico) cancelar(ctx context.Context, tx pgx.Tx, vendaID int64, motivo string) error {
	if err := s.cancelarUma(ctx, tx, vendaID, motivo); err != nil {
		return err
	}
	linhas, err := tx.Query(ctx, `SELECT id FROM vendas WHERE venda_pacote_id = $1
		AND status NOT IN ('rejeitada', 'expirada', 'cancelada') ORDER BY id FOR UPDATE`, vendaID)
	if err != nil {
		return err
	}
	extras, err := pgx.CollectRows(linhas, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range extras {
		if err := s.cancelarUma(ctx, tx, id,
			fmt.Sprintf("Cancelada junto com a venda do pacote (#%d): %s", vendaID, motivo)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Servico) cancelarUma(ctx context.Context, tx pgx.Tx, vendaID int64, motivo string) error {
	if _, err := tx.Exec(ctx, `UPDATE vendas SET status = 'cancelada', cancelada_em = $2,
		motivo_cancelamento = $3, formulario_token_hash = NULL, formulario_valido_ate = NULL,
		atualizado_em = now() WHERE id = $1`, vendaID, s.agora(), motivo); err != nil {
		return err
	}
	if err := ingresso.Invalidar(ctx, tx, vendaID, s.agora(), "Venda cancelada."); err != nil {
		return err
	}
	if err := email.Cancelar(ctx, tx, vendaID); err != nil {
		return err
	}
	return email.Enfileirar(ctx, tx, email.Pedido{VendaID: vendaID, Tipo: email.Cancelamento,
		Prioridade: email.PrioridadeAviso})
}

// AgendarParcelas roda ProcessarParcelas ao iniciar e a cada intervalo, até o
// contexto acabar. Só o cancelamento por atraso consulta o PagBank, e só se
// ele estiver configurado.
func (s *Servico) AgendarParcelas(ctx context.Context, intervalo time.Duration) {
	relogio := time.NewTicker(intervalo)
	defer relogio.Stop()
	for {
		if err := s.ProcessarParcelas(ctx); err != nil && ctx.Err() == nil {
			slog.Error("agendador de parcelas", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-relogio.C:
		}
	}
}
