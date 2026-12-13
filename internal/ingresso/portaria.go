package ingresso

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/cpf"
	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/venda"
)

const (
	// O check-in abre antes e fecha depois do início do evento. Fora disso, a
	// portaria consulta, mas não registra.
	checkInAntes  = 12 * time.Hour
	checkInDepois = 24 * time.Hour
)

// Via é como o ingresso foi achado na portaria.
type Via string

const (
	PorQR  Via = "qr"
	PorCPF Via = "cpf"
)

// Situacao é a resposta da portaria.
type Situacao string

const (
	Liberado    Situacao = "liberado"
	Bloqueado   Situacao = "bloqueado" // parcela em atraso ou devolução não liberada
	Usado       Situacao = "usado"
	Invalido    Situacao = "invalido" // desconhecido, corrigido ou cancelado
	OutroEvento Situacao = "outro_evento"
)

// Entrada é o que a portaria vê de um ingresso: nada de valores nem do
// comprador. Invalido e OutroEvento não trazem o titular.
type Entrada struct {
	Situacao   Situacao
	IngressoID int64
	Titular    string
	CPF        string // mascarado
	UsadoEm    *time.Time
	// Dentro do período de check-in do evento.
	NoPeriodo bool
}

// EventoDaPortaria é um evento com check-in aberto ou por vir.
type EventoDaPortaria struct {
	ID    int64
	Nome  string
	Data  time.Time
	Local string
}

const consultaEventos = `SELECT id, nome, data, local FROM eventos e WHERE data > $1
	AND (status = 'publicado' OR EXISTS (SELECT 1 FROM ingressos i JOIN vendas v ON v.id = i.venda_id
		WHERE v.evento_id = e.id AND i.invalidado_em IS NULL))`

// EventosDaPortaria lista os eventos que ainda aceitam ou vão aceitar
// check-in, do mais próximo ao mais distante.
func (s *Servico) EventosDaPortaria(ctx context.Context) ([]EventoDaPortaria, error) {
	linhas, err := s.pool.Query(ctx, consultaEventos+" ORDER BY data, id", s.agora().Add(-checkInDepois))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(linhas, pgx.RowToStructByPos[EventoDaPortaria])
}

// EventoDaPortaria devolve um evento da lista, ou evento.ErrNaoEncontrado.
func (s *Servico) EventoDaPortaria(ctx context.Context, id int64) (EventoDaPortaria, error) {
	linhas, err := s.pool.Query(ctx, consultaEventos+" AND id = $2", s.agora().Add(-checkInDepois), id)
	if err != nil {
		return EventoDaPortaria{}, err
	}
	e, err := pgx.CollectExactlyOneRow(linhas, pgx.RowToStructByPos[EventoDaPortaria])
	if errors.Is(err, pgx.ErrNoRows) {
		err = evento.ErrNaoEncontrado
	}
	return e, err
}

// bloqueada é a condição SQL de entrada bloqueada da venda v no dia $1. É
// calculada na hora, sem esperar o agendador mudar o status da venda.
const bloqueada = `(v.entrada_bloqueada_em IS NOT NULL OR EXISTS (SELECT 1 FROM parcelas p
	JOIN cobrancas c ON c.id = p.cobranca_id
	WHERE c.venda_id = v.id AND p.quitada_em IS NULL AND p.vencimento < $1))`

const consultaEntrada = `SELECT i.id, v.evento_id, i.invalidado_em IS NOT NULL, ` + bloqueada + `,
		i.usado_em, t.nome, t.cpf, e.data
	FROM ingressos i JOIN titulares t ON t.id = i.titular_id
	JOIN vendas v ON v.id = i.venda_id JOIN eventos e ON e.id = v.evento_id `

// lerEntrada interpreta uma linha de consultaEntrada para a portaria do evento.
func (s *Servico) lerEntrada(linha pgx.Row, eventoID int64) (Entrada, error) {
	var e Entrada
	var doEvento int64
	var invalidado, bloqueado bool
	var doc string
	var data *time.Time
	err := linha.Scan(&e.IngressoID, &doEvento, &invalidado, &bloqueado, &e.UsadoEm, &e.Titular, &doc, &data)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Entrada{Situacao: Invalido}, nil
	case err != nil:
		return Entrada{}, err
	case invalidado: // antes do evento: um ingresso morto não vale em nenhum
		return Entrada{Situacao: Invalido}, nil
	case doEvento != eventoID:
		return Entrada{Situacao: OutroEvento}, nil
	}
	e.CPF = cpf.Mascarar(doc)
	if agora := s.agora(); data != nil {
		e.NoPeriodo = !agora.Before(data.Add(-checkInAntes)) && !agora.After(data.Add(checkInDepois))
	}
	switch {
	case e.UsadoEm != nil:
		e.Situacao = Usado
	case bloqueado:
		e.Situacao = Bloqueado
	default:
		e.Situacao = Liberado
	}
	return e, nil
}

// ConsultarQR procura o ingresso pelo conteúdo do QR. Não registra nada.
func (s *Servico) ConsultarQR(ctx context.Context, eventoID int64, token string) (Entrada, error) {
	// Qualquer QR pode passar pela câmera; o Postgres não aceita estes textos.
	if !utf8.ValidString(token) || strings.ContainsRune(token, 0) {
		return Entrada{Situacao: Invalido}, nil
	}
	return s.lerEntrada(s.pool.QueryRow(ctx, consultaEntrada+"WHERE i.token = $2",
		encargos.Data(s.agora()), strings.TrimSpace(token)), eventoID)
}

