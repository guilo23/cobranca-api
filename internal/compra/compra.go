// Package compra cuida do link de compra e do formulário de compra, por onde
// o comprador registra a própria venda (ADR 0009).
//
// A checagem do limite e das vagas e a criação da venda acontecem na mesma
// transação, com a linha do evento travada antes (evento.Bloquear). Assim dois
// envios simultâneos não passam do limite nem da capacidade.
package compra

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/cpf"
	"github.com/guilo23/cobranca-api/internal/dinheiro"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// Validade do link de compra, contada da geração.
const Validade = 48 * time.Hour

const (
	maxTexto         = 200
	minimoPorParcela = 100 // centavos
)

var (
	// ErrLinkInvalido cobre link desconhecido, expirado, revogado, de evento
	// em rascunho ou fora do período de vendas: o comprador vê uma só mensagem.
	ErrLinkInvalido = errors.New("link de compra indisponível")
	// ErrLinkUsado: o link já gerou uma venda. Costuma ser o mesmo formulário
	// enviado de novo.
	ErrLinkUsado     = errors.New("link de compra já usado")
	ErrNaoEncontrado = errors.New("link de compra não encontrado")
)

// Recusa explica ao admin por que uma ação não foi feita.
type Recusa = venda.Recusa

// Forma é a forma de pagamento escolhida no formulário.
type Forma string

const (
	Cartao       Forma = "cartao"
	PixAVista    Forma = "pix_avista"
	PixParcelado Forma = "pix_parcelado"
)

// Formulario são os textos enviados pelo comprador.
type Formulario struct {
	Nome, CPF, Email, Telefone string
	Quantidade                 string
	Forma                      Forma
	Parcelas, DiaPagamento     string
}

// Erros associa o campo à mensagem; "geral" é a recusa por limite ou vagas.
// Implementa error.
type Erros map[string]string

func (e Erros) Error() string { return "compra recusada" }

func (e Erros) adicionar(campo, msg string) {
	if _, ja := e[campo]; !ja {
		e[campo] = msg
	}
}

// Link é um link de compra como aparece no painel.
type Link struct {
	ID           int64
	EventoID     int64
	Token        string
	Apelido      string
	ValidoAte    time.Time
	RevogadoEm   *time.Time
	UltimaRecusa *string
	RecusadoEm   *time.Time
	CriadoEm     time.Time
	VendaID      *int64
	// O comprador deste link também pode escolher os dias 1 a 4 (ADR 0011).
	PermiteDiasIniciais bool
}

// DiaMinimo é o primeiro dia de pagamento que o comprador pode escolher,
// salvo num link que permite os dias iniciais (ADR 0011).
const DiaMinimo = 5

// Abertura é o que o formulário de compra precisa saber do link.
type Abertura struct {
	Evento    evento.Evento
	DiaMinimo int // 1 ou DiaMinimo
}

func diaMinimo(permiteDiasIniciais bool) int {
	if permiteDiasIniciais {
		return 1
	}
	return DiaMinimo
}

// Situacao resume o link para o painel.
func (l Link) Situacao(agora time.Time) string {
	switch {
	case l.VendaID != nil:
		return "usado"
	case l.RevogadoEm != nil:
		return "revogado"
	case !agora.Before(l.ValidoAte):
		return "expirado"
	}
	return "aberto"
}

type Servico struct {
	pool  *pgxpool.Pool
	agora func() time.Time
}

func Novo(pool *pgxpool.Pool, agora func() time.Time) *Servico {
	return &Servico{pool: pool, agora: agora}
}

