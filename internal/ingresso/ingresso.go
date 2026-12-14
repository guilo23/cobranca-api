// Package ingresso emite, corrige, reenvia e invalida os ingressos.
//
// Cada titular tem no máximo um ingresso válido. O QR leva só um token
// aleatório, guardado em texto (ADR 0015). Ordem das travas: evento, venda,
// titular.
package ingresso

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// ErrNaoEncontrado: a venda ou o titular não existe.
var ErrNaoEncontrado = errors.New("ingresso não encontrado")

// Erros associa o campo ("nome" ou "cpf") à mensagem. Implementa error.
type Erros map[string]string

func (e Erros) Error() string { return "titular inválido" }

// Emitir cria o ingresso de cada titular da venda que ainda não tem um válido
// e enfileira um e-mail para cada. Chame com a venda travada e o 1º pagamento
// quitado; repetir não duplica.
func Emitir(ctx context.Context, tx pgx.Tx, vendaID int64, agora time.Time) error {
	linhas, err := tx.Query(ctx, `SELECT t.id FROM titulares t WHERE t.venda_id = $1
		AND NOT EXISTS (SELECT 1 FROM ingressos i WHERE i.titular_id = t.id AND i.invalidado_em IS NULL)
		ORDER BY t.id`, vendaID)
	if err != nil {
		return err
	}
	titulares, err := pgx.CollectRows(linhas, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, t := range titulares {
		if err := emitir(ctx, tx, vendaID, t, agora, email.PrioridadeIngresso); err != nil {
			return err
		}
	}
	return nil
}

func emitir(ctx context.Context, tx pgx.Tx, vendaID, titularID int64, agora time.Time, p email.Prioridade) error {
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO ingressos (venda_id, titular_id, token, emitido_em)
		VALUES ($1, $2, $3, $4) RETURNING id`, vendaID, titularID, rand.Text(), agora).Scan(&id); err != nil {
		return err
	}
	return email.Enfileirar(ctx, tx, email.Pedido{VendaID: vendaID, Tipo: email.Ingresso, IngressoID: id, Prioridade: p})
}

// Invalidar desliga os ingressos válidos da venda cancelada. Chame com a
// venda travada; os e-mails na fila são cancelados por quem cancela a venda.
func Invalidar(ctx context.Context, tx pgx.Tx, vendaID int64, agora time.Time, motivo string) error {
	_, err := tx.Exec(ctx, `UPDATE ingressos SET invalidado_em = $2, motivo_invalidacao = $3
		WHERE venda_id = $1 AND invalidado_em IS NULL`, vendaID, agora, motivo)
	return err
}

// Trocar invalida os ingressos válidos e ainda não usados da venda e emite
// outros, com QRs novos, quando os PDFs podem ter ido para a pessoa errada (ADR
// 0016). Chame com a venda travada.
func Trocar(ctx context.Context, tx pgx.Tx, vendaID int64, agora time.Time, motivo string) error {
	linhas, err := tx.Query(ctx, `UPDATE ingressos SET invalidado_em = $2, motivo_invalidacao = $3
		WHERE venda_id = $1 AND invalidado_em IS NULL AND usado_em IS NULL RETURNING titular_id`, vendaID, agora, motivo)
	if err != nil {
		return err
	}
	titulares, err := pgx.CollectRows(linhas, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	slices.Sort(titulares)
	for _, t := range titulares {
		if err := emitir(ctx, tx, vendaID, t, agora, email.PrioridadeReenvio); err != nil {
			return err
		}
	}
	return nil
}

// Servico são as ações do painel sobre os ingressos.
type Servico struct {
	pool  *pgxpool.Pool
	agora func() time.Time
}

func Novo(pool *pgxpool.Pool, agora func() time.Time) *Servico { return &Servico{pool, agora} }

// Linha é um titular da venda e o ingresso dele.
type Linha struct {
	TitularID  int64
	Nome, CPF  string
	IngressoID *int64 // nulo antes do 1º pagamento ou com a venda cancelada
	UsadoEm    *time.Time
	UsadoPor   *string
	UsadoVia   *Via
	// Último e-mail deste ingresso.
	EmailStatus *string
	EnviadoEm   *time.Time
}

// PodeCorrigir: ingresso usado não muda.
func (l Linha) PodeCorrigir() bool { return l.UsadoEm == nil }

// Listar devolve os titulares da venda, na ordem do formulário.
func (s *Servico) Listar(ctx context.Context, vendaID int64) ([]Linha, error) {
	linhas, err := s.pool.Query(ctx, `SELECT t.id, t.nome, t.cpf, i.id, i.usado_em, u.nome, i.usado_via, m.status, m.enviado_em
		FROM titulares t LEFT JOIN ingressos i ON i.titular_id = t.id AND i.invalidado_em IS NULL
		LEFT JOIN usuarios u ON u.id = i.usado_por
		LEFT JOIN LATERAL (SELECT status, enviado_em FROM emails WHERE ingresso_id = i.id
			ORDER BY id DESC LIMIT 1) m ON true
		WHERE t.venda_id = $1 ORDER BY t.id`, vendaID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(linhas, pgx.RowToStructByPos[Linha])
}

// Titular é o titular a corrigir.
type Titular struct {
	ID        int64
	Nome, CPF string
	// Na venda do pacote, o 1º titular é o comprador: só o nome muda.
	Comprador bool
}

const consultaTitular = `SELECT t.id, t.nome, t.cpf, v.tipo = 'pacote' AND t.cpf = c.cpf
	FROM titulares t JOIN vendas v ON v.id = t.venda_id JOIN clientes c ON c.id = v.cliente_id
	WHERE t.venda_id = $1 AND t.id = $2`

// ObterTitular devolve um titular da venda.
func (s *Servico) ObterTitular(ctx context.Context, vendaID, titularID int64) (Titular, error) {
	return lerTitular(s.pool.QueryRow(ctx, consultaTitular, vendaID, titularID))
}

func lerTitular(linha pgx.Row) (t Titular, err error) {
	err = linha.Scan(&t.ID, &t.Nome, &t.CPF, &t.Comprador)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNaoEncontrado
	}
	return t, err
}

// travar trava o evento e a venda, nessa ordem, e exige a venda ativa.
func travar(ctx context.Context, tx pgx.Tx, vendaID int64) (eventoID int64, err error) {
	err = tx.QueryRow(ctx, "SELECT evento_id FROM vendas WHERE id = $1", vendaID).Scan(&eventoID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNaoEncontrado
	}
	if err != nil {
		return 0, err
	}
	if _, err := evento.Bloquear(ctx, tx, eventoID); err != nil {
		return 0, err
	}
	var st venda.Status
	if err := tx.QueryRow(ctx, "SELECT status FROM vendas WHERE id = $1 FOR UPDATE", vendaID).Scan(&st); err != nil {
		return 0, err
	}
	if !st.Ativa() {
		return 0, venda.Recusa(fmt.Sprintf("Nada foi feito: a venda está %s.", st.Texto()))
	}
	return eventoID, nil
}

// CorrigirTitular muda o nome ou o CPF de um titular. Se o ingresso já foi
// emitido, invalida o QR antigo e envia um PDF com outro. Devolve Erros para
// campos inválidos e venda.Recusa para o que não pode mudar.
func (s *Servico) CorrigirTitular(ctx context.Context, vendaID, titularID int64, nome, doc string) error {
	nome, doc, erroNome, erroCPF := venda.ConferirTitular(nome, doc)
	erros := Erros{}
	if erroNome != "" {
		erros["nome"] = erroNome
	}
	if erroCPF != "" {
		erros["cpf"] = erroCPF
	}
	if len(erros) > 0 {
		return erros
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		eventoID, err := travar(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		t, err := lerTitular(tx.QueryRow(ctx, consultaTitular+" FOR UPDATE OF t", vendaID, titularID))
		if err != nil {
			return err
		}
		if t.Nome == nome && t.CPF == doc {
			return venda.Recusa("Nada foi feito: os dados são os mesmos.")
		}
		// A trava da linha também segura um check-in simultâneo.
		var ingressoID *int64
		var usado *time.Time
		err = tx.QueryRow(ctx, `SELECT id, usado_em FROM ingressos WHERE titular_id = $1 AND invalidado_em IS NULL
			FOR UPDATE`, titularID).Scan(&ingressoID, &usado)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if usado != nil {
			return venda.Recusa("Nada foi feito: este ingresso já foi usado.")
		}
		if t.CPF != doc {
			if t.Comprador {
				return Erros{"cpf": "Este titular é o comprador: o CPF não muda. Com o CPF errado, cancele a venda e venda de novo."}
			}
			usados, err := venda.TitularesEmUso(ctx, tx, eventoID, []string{doc}, vendaID)
			if err != nil {
				return err
			}
			var naVenda bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM titulares WHERE venda_id = $1 AND cpf = $2)",
				vendaID, doc).Scan(&naVenda); err != nil {
				return err
			}
			if naVenda || len(usados) > 0 {
				return Erros{"cpf": "Este CPF já é titular de um ingresso deste evento."}
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE titulares SET nome = $2, cpf = $3 WHERE id = $1", titularID, nome, doc); err != nil {
			return err
		}
		if ingressoID == nil { // ainda sem o 1º pagamento
			return nil
		}
		agora := s.agora()
		if _, err := tx.Exec(ctx, "UPDATE ingressos SET invalidado_em = $2, motivo_invalidacao = $3 WHERE id = $1",
			*ingressoID, agora, fmt.Sprintf("Titular corrigido. Antes: %s, CPF %s.", t.Nome, t.CPF)); err != nil {
			return err
		}
		// Um e-mail do ingresso antigo ainda na fila é descartado na hora do envio.
		return emitir(ctx, tx, vendaID, titularID, agora, email.PrioridadeReenvio)
	})
}

// Reenviar enfileira de novo os PDFs da venda, com os mesmos QRs. Ingresso
// usado fica de fora.
func (s *Servico) Reenviar(ctx context.Context, vendaID int64) (n int, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := travar(ctx, tx, vendaID); err != nil {
			return err
		}
		n, err = reenviar(ctx, tx, `SELECT i.id, i.venda_id FROM ingressos i
			WHERE i.venda_id = $1 AND i.invalidado_em IS NULL AND i.usado_em IS NULL ORDER BY i.id`, vendaID)
		if err == nil && n == 0 {
			err = venda.Recusa("Nada foi feito: esta venda não tem ingressos a enviar.")
		}
		return err
	})
	return n, err
}

// ReenviarDesatualizados enfileira os PDFs que saíram com outra data ou outro
// local do evento. Os QRs não mudam.
func (s *Servico) ReenviarDesatualizados(ctx context.Context, eventoID int64) (n int, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := evento.Bloquear(ctx, tx, eventoID); err != nil {
			return err
		}
		// Trava as vendas; com o evento travado, nenhuma ação do painel corre junto.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM vendas WHERE id IN (SELECT venda_id FROM ingressos)
			AND evento_id = $1 ORDER BY id FOR UPDATE`, eventoID); err != nil {
			return err
		}
		n, err = reenviar(ctx, tx, `SELECT i.id, i.venda_id FROM ingressos i JOIN vendas v ON v.id = i.venda_id
			JOIN eventos e ON e.id = v.evento_id WHERE e.id = $1 AND `+venda.PDFDesatualizado+` ORDER BY i.id`, eventoID)
		if err == nil && n == 0 {
			err = venda.Recusa("Nada foi feito: nenhum PDF enviado está desatualizado.")
		}
		return err
	})
	return n, err
}

func reenviar(ctx context.Context, tx pgx.Tx, consulta string, arg int64) (int, error) {
	type alvo struct{ ID, VendaID int64 }
	linhas, err := tx.Query(ctx, consulta, arg)
	if err != nil {
		return 0, err
	}
	alvos, err := pgx.CollectRows(linhas, pgx.RowToStructByPos[alvo])
	if err != nil {
		return 0, err
	}
	for _, a := range alvos {
		if err := email.Enfileirar(ctx, tx, email.Pedido{VendaID: a.VendaID, Tipo: email.Ingresso,
			IngressoID: a.ID, Prioridade: email.PrioridadeReenvio}); err != nil {
			return 0, err
		}
	}
	return len(alvos), nil
}
