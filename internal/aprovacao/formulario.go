package aprovacao

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/cpf"
	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// ErrLinkInvalido cobre token desconhecido, expirado, já usado ou trocado
// por um reenvio: o comprador não precisa saber qual foi o caso.
var ErrLinkInvalido = errors.New("link do formulário inválido ou expirado")

const maxNome = 200

// Formulario é o que o comprador vê ao abrir o link.
type Formulario struct {
	VendaID    int64
	Evento     evento.Evento
	Comprador  string
	Quantidade int
	ValidoAte  time.Time
}

// Titular é o que o comprador digita para cada ingresso.
type Titular struct {
	Nome, CPF string
}

// Erros associa o campo ("nome.0", "cpf.2" ou "geral") à mensagem. Implementa error.
type Erros map[string]string

func (e Erros) Error() string { return "titulares inválidos" }

// AbrirFormulario confere o token e devolve os dados para preencher a tela.
func (s *Servico) AbrirFormulario(ctx context.Context, token string) (Formulario, error) {
	var f Formulario
	var eventoID int64
	err := s.pool.QueryRow(ctx, `SELECT id, evento_id, nome, quantidade, formulario_valido_ate
		FROM vendas WHERE formulario_token_hash = $1 AND formulario_valido_ate > $2`,
		hash(token), s.agora()).Scan(&f.VendaID, &eventoID, &f.Comprador, &f.Quantidade, &f.ValidoAte)
	if errors.Is(err, pgx.ErrNoRows) {
		return Formulario{}, ErrLinkInvalido
	}
	if err != nil {
		return Formulario{}, err
	}
	f.Evento, err = s.eventos.Obter(ctx, eventoID)
	return f, err
}

// EnviarTitulares grava os titulares, consome o token, cria a cobrança e
// deixa a venda aguardando pagamento. Devolve o token do link de pagamento
// da 1ª parcela, cujo e-mail já fica na fila. Com Erros, nada muda e o link do formulário continua valendo.
func (s *Servico) EnviarTitulares(ctx context.Context, token string, titulares []Titular) (linkPagamento string, err error) {
	h := hash(token)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var vendaID int64
		err := tx.QueryRow(ctx, "SELECT id FROM vendas WHERE formulario_token_hash = $1", h).Scan(&vendaID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLinkInvalido
		}
		if err != nil {
			return err
		}
		e, _, err := travar(ctx, tx, vendaID)
		if err != nil {
			return err
		}
		// Relido com as travas: um envio ou reenvio simultâneo pode ter passado antes.
		var quantidade int
		err = tx.QueryRow(ctx, `SELECT quantidade FROM vendas
			WHERE id = $1 AND formulario_token_hash = $2 AND formulario_valido_ate > $3`,
			vendaID, h, s.agora()).Scan(&quantidade)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLinkInvalido
		}
		if err != nil {
			return err
		}

		limpos, erros := conferir(titulares, quantidade)
		if len(erros) > 0 {
			return erros
		}
		cpfs := make([]string, len(limpos))
		for i, t := range limpos {
			cpfs[i] = t.CPF
		}
		usados, err := venda.TitularesEmUso(ctx, tx, e.ID, cpfs, vendaID)
		if err != nil {
			return err
		}
		for i, c := range cpfs {
			for _, u := range usados {
				if c == u {
					// Não diz quem usa o CPF.
					erros["cpf."+strconv.Itoa(i)] = "Este CPF já é titular de um ingresso deste evento."
				}
			}
		}
		if len(erros) > 0 {
			return erros
		}

		for _, t := range limpos {
			if _, err := tx.Exec(ctx, "INSERT INTO titulares (venda_id, nome, cpf) VALUES ($1, $2, $3)",
				vendaID, t.Nome, t.CPF); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE vendas SET status = 'aguardando_pagamento', formulario_token_hash = NULL,
			formulario_valido_ate = NULL, atualizado_em = now() WHERE id = $1`, vendaID)
		if err != nil {
			return err
		}
		// O e-mail do formulário, se ainda estiver na fila, não serve mais.
		if err := email.Cancelar(ctx, tx, vendaID); err != nil {
			return err
		}
		linkPagamento, err = cobranca.Criar(ctx, tx, vendaID)
		return err
	})
	return linkPagamento, err
}

// conferir normaliza nomes e CPFs e valida o que não depende do banco.
func conferir(titulares []Titular, quantidade int) ([]Titular, Erros) {
	erros := Erros{}
	if len(titulares) != quantidade {
		erros["geral"] = fmt.Sprintf("Informe os %d titulares.", quantidade)
		return nil, erros
	}
	limpos := make([]Titular, len(titulares))
	vistos := map[string]bool{}
	for i, t := range titulares {
		n := strconv.Itoa(i)
		nome := strings.Join(strings.Fields(t.Nome), " ")
		switch {
		case nome == "":
			erros["nome."+n] = "Informe o nome."
		case len(nome) > maxNome:
			erros["nome."+n] = "Nome muito longo."
		}
		c := cpf.Limpar(t.CPF)
		switch {
		case !cpf.Valido(c):
			erros["cpf."+n] = "CPF inválido."
		case vistos[c]:
			erros["cpf."+n] = "CPF repetido neste formulário."
		}
		vistos[c] = true
		limpos[i] = Titular{nome, c}
	}
	return limpos, erros
}
