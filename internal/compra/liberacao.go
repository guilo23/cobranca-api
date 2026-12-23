package compra

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// Liberação do limite de extras (ADR 0018): tira o limite por comprador de um
// evento com vagas sobrando e manda um link de extras a quem já tem o pacote
// com o 1º pagamento feito. Não volta.

// comPrimeiroPagamento são os pacotes que recebem o link da liberação.
const comPrimeiroPagamento = "tipo = 'pacote' AND status IN ('parcelando', 'paga', 'inadimplente')"

// ImpedimentoDaLiberacao diz por que os extras do evento não podem ser
// liberados agora, como parte de uma frase; vazio se podem.
func ImpedimentoDaLiberacao(e evento.Evento, livres int, agora time.Time) string {
	switch {
	case e.ExtrasLiberadosEm != nil:
		return "eles já foram liberados"
	case e.Status != evento.Publicado:
		return "o evento não está publicado"
	case agora.Before(*e.VendasInicio):
		return "as vendas do evento ainda não abriram"
	case !agora.Before(*e.VendasFim):
		return "as vendas do evento já terminaram"
	case livres <= 0:
		return "não há vagas sobrando"
	}
	return ""
}

// livres conta as vagas do evento, já travado; 0 sem capacidade definida.
func livres(ctx context.Context, q venda.Consulta, e evento.Evento) (int, error) {
	if e.Capacidade == nil {
		return 0, nil
	}
	ocupadas, err := venda.Ocupadas(ctx, q, e.ID)
	return max(*e.Capacidade-ocupadas, 0), err
}

// CompradoresDaLiberacao conta quem receberia o e-mail com o link de extras.
func (s *Servico) CompradoresDaLiberacao(ctx context.Context, eventoID int64) (n int, err error) {
	err = s.pool.QueryRow(ctx, "SELECT count(*) FROM vendas WHERE evento_id = $1 AND "+comPrimeiroPagamento,
		eventoID).Scan(&n)
	return n, err
}

// LiberarExtras libera na hora e devolve quantos e-mails entraram na fila.
func (s *Servico) LiberarExtras(ctx context.Context, eventoID int64) (enviados int, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		e, err := evento.Bloquear(ctx, tx, eventoID)
		if err != nil {
			return err
		}
		vagas, err := livres(ctx, tx, e)
		if err != nil {
			return err
		}
		if m := ImpedimentoDaLiberacao(e, vagas, s.agora()); m != "" {
			return Recusa("Os extras não foram liberados: " + m + ".")
		}
		enviados, err = s.liberar(ctx, tx, e)
		return err
	})
	return enviados, err
}

// liberar tira o limite e enfileira os links, com o evento já travado.
func (s *Servico) liberar(ctx context.Context, tx pgx.Tx, e evento.Evento) (int, error) {
	if _, err := tx.Exec(ctx, `UPDATE eventos SET extras_liberados_em = $2, liberar_extras_dias = NULL,
		atualizado_em = now() WHERE id = $1`, e.ID, s.agora()); err != nil {
		return 0, err
	}
	linhas, err := tx.Query(ctx, "SELECT id FROM vendas WHERE evento_id = $1 AND "+comPrimeiroPagamento+
		" ORDER BY id FOR UPDATE", e.ID)
	if err != nil {
		return 0, err
	}
	vendas, err := pgx.CollectRows(linhas, pgx.RowTo[int64])
	if err != nil {
		return 0, err
	}
	for _, id := range vendas {
		if err := enviarLinkDaLiberacao(ctx, tx, e, id, email.PrioridadeLiberacao); err != nil {
			return 0, err
		}
	}
	return len(vendas), nil
}

// enviarLinkDaLiberacao gera o link que vale até o fim das vendas e enfileira o
// e-mail, com o evento e a venda do pacote já travados.
func enviarLinkDaLiberacao(ctx context.Context, tx pgx.Tx, e evento.Evento, vendaPacoteID int64, p email.Prioridade) error {
	var token string
	if err := tx.QueryRow(ctx, `INSERT INTO links_de_compra (evento_id, valido_ate, venda_pacote_id, ate_fim_das_vendas)
		VALUES ($1, $2, $3, true) RETURNING token::text`, e.ID, *e.VendasFim, vendaPacoteID).Scan(&token); err != nil {
		return err
	}
	return email.Enfileirar(ctx, tx, email.Pedido{VendaID: vendaPacoteID, Tipo: email.Extras, Prioridade: p, Token: token})
}

// TrocarLinkDaLiberacao revoga o link da liberação ainda não usado do pacote e
// envia outro, para a correção do e-mail (ADR 0016). Sem link em aberto, não
// faz nada. Os links que o admin copiou e enviou à mão não mudam. O evento e a
// venda já estão travados.
func TrocarLinkDaLiberacao(ctx context.Context, tx pgx.Tx, e evento.Evento, vendaPacoteID int64, agora time.Time) error {
	if e.VendasFim == nil || !agora.Before(*e.VendasFim) {
		return nil
	}
	tag, err := tx.Exec(ctx, `UPDATE links_de_compra SET revogado_em = $2
		WHERE venda_pacote_id = $1 AND ate_fim_das_vendas AND revogado_em IS NULL
			AND NOT EXISTS (SELECT 1 FROM vendas WHERE link_de_compra_id = links_de_compra.id)`, vendaPacoteID, agora)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return enviarLinkDaLiberacao(ctx, tx, e, vendaPacoteID, email.PrioridadeReenvio)
}

