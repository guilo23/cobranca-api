package aprovacao

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/compra"
	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// CorrigirEmail troca o e-mail do comprador na venda, nas outras vendas ativas
// do mesmo pacote (o pacote e os extras dele) e no cadastro do cliente.
//
// Os e-mails anteriores podem ter ido para outra pessoa: os links enviados e
// os QRs ainda não usados deixam de valer, e outros saem para o endereço novo
// (ADR 0016). Endereço inválido ou igual ao atual devolve Recusa.
//
// Devolve quantos e-mails entraram na fila: nenhum se a venda não tem link
// aberto nem ingresso por usar.
func (s *Servico) CorrigirEmail(ctx context.Context, vendaID int64, novo string) (enfileirados int, err error) {
	novo = strings.TrimSpace(novo)
	if !email.EnderecoValido(novo) {
		return 0, Recusa("Informe um e-mail válido.")
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var eventoID, clienteID, pacoteID int64
		err := tx.QueryRow(ctx, "SELECT evento_id, cliente_id, coalesce(venda_pacote_id, id) FROM vendas WHERE id = $1",
			vendaID).Scan(&eventoID, &clienteID, &pacoteID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNaoEncontrada
		}
		if err != nil {
			return err
		}
		e, err := evento.Bloquear(ctx, tx, eventoID)
		if err != nil {
			return err
		}
		// O pacote antes dos extras, como no cancelamento.
		type ligada struct {
			ID     int64
			Status venda.Status
			Email  string
		}
		linhas, err := tx.Query(ctx, `SELECT id, status, email FROM vendas WHERE id = $1 OR venda_pacote_id = $1
			ORDER BY id FOR UPDATE`, pacoteID)
		if err != nil {
			return err
		}
		ligadas, err := pgx.CollectRows(linhas, pgx.RowToStructByPos[ligada])
		if err != nil {
			return err
		}
		for _, v := range ligadas {
			if v.ID != vendaID {
				continue
			}
			if !v.Status.Ativa() {
				return jaEsta(v.Status)
			}
			if v.Email == novo {
				return Recusa("Nada foi feito: o e-mail é o mesmo.")
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE clientes SET email = $2, atualizado_em = now() WHERE id = $1",
			clienteID, novo); err != nil {
			return err
		}
		for _, v := range ligadas {
			if !v.Status.Ativa() || v.Email == novo {
				continue
			}
			if _, err := tx.Exec(ctx, "UPDATE vendas SET email = $2, atualizado_em = now() WHERE id = $1",
				v.ID, novo); err != nil {
				return err
			}
			// O que ainda está na fila iria para o endereço antigo.
			if err := email.Cancelar(ctx, tx, v.ID); err != nil {
				return err
			}
			if v.Status == venda.AguardandoTitulares {
				if _, err := novoFormulario(ctx, tx, v.ID, email.PrioridadeReenvio); err != nil {
					return err
				}
			}
			if err := compra.TrocarLinkDaLiberacao(ctx, tx, e, v.ID, s.agora()); err != nil {
				return err
			}
			if v.Status.Cobravel() {
				if err := cobranca.TrocarLinks(ctx, tx, v.ID); err != nil {
					return err
				}
			}
			if err := ingresso.Trocar(ctx, tx, v.ID, s.agora(), "E-mail do comprador corrigido."); err != nil {
				return err
			}
			// Os anteriores foram cancelados acima: o que está pendente é novo.
			var n int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM emails WHERE venda_id = $1 AND status = 'pendente'",
				v.ID).Scan(&n); err != nil {
				return err
			}
			enfileirados += n
		}
		return nil
	})
	return enfileirados, err
}