// GerarLink cria um link de compra para um evento publicado com vendas abertas
// ou ainda por abrir. Com permiteDiasIniciais, o comprador também pode
// escolher os dias de pagamento 1 a 4.
func (s *Servico) GerarLink(ctx context.Context, eventoID int64, apelido string, permiteDiasIniciais bool) (Link, error) {
	apelido = strings.Join(strings.Fields(apelido), " ")
	if len(apelido) > maxTexto {
		return Link{}, Recusa("Apelido muito longo.")
	}
	var l Link
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		e, err := evento.Bloquear(ctx, tx, eventoID)
		if err != nil {
			return err
		}
		if e.Status != evento.Publicado {
			return Recusa("Publique o evento antes de gerar links de compra.")
		}
		if !s.agora().Before(*e.VendasFim) {
			return Recusa("O período de vendas do evento já terminou.")
		}
		return tx.QueryRow(ctx, `INSERT INTO links_de_compra (evento_id, apelido, valido_ate, permite_dias_iniciais)
			VALUES ($1, $2, $3, $4) RETURNING `+colunasLink, eventoID, apelido, s.agora().Add(Validade),
			permiteDiasIniciais).Scan(destinoLink(&l)...)
	})
	return l, err
}

const colunasLink = `id, evento_id, token::text, apelido, valido_ate, revogado_em, ultima_recusa,
	recusado_em, criado_em, (SELECT v.id FROM vendas v WHERE v.link_de_compra_id = links_de_compra.id),
	permite_dias_iniciais`

func destinoLink(l *Link) []any {
	return []any{&l.ID, &l.EventoID, &l.Token, &l.Apelido, &l.ValidoAte, &l.RevogadoEm,
		&l.UltimaRecusa, &l.RecusadoEm, &l.CriadoEm, &l.VendaID, &l.PermiteDiasIniciais}
}

// ListarLinks devolve os links do evento, dos mais novos para os mais antigos.
func (s *Servico) ListarLinks(ctx context.Context, eventoID int64) ([]Link, error) {
	linhas, err := s.pool.Query(ctx, "SELECT "+colunasLink+
		" FROM links_de_compra WHERE evento_id = $1 ORDER BY links_de_compra.id DESC", eventoID)
	if err != nil {
		return nil, fmt.Errorf("listar links de compra: %w", err)
	}
	return pgx.CollectRows(linhas, func(r pgx.CollectableRow) (Link, error) {
		var l Link
		return l, r.Scan(destinoLink(&l)...)
	})
}

// RevogarLink impede novos envios por um link ainda não usado.
func (s *Servico) RevogarLink(ctx context.Context, linkID int64) (eventoID int64, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var revogado, usado bool
		err := tx.QueryRow(ctx, `SELECT evento_id, revogado_em IS NOT NULL,
			EXISTS (SELECT 1 FROM vendas WHERE link_de_compra_id = links_de_compra.id)
			FROM links_de_compra WHERE id = $1 FOR UPDATE`, linkID).Scan(&eventoID, &revogado, &usado)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNaoEncontrado
		case err != nil:
			return err
		case usado:
			return Recusa("O link já foi usado e não pode ser revogado.")
		case revogado:
			return nil
		}
		_, err = tx.Exec(ctx, "UPDATE links_de_compra SET revogado_em = $2 WHERE id = $1", linkID, s.agora())
		return err
	})
	return eventoID, err
}

var formatoToken = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func normalizar(token string) (string, error) {
	token = strings.ToLower(token)
	if !formatoToken.MatchString(token) {
		return "", ErrLinkInvalido
	}
	return token, nil
}

// situacaoDoLink lê o link e o evento e diz se o formulário pode ser usado.
// Com trava, o evento é bloqueado; quem chama já deve tê-lo bloqueado antes
// de travar o link, na ordem de toda decisão por vaga.
func (s *Servico) situacaoDoLink(ctx context.Context, q pgx.Tx, token string, travar bool) (linkID int64, a Abertura, err error) {
	if token, err = normalizar(token); err != nil {
		return 0, a, err
	}
	consulta := `SELECT id, evento_id, valido_ate, revogado_em IS NOT NULL,
		EXISTS (SELECT 1 FROM vendas WHERE link_de_compra_id = links_de_compra.id), permite_dias_iniciais
		FROM links_de_compra WHERE token = $1::uuid`
	if travar {
		consulta += " FOR UPDATE"
	}
	var eventoID int64
	var validoAte time.Time
	var revogado, usado, diasIniciais bool
	err = q.QueryRow(ctx, consulta, token).Scan(&linkID, &eventoID, &validoAte, &revogado, &usado, &diasIniciais)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, a, ErrLinkInvalido
	case err != nil:
		return 0, a, err
	case usado:
		return 0, a, ErrLinkUsado
	}
	agora := s.agora()
	if revogado || !agora.Before(validoAte) {
		return 0, a, ErrLinkInvalido
	}
	a.DiaMinimo = diaMinimo(diasIniciais)
	if travar {
		a.Evento, err = evento.Bloquear(ctx, q, eventoID)
	} else {
		a.Evento, err = evento.Consultar(ctx, q, eventoID)
	}
	if err != nil {
		return 0, a, err
	}
	e := a.Evento
	if e.Status != evento.Publicado || agora.Before(*e.VendasInicio) || agora.After(*e.VendasFim) {
		return 0, a, ErrLinkInvalido
	}
	return linkID, a, nil
}

