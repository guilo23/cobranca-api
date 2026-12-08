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
	Quantidade int // todos os ingressos da venda
	ValidoAte  time.Time
	// Na venda do pacote, o 1º titular é o próprio comprador, sem edição
	// (ADR 0012). Nulo na venda de extras.
	PrimeiroTitular *Titular
}

// ADigitar é quantos titulares o comprador digita.
func (f Formulario) ADigitar() int {
	if f.PrimeiroTitular != nil {
		return f.Quantidade - 1
	}
	return f.Quantidade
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
	var tipo venda.Tipo
	var doComprador Titular
	err := s.pool.QueryRow(ctx, `SELECT v.id, v.evento_id, v.nome, v.quantidade, v.formulario_valido_ate,
		v.tipo, c.cpf
		FROM vendas v JOIN clientes c ON c.id = v.cliente_id
		WHERE v.formulario_token_hash = $1 AND v.formulario_valido_ate > $2`,
		hash(token), s.agora()).Scan(&f.VendaID, &eventoID, &f.Comprador, &f.Quantidade, &f.ValidoAte,
		&tipo, &doComprador.CPF)
	if errors.Is(err, pgx.ErrNoRows) {
		return Formulario{}, ErrLinkInvalido
	}
	if err != nil {
		return Formulario{}, err
	}
	if tipo == venda.TipoPacote {
		doComprador.Nome = f.Comprador
		f.PrimeiroTitular = &doComprador
	}
	f.Evento, err = s.eventos.Obter(ctx, eventoID)
	return f, err
}

// EnviarTitulares grava os titulares, consome o token, cria a cobrança e
// deixa a venda aguardando pagamento. Devolve o token do link de pagamento
// da 1ª parcela, cujo e-mail já fica na fila. Com Erros, nada muda e o link do formulário continua valendo.
//
// titulares são os digitados pelo comprador. Na venda do pacote, o 1º
// titular é o comprador e não vem na lista; as chaves de Erros seguem a
// posição na lista digitada.
func (s *Servico) EnviarTitulares(ctx context.Context, token string, digitados []Titular) (linkPagamento string, err error) {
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
		var tipo venda.Tipo
		var comprador Titular
		err = tx.QueryRow(ctx, `SELECT v.quantidade, v.tipo, v.nome, c.cpf
			FROM vendas v JOIN clientes c ON c.id = v.cliente_id
			WHERE v.id = $1 AND v.formulario_token_hash = $2 AND v.formulario_valido_ate > $3`,
			vendaID, h, s.agora()).Scan(&quantidade, &tipo, &comprador.Nome, &comprador.CPF)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLinkInvalido
		}
		if err != nil {
			return err
		}
		titulares, fixos := digitados, 0
		if tipo == venda.TipoPacote {
			titulares, fixos = append([]Titular{comprador}, digitados...), 1
		}

		limpos, erros := conferir(titulares, quantidade, fixos)
		if len(erros) > 0 {
			return erros.deslocar(fixos)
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
			return erros.deslocar(fixos)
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

// deslocar passa as chaves da posição na venda para a posição na lista
// digitada. O erro de um titular fixo (o comprador) vira erro geral.
func (e Erros) deslocar(fixos int) Erros {
	if fixos == 0 {
		return e
	}
	novos := Erros{}
	for chave, msg := range e {
		campo, pos, ok := strings.Cut(chave, ".")
		i, err := strconv.Atoi(pos)
		switch {
		case !ok || err != nil:
			novos[chave] = msg
		case i < fixos && campo == "cpf":
			novos["geral"] = "O seu CPF já é titular de outro ingresso deste evento. Fale com quem fez a sua venda."
		case i < fixos:
			novos["geral"] = "Não foi possível usar os seus dados como titular. Fale com quem fez a sua venda."
		default:
			novos[campo+"."+strconv.Itoa(i-fixos)] = msg
		}
	}
	return novos
}

// conferir normaliza nomes e CPFs e valida o que não depende do banco. Os
// primeiros `fixos` titulares não são digitados pelo comprador.
func conferir(titulares []Titular, quantidade, fixos int) ([]Titular, Erros) {
	erros := Erros{}
	if len(titulares) != quantidade {
		if n := quantidade - fixos; n == 1 {
			erros["geral"] = "Informe o titular."
		} else {
			erros["geral"] = fmt.Sprintf("Informe os %d titulares.", n)
		}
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
