// Package visao reúne as consultas só de leitura do painel: a lista de vendas
// (que substitui a planilha), o detalhe da venda, o resumo dos eventos, os
// inadimplentes e os alertas.
package visao

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/cpf"
	"github.com/guilo23/cobranca-api/internal/venda"
)

// MaxLinhas limita a lista na tela e no CSV.
const MaxLinhas = 2000

// Forma de pagamento, como no formulário de compra.
const (
	Cartao       = "cartao"
	PixAVista    = "pix_avista"
	PixParcelado = "pix_parcelado"
)

// Filtro vem da barra de filtros; campos vazios não filtram.
type Filtro struct {
	EventoID int64
	Status   venda.Status
	Forma    string
	Busca    string // nome, CPF ou e-mail do comprador
}

// Venda é uma linha da lista de vendas.
type Venda struct {
	ID              int64
	EventoID        int64
	Evento          string
	Comprador, CPF  string
	Email, Telefone string
	Quantidade      int // todos os ingressos: pacote e extras
	Tipo            venda.Tipo
	VendaPacoteID   *int64 // só na venda de extras
	Extras          int
	TotalCentavos   int64
	Metodo          string
	Parcelas        *int
	Status          venda.Status
	// Recebido no PagBank, sem os juros do cartão e descontadas as devoluções.
	PagoCentavos int64
	// Parcelas ainda não quitadas de venda ativa, pelo valor nominal.
	EmAbertoCentavos int64
	CriadoEm         time.Time
	ExtrasLiberados  bool // o evento já não tem limite de extras (ADR 0018)
}

// PodeGerarExtras diz se a venda é de um pacote com o 1º pagamento feito,
// que pode receber um link de extras (ADR 0012).
func (v Venda) PodeGerarExtras() bool {
	return venda.PodeGerarExtras(v.Tipo, v.Status, v.ExtrasLiberados)
}

// Forma descreve a forma de pagamento.
func (v Venda) Forma() string {
	switch {
	case v.Metodo == "cartao":
		return "Cartão"
	case v.Parcelas != nil && *v.Parcelas > 1:
		return "Pix em " + strconv.Itoa(*v.Parcelas) + "x"
	}
	return "Pix à vista"
}

// recebido é o que ficou de um pagamento pg: sem os juros do cartão, que são do
// PagBank, e sem o que foi devolvido. A mesma devolução pode ser avisada pelo
// PagBank e registrada pelo admin: vale a maior das duas, não a soma. A
// devolução total inclui os juros, daí o mínimo de zero.
const recebido = `greatest(pg.valor_centavos - pg.juros_centavos - greatest(pg.devolvido_centavos,
	(SELECT coalesce(sum(r.valor_centavos), 0) FROM reembolsos r WHERE r.pagamento_id = pg.id)), 0)`

type Servico struct {
	pool *pgxpool.Pool
}

func Novo(pool *pgxpool.Pool) *Servico { return &Servico{pool} }

// Vendas devolve as vendas do filtro, das mais novas para as mais antigas.
func (s *Servico) Vendas(ctx context.Context, f Filtro) ([]Venda, error) {
	var condicoes []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if f.EventoID != 0 {
		condicoes = append(condicoes, "v.evento_id = "+arg(f.EventoID))
	}
	if f.Status != "" {
		condicoes = append(condicoes, "v.status = "+arg(string(f.Status)))
	}
	switch f.Forma {
	case Cartao:
		condicoes = append(condicoes, "v.metodo = 'cartao'")
	case PixAVista:
		condicoes = append(condicoes, "v.metodo = 'pix' AND v.parcelas = 1")
	case PixParcelado:
		condicoes = append(condicoes, "v.metodo = 'pix' AND v.parcelas > 1")
	}
	if busca := strings.TrimSpace(f.Busca); busca != "" {
		padrao := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(busca) + "%"
		ou := []string{"v.nome ILIKE " + arg(padrao), "v.email ILIKE " + arg(padrao)}
		if digitos := cpf.Limpar(busca); digitos != "" {
			ou = append(ou, "c.cpf LIKE "+arg("%"+digitos+"%"))
		}
		condicoes = append(condicoes, "("+strings.Join(ou, " OR ")+")")
	}
	onde := ""
	if len(condicoes) > 0 {
		onde = "WHERE " + strings.Join(condicoes, " AND ")
	}
	linhas, err := s.pool.Query(ctx, `SELECT v.id, v.evento_id, e.nome, v.nome, c.cpf, v.email, v.telefone,
		v.quantidade, v.tipo, v.venda_pacote_id, v.quantidade_extras,
		v.valor_total_centavos, v.metodo, v.parcelas, v.status,
		coalesce((SELECT sum(`+recebido+`) FROM pagamentos pg
			JOIN parcelas p ON p.id = pg.parcela_id JOIN cobrancas cb ON cb.id = p.cobranca_id
			WHERE cb.venda_id = v.id), 0),
		CASE WHEN v.status IN ('rejeitada', 'expirada', 'cancelada') THEN 0
			ELSE v.valor_total_centavos - coalesce((SELECT sum(p.valor_centavos) FROM parcelas p
				JOIN cobrancas cb ON cb.id = p.cobranca_id
				WHERE cb.venda_id = v.id AND p.quitada_em IS NOT NULL), 0) END,
		v.criado_em, e.extras_liberados_em IS NOT NULL
		FROM vendas v JOIN eventos e ON e.id = v.evento_id JOIN clientes c ON c.id = v.cliente_id
		`+onde+` ORDER BY v.id DESC LIMIT `+strconv.Itoa(MaxLinhas), args...)
	if err != nil {
		return nil, fmt.Errorf("listar vendas: %w", err)
	}
	return pgx.CollectRows(linhas, pgx.RowToStructByPos[Venda])
}

// Alerta é um alerta, como aparece na tela de alertas. Alertas gerais (cota
// e autorização do Gmail) não têm venda.
type Alerta struct {
	ID        int64
	VendaID   *int64
	EventoID  *int64
	Evento    string
	Comprador string
	Mensagem  string
	CriadoEm  time.Time
	// Nulos enquanto o admin não marca como resolvido.
	ResolvidoEm  *time.Time
	ResolvidoPor *string
}

const consultaAlertas = `SELECT a.id, a.venda_id, v.evento_id, coalesce(e.nome, ''),
	coalesce(v.nome, ''), a.mensagem, a.criado_em, a.resolvido_em, u.nome
	FROM alertas a LEFT JOIN usuarios u ON u.id = a.resolvido_por LEFT JOIN vendas v ON v.id = a.venda_id LEFT JOIN eventos e ON e.id = v.evento_id `

// Alertas devolve os alertas em aberto ou os resolvidos, os mais recentes
// primeiro.
func (s *Servico) Alertas(ctx context.Context, resolvidos bool, limite int) ([]Alerta, error) {
	return listar[Alerta](ctx, s, "listar alertas",
		consultaAlertas+"WHERE (a.resolvido_em IS NOT NULL) = $1 ORDER BY a.id DESC LIMIT $2", resolvidos, limite)
}

// listar roda a consulta e lê cada linha num T, na ordem dos campos.
func listar[T any](ctx context.Context, s *Servico, oque, sql string, args ...any) ([]T, error) {
	linhas, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", oque, err)
	}
	r, err := pgx.CollectRows(linhas, pgx.RowToStructByPos[T])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", oque, err)
	}
	return r, nil
}