// Abrir confere o link e devolve o evento e o dia mínimo, para montar o
// formulário.
func (s *Servico) Abrir(ctx context.Context, token string) (Abertura, error) {
	var a Abertura
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		_, a, err = s.situacaoDoLink(ctx, tx, token, false)
		return err
	})
	return a, err
}

// pedido é um formulário válido em si mesmo; as regras do evento vêm depois.
type pedido struct {
	nome, cpf, email, telefone string
	quantidade                 int
	metodo                     string
	parcelas, diaPagamento     *int
}

var naoDigito = regexp.MustCompile(`\D`)

func interpretar(f Formulario, diaMinimo int) (pedido, Erros) {
	erros := Erros{}
	p := pedido{
		nome:     strings.Join(strings.Fields(f.Nome), " "),
		cpf:      cpf.Limpar(f.CPF),
		email:    strings.TrimSpace(f.Email),
		telefone: strings.Join(strings.Fields(f.Telefone), " "),
	}
	switch {
	case p.nome == "":
		erros.adicionar("nome", "Informe o seu nome.")
	case len(p.nome) > maxTexto:
		erros.adicionar("nome", "Nome muito longo.")
	}
	if !cpf.Valido(p.cpf) {
		erros.adicionar("cpf", "CPF inválido.")
	}
	if a, err := mail.ParseAddress(p.email); err != nil || a.Address != p.email || len(p.email) > maxTexto {
		erros.adicionar("email", "Informe um e-mail válido.")
	}
	if n := len(naoDigito.ReplaceAllString(p.telefone, "")); n < 10 || n > 13 || len(p.telefone) > 30 {
		erros.adicionar("telefone", "Informe o telefone com DDD.")
	}
	inteiro := func(campo, texto string, minimo, maximo int, msg string) *int {
		n, err := strconv.Atoi(strings.TrimSpace(texto))
		if err != nil || n < minimo || n > maximo {
			erros.adicionar(campo, msg)
			return nil
		}
		return &n
	}
	if q := inteiro("quantidade", f.Quantidade, 1, math.MaxInt32, "Informe quantos ingressos, a partir de 1."); q != nil {
		p.quantidade = *q
	}
	um := 1
	switch f.Forma {
	case Cartao:
		p.metodo = "cartao"
	case PixAVista:
		p.metodo, p.parcelas = "pix", &um
	case PixParcelado:
		p.metodo = "pix"
		p.parcelas = inteiro("parcelas", f.Parcelas, 2, 12, "Escolha de 2 a 12 parcelas.")
		p.diaPagamento = inteiro("dia_pagamento", f.DiaPagamento, diaMinimo, 31,
			fmt.Sprintf("Escolha um dia de %d a 31.", diaMinimo))
	default:
		erros.adicionar("forma", "Escolha a forma de pagamento.")
	}
	return p, erros
}