// ConsultarCPF procura o ingresso válido do titular no evento. Não registra nada.
func (s *Servico) ConsultarCPF(ctx context.Context, eventoID int64, doc string) (Entrada, error) {
	return s.lerEntrada(s.pool.QueryRow(ctx, consultaEntrada+
		"WHERE t.cpf = $2 AND v.evento_id = $3 AND i.invalidado_em IS NULL",
		encargos.Data(s.agora()), cpf.Limpar(doc), eventoID), eventoID)
}

// RegistrarEntrada faz o check-in, uma vez só. Devolve a entrada como estava
// antes: só houve check-in se ela estiver Liberado e NoPeriodo. Trava a venda
// e depois o ingresso, como o cancelamento e a correção.
func (s *Servico) RegistrarEntrada(ctx context.Context, eventoID, ingressoID, usuarioID int64, via Via) (e Entrada, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM vendas WHERE id = (SELECT venda_id FROM ingressos WHERE id = $1)
			FOR SHARE`, ingressoID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM ingressos WHERE id = $1 FOR UPDATE", ingressoID); err != nil {
			return err
		}
		// Lido depois das travas: vê o check-in, o cancelamento ou o pagamento
		// que acabou de passar.
		e, err = s.lerEntrada(tx.QueryRow(ctx, consultaEntrada+"WHERE i.id = $2",
			encargos.Data(s.agora()), ingressoID), eventoID)
		if err != nil || e.Situacao != Liberado || !e.NoPeriodo {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE ingressos SET usado_em = $2, usado_por = $3, usado_via = $4 WHERE id = $1",
			ingressoID, s.agora(), usuarioID, via)
		return err
	})
	return e, err
}

// CheckIn é um check-in registrado, para o admin desfazer.
type CheckIn struct {
	IngressoID, VendaID int64
	Titular             string
	UsadoEm             time.Time
	UsadoPor            string
	UsadoVia            Via
}

// ObterCheckIn devolve o check-in de um ingresso válido e usado.
func (s *Servico) ObterCheckIn(ctx context.Context, ingressoID int64) (CheckIn, error) {
	linhas, err := s.pool.Query(ctx, `SELECT i.id, i.venda_id, t.nome, i.usado_em, u.nome, i.usado_via
		FROM ingressos i JOIN titulares t ON t.id = i.titular_id JOIN usuarios u ON u.id = i.usado_por
		WHERE i.id = $1 AND i.invalidado_em IS NULL`, ingressoID)
	if err != nil {
		return CheckIn{}, err
	}
	c, err := pgx.CollectExactlyOneRow(linhas, pgx.RowToStructByPos[CheckIn])
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNaoEncontrado
	}
	return c, err
}

const maxMotivo = 500

// DesfazerEntrada devolve ao ingresso o direito de entrar, por decisão do
// admin. O check-in desfeito fica guardado com o motivo.
func (s *Servico) DesfazerEntrada(ctx context.Context, ingressoID, usuarioID int64, motivo string) error {
	motivo = strings.Join(strings.Fields(motivo), " ")
	switch {
	case motivo == "":
		return venda.Recusa("Informe o motivo para desfazer o check-in.")
	case len(motivo) > maxMotivo:
		return venda.Recusa("Motivo muito longo.")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `WITH alvo AS (SELECT id, usado_em, usado_por, usado_via FROM ingressos
				WHERE id = $1 AND usado_em IS NOT NULL AND invalidado_em IS NULL FOR UPDATE)
			INSERT INTO check_ins_desfeitos (ingresso_id, usado_em, usado_por, usado_via, desfeito_em, desfeito_por, motivo)
			SELECT id, usado_em, usado_por, usado_via, $2, $3, $4 FROM alvo`, ingressoID, s.agora(), usuarioID, motivo)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return venda.Recusa("Nada foi feito: este ingresso não tem check-in.")
		}
		_, err = tx.Exec(ctx, "UPDATE ingressos SET usado_em = NULL, usado_por = NULL, usado_via = NULL WHERE id = $1", ingressoID)
		return err
	})
}

// LinhaDaLista é um titular na lista impressa da portaria.
type LinhaDaLista struct {
	Nome, CPF string // CPF mascarado
	Situacao  Situacao
}

// ListaDaPortaria devolve os ingressos válidos do evento, por nome, com a
// situação de agora.
func (s *Servico) ListaDaPortaria(ctx context.Context, eventoID int64) ([]LinhaDaLista, error) {
	linhas, err := s.pool.Query(ctx, consultaEntrada+`WHERE v.evento_id = $2 AND i.invalidado_em IS NULL
		ORDER BY t.nome COLLATE "pt-BR-x-icu", i.id`, encargos.Data(s.agora()), eventoID)
	if err != nil {
		return nil, err
	}
	lista, err := pgx.CollectRows(linhas, func(l pgx.CollectableRow) (LinhaDaLista, error) {
		e, err := s.lerEntrada(l, eventoID)
		return LinhaDaLista{e.Titular, e.CPF, e.Situacao}, err
	})
	if err != nil {
		return nil, fmt.Errorf("lista da portaria: %w", err)
	}
	return lista, nil
}