// ProgramarLiberacao marca a liberação para `dias` antes do evento, às 9h.
// Repetir muda a programação.
func (s *Servico) ProgramarLiberacao(ctx context.Context, eventoID int64, dias int) error {
	if dias < 1 || dias > 365 {
		return Recusa("Informe quantos dias antes do evento, de 1 a 365.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		e, err := evento.Bloquear(ctx, tx, eventoID)
		if err != nil {
			return err
		}
		vagas, err := livres(ctx, tx, e)
		if err != nil {
			return err
		}
		if e.LiberarExtrasDias != nil {
			vagas = 1 // mudar uma programação não depende das vagas de agora
		}
		agora := s.agora()
		if m := ImpedimentoDaLiberacao(e, vagas, agora); m != "" {
			return Recusa("A liberação dos extras não foi programada: " + m + ".")
		}
		quando := evento.HoraDaLiberacao(*e.Data, dias)
		texto := quando.Format("02/01/2006 às 15:04")
		switch {
		case !quando.After(agora):
			return Recusa("A liberação cairia em " + texto + ", que já passou. Escolha menos dias ou libere agora.")
		case !quando.Before(*e.VendasFim):
			return Recusa("A liberação cairia em " + texto + ", depois do fim das vendas. Escolha mais dias ou mude o fim das vendas.")
		}
		_, err = tx.Exec(ctx, "UPDATE eventos SET liberar_extras_dias = $2, atualizado_em = now() WHERE id = $1", e.ID, dias)
		return err
	})
}

// CancelarLiberacao desfaz a programação que ainda não aconteceu.
func (s *Servico) CancelarLiberacao(ctx context.Context, eventoID int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		e, err := evento.Bloquear(ctx, tx, eventoID)
		if err != nil {
			return err
		}
		if e.ExtrasLiberadosEm != nil {
			return Recusa("Não dá mais para cancelar: os extras já foram liberados.")
		}
		return desprogramar(ctx, tx, e.ID)
	})
}

func desprogramar(ctx context.Context, tx pgx.Tx, eventoID int64) error {
	_, err := tx.Exec(ctx, "UPDATE eventos SET liberar_extras_dias = NULL, atualizado_em = now() WHERE id = $1", eventoID)
	return err
}

// ProcessarLiberacoes faz as liberações programadas cuja hora chegou, também
// as que atrasaram com o servidor fora do ar. A que não puder acontecer é
// encerrada com um alerta. Um evento com erro não impede os outros.
func (s *Servico) ProcessarLiberacoes(ctx context.Context) error {
	linhas, err := s.pool.Query(ctx, "SELECT id FROM eventos WHERE liberar_extras_dias IS NOT NULL ORDER BY id")
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(linhas, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	var erros []error
	for _, id := range ids {
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return s.processarLiberacao(ctx, tx, id) }); err != nil {
			erros = append(erros, fmt.Errorf("evento %d: %w", id, err))
		}
	}
	return errors.Join(erros...)
}

func (s *Servico) processarLiberacao(ctx context.Context, tx pgx.Tx, eventoID int64) error {
	// Relê com a trava: a programação pode ter mudado ou já ter acontecido.
	e, err := evento.Bloquear(ctx, tx, eventoID)
	if err != nil {
		return err
	}
	agora := s.agora()
	quando := e.LiberacaoProgramada()
	if quando == nil || quando.After(agora) {
		return nil
	}
	vagas, err := livres(ctx, tx, e)
	if err != nil {
		return err
	}
	m := ImpedimentoDaLiberacao(e, vagas, agora)
	if m == "" {
		_, err := s.liberar(ctx, tx, e)
		return err
	}
	if err := desprogramar(ctx, tx, e.ID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO alertas (mensagem) VALUES ($1)", fmt.Sprintf(
		"A liberação dos extras de %s, programada para %s, não aconteceu porque %s. O limite por comprador continua "+
			"valendo e nenhum e-mail foi enviado. O que fazer: se ainda quiser liberar, use \"Liberar extras\" na página "+
			"do evento quando isso mudar.", e.Nome, quando.Format("02/01/2006 às 15:04"), m))
	return err
}

// AgendarLiberacoes roda ProcessarLiberacoes ao iniciar e a cada intervalo,
// até o contexto acabar.
func (s *Servico) AgendarLiberacoes(ctx context.Context, intervalo time.Duration) {
	relogio := time.NewTicker(intervalo)
	defer relogio.Stop()
	for {
		if err := s.ProcessarLiberacoes(ctx); err != nil && ctx.Err() == nil {
			slog.Error("liberação programada dos extras", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-relogio.C:
		}
	}
}