// Comprar cria a venda pendente. Com Erros, nada é criado e o link continua
// valendo; uma recusa por limite ou vagas fica registrada no link.
func (s *Servico) Comprar(ctx context.Context, token string, f Formulario) (vendaID int64, err error) {
	var recusa Erros
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// O evento é travado antes do link, como em toda decisão por vaga.
		token, err := normalizar(token)
		if err != nil {
			return err
		}
		var eventoID int64
		if err := tx.QueryRow(ctx, "SELECT evento_id FROM links_de_compra WHERE token = $1::uuid",
			token).Scan(&eventoID); errors.Is(err, pgx.ErrNoRows) {
			return ErrLinkInvalido
		} else if err != nil {
			return err
		}
		if _, err := evento.Bloquear(ctx, tx, eventoID); err != nil {
			return err
		}
		linkID, a, err := s.situacaoDoLink(ctx, tx, token, true)
		if err != nil {
			return err
		}
		e := a.Evento
		p, erros := interpretar(f, a.DiaMinimo)
		if len(erros) == 0 {
			erros = conferirValor(p, *e.PrecoCentavos)
		}
		if len(erros) > 0 {
			return erros
		}
		if recusa, err = conferirVagas(ctx, tx, e, p); err != nil {
			return err
		}
		if recusa != nil {
			_, err := tx.Exec(ctx, "UPDATE links_de_compra SET ultima_recusa = $2, recusado_em = $3 WHERE id = $1",
				linkID, recusa["geral"], s.agora())
			return err
		}
		vendaID, err = criarVenda(ctx, tx, e, linkID, p)
		return err
	})
	if err == nil && recusa != nil {
		return 0, recusa
	}
	return vendaID, err
}

func conferirValor(p pedido, preco int64) Erros {
	if int64(p.quantidade) > math.MaxInt64/preco {
		return Erros{"quantidade": "Quantidade grande demais."}
	}
	if p.parcelas != nil && preco*int64(p.quantidade)/int64(*p.parcelas) < minimoPorParcela {
		return Erros{"parcelas": "Cada parcela precisa ser de pelo menos " + dinheiro.Reais(minimoPorParcela) + "."}
	}
	return nil
}

// conferirVagas aplica o limite por comprador e a capacidade. A mensagem não
// revela nada de outras vendas além do número que ainda cabe.
func conferirVagas(ctx context.Context, tx pgx.Tx, e evento.Evento, p pedido) (Erros, error) {
	doCPF, err := venda.OcupadasPorCPF(ctx, tx, e.ID, p.cpf, 0)
	if err != nil {
		return nil, err
	}
	ocupadas, err := venda.Ocupadas(ctx, tx, e.ID)
	if err != nil {
		return nil, err
	}
	var motivos []string
	if resta := max(*e.LimitePorComprador-doCPF, 0); p.quantidade > resta {
		motivos = append(motivos, fmt.Sprintf(
			"O limite é de %d ingressos por comprador. Este CPF ainda pode comprar %d.", *e.LimitePorComprador, resta))
	}
	if livres := max(*e.Capacidade-ocupadas, 0); p.quantidade > livres {
		if livres == 0 {
			motivos = append(motivos, "Os ingressos deste evento esgotaram.")
		} else {
			motivos = append(motivos, fmt.Sprintf("Restam apenas %d ingressos para este evento.", livres))
		}
	}
	if len(motivos) == 0 {
		return nil, nil
	}
	return Erros{"geral": strings.Join(motivos, " ")}, nil
}

func criarVenda(ctx context.Context, tx pgx.Tx, e evento.Evento, linkID int64, p pedido) (id int64, err error) {
	var cliente int64
	if err := tx.QueryRow(ctx, `INSERT INTO clientes (cpf, nome, email, telefone) VALUES ($1, $2, $3, $4)
		ON CONFLICT (cpf) DO UPDATE SET nome = excluded.nome, email = excluded.email,
			telefone = excluded.telefone, atualizado_em = now()
		RETURNING id`, p.cpf, p.nome, p.email, p.telefone).Scan(&cliente); err != nil {
		return 0, err
	}
	preco := *e.PrecoCentavos
	err = tx.QueryRow(ctx, `INSERT INTO vendas (evento_id, link_de_compra_id, cliente_id, nome, email, telefone,
		quantidade, preco_unitario_centavos, valor_total_centavos, metodo, parcelas, dia_pagamento)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
		e.ID, linkID, cliente, p.nome, p.email, p.telefone, p.quantidade, preco,
		preco*int64(p.quantidade), p.metodo, p.parcelas, p.diaPagamento).Scan(&id)
	return id, err
}
