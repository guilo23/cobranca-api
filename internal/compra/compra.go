// Package compra cuida do link de compra e do formulário de compra, por onde
// o comprador registra a própria venda (ADR 0009).
//
// O link de compra vende o pacote do evento, com ou sem ingressos extras; o
// link de extras, preso à venda de um pacote, vende só extras (ADR 0012).
//
// A checagem do pacote por CPF, do limite de extras e das vagas e a criação
// da venda acontecem na mesma transação, com a linha do evento travada antes
// (evento.Bloquear). Assim dois envios simultâneos não compram dois pacotes nem
// passam do limite ou da capacidade.
package compra

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/cpf"
	"github.com/guilo23/cobranca-api/internal/dinheiro"
	"github.com/guilo23/cobranca-api/internal/email"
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

// Formulario são os textos enviados pelo comprador. No link de extras, só
// Extras, Forma, Parcelas e DiaPagamento contam: o comprador já é conhecido.
type Formulario struct {
	Nome, CPF, Email, Telefone string
	QuerExtras                 bool   // caixa "Quero ingressos extras" (só no pacote)
	Extras                     string // quantidade de ingressos extras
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
	// Só no link de extras: a venda do pacote e o nome do comprador nela.
	VendaPacoteID *int64
	Comprador     *string
}

// DiaMinimo é o primeiro dia de pagamento que o comprador pode escolher,
// salvo num link que permite os dias iniciais (ADR 0011).
const DiaMinimo = 5

// Abertura é o que o formulário de compra precisa saber do link.
type Abertura struct {
	Evento    evento.Evento
	DiaMinimo int // 1 ou DiaMinimo
	// Link de extras: o formulário pede só os extras e a forma de pagamento.
	Extras    bool
	Comprador string // primeiro nome do comprador, só no link de extras
	pacote    pacote
}

// pacote é a venda do pacote de um link de extras.
type pacote struct {
	vendaID, clienteID int64
	cpf                string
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

// GerarLinkDeExtras cria um link de extras para a venda de um pacote ativo
// com o 1º pagamento feito (venda.PodeGerarExtras). O link fica preso à venda do
// pacote e, por ela, ao CPF e ao evento.
func (s *Servico) GerarLinkDeExtras(ctx context.Context, vendaPacoteID int64, permiteDiasIniciais bool) (Link, error) {
	var l Link
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var eventoID int64
		err := tx.QueryRow(ctx, "SELECT evento_id FROM vendas WHERE id = $1", vendaPacoteID).Scan(&eventoID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNaoEncontrado
		} else if err != nil {
			return err
		}
		e, err := evento.Bloquear(ctx, tx, eventoID)
		if err != nil {
			return err
		}
		var tipo venda.Tipo
		var st venda.Status
		if err := tx.QueryRow(ctx, "SELECT tipo, status FROM vendas WHERE id = $1 FOR UPDATE",
			vendaPacoteID).Scan(&tipo, &st); err != nil {
			return err
		}
		switch {
		case tipo != venda.TipoPacote:
			return Recusa("O link de extras é gerado a partir da venda do pacote.")
		case !venda.PodeGerarExtras(tipo, st, e.ExtrasLiberadosEm != nil):
			return Recusa(fmt.Sprintf("O link de extras só é gerado para pacote com o 1º pagamento feito (parcelando ou paga); a venda está %s.", st.Texto()))
		case e.Status != evento.Publicado:
			return Recusa("Publique o evento antes de gerar links de extras.")
		case !s.agora().Before(*e.VendasFim):
			return Recusa("O período de vendas do evento já terminou.")
		}
		return tx.QueryRow(ctx, `INSERT INTO links_de_compra (evento_id, valido_ate, permite_dias_iniciais, venda_pacote_id)
			VALUES ($1, $2, $3, $4) RETURNING `+colunasLink, eventoID, s.agora().Add(Validade),
			permiteDiasIniciais, vendaPacoteID).Scan(destinoLink(&l)...)
	})
	return l, err
}

// O link da liberação acompanha o fim das vendas do evento.
const colunasLink = `id, evento_id, token::text, apelido,
	CASE WHEN ate_fim_das_vendas THEN coalesce((SELECT e.vendas_fim FROM eventos e WHERE e.id = evento_id), valido_ate)
		ELSE valido_ate END, revogado_em, ultima_recusa,
	recusado_em, criado_em, (SELECT v.id FROM vendas v WHERE v.link_de_compra_id = links_de_compra.id),
	permite_dias_iniciais, venda_pacote_id,
	(SELECT v.nome FROM vendas v WHERE v.id = links_de_compra.venda_pacote_id)`

func destinoLink(l *Link) []any {
	return []any{&l.ID, &l.EventoID, &l.Token, &l.Apelido, &l.ValidoAte, &l.RevogadoEm,
		&l.UltimaRecusa, &l.RecusadoEm, &l.CriadoEm, &l.VendaID, &l.PermiteDiasIniciais,
		&l.VendaPacoteID, &l.Comprador}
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

// ObterLink devolve um link de compra ou de extras pelo id.
func (s *Servico) ObterLink(ctx context.Context, linkID int64) (Link, error) {
	var l Link
	err := s.pool.QueryRow(ctx, "SELECT "+colunasLink+" FROM links_de_compra WHERE id = $1", linkID).Scan(destinoLink(&l)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, ErrNaoEncontrado
	}
	return l, err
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
		EXISTS (SELECT 1 FROM vendas WHERE link_de_compra_id = links_de_compra.id), permite_dias_iniciais,
		venda_pacote_id, ate_fim_das_vendas
		FROM links_de_compra WHERE token = $1::uuid`
	if travar {
		consulta += " FOR UPDATE"
	}
	var eventoID int64
	var validoAte time.Time
	var revogado, usado, diasIniciais, ateOFim bool
	var vendaPacote *int64
	err = q.QueryRow(ctx, consulta, token).Scan(&linkID, &eventoID, &validoAte, &revogado, &usado,
		&diasIniciais, &vendaPacote, &ateOFim)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, a, ErrLinkInvalido
	case err != nil:
		return 0, a, err
	case usado:
		return 0, a, ErrLinkUsado
	}
	agora := s.agora()
	// O da liberação vale até o fim das vendas, conferido abaixo com o evento.
	if revogado || !ateOFim && !agora.Before(validoAte) {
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
	if vendaPacote != nil {
		if err := lerPacote(ctx, q, *vendaPacote, travar, &a); err != nil {
			return 0, a, err
		}
	}
	return linkID, a, nil
}

// lerPacote confere que a venda do pacote do link de extras continua ativa.
// Com trava, a venda do pacote fica travada (depois do evento e do link): um
// cancelamento simultâneo espera e cancela também a venda de extras criada.
func lerPacote(ctx context.Context, q pgx.Tx, vendaID int64, travar bool, a *Abertura) error {
	consulta := `SELECT v.cliente_id, c.cpf, v.nome, v.status FROM vendas v
		JOIN clientes c ON c.id = v.cliente_id WHERE v.id = $1`
	if travar {
		consulta += " FOR UPDATE OF v"
	}
	var nome string
	var st venda.Status
	a.pacote.vendaID = vendaID
	if err := q.QueryRow(ctx, consulta, vendaID).Scan(&a.pacote.clienteID, &a.pacote.cpf, &nome, &st); err != nil {
		return err
	}
	if !st.Ativa() {
		return ErrLinkInvalido
	}
	a.Extras = true
	a.Comprador, _, _ = strings.Cut(nome, " ")
	return nil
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
	extras                     int
	metodo                     string
	parcelas, diaPagamento     *int
}

var naoDigito = regexp.MustCompile(`\D`)

// interpretar lê o formulário. No link de extras (a.Extras), os dados do
// comprador vêm do pacote e só os extras e a forma de pagamento são lidos.
func interpretar(f Formulario, a Abertura) (pedido, Erros) {
	erros := Erros{}
	inteiro := func(campo, texto string, minimo, maximo int, msg string) *int {
		n, err := strconv.Atoi(strings.TrimSpace(texto))
		if err != nil || n < minimo || n > maximo {
			erros.adicionar(campo, msg)
			return nil
		}
		return &n
	}
	var p pedido
	if a.Extras {
		p.cpf = a.pacote.cpf
		if n := inteiro("extras", f.Extras, 1, math.MaxInt32, "Informe quantos ingressos extras, a partir de 1."); n != nil {
			p.extras = *n
		}
	} else {
		p = interpretarComprador(f, erros)
		if f.QuerExtras {
			if n := inteiro("extras", f.Extras, 1, math.MaxInt32, "Informe quantos ingressos extras, a partir de 1."); n != nil {
				p.extras = *n
			}
		}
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
		p.diaPagamento = inteiro("dia_pagamento", f.DiaPagamento, a.DiaMinimo, 31,
			fmt.Sprintf("Escolha um dia de %d a 31.", a.DiaMinimo))
	default:
		erros.adicionar("forma", "Escolha a forma de pagamento.")
	}
	return p, erros
}

// interpretarComprador lê os dados do comprador do formulário do pacote.
func interpretarComprador(f Formulario, erros Erros) pedido {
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
	if !email.EnderecoValido(p.email) {
		erros.adicionar("email", "Informe um e-mail válido.")
	}
	if n := len(naoDigito.ReplaceAllString(p.telefone, "")); n < 10 || n > 13 || len(p.telefone) > 30 {
		erros.adicionar("telefone", "Informe o telefone com DDD.")
	}
	return p
}

// Comprar cria a venda pendente: do pacote, pelo link de compra, ou só de
// extras, pelo link de extras. Com Erros, nada é criado e o link continua
// valendo; uma recusa por pacote, limite ou vagas fica registrada no link.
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
		precos := e.Precos()
		if a.Extras {
			precos = precos.SoExtras()
		}
		p, erros := interpretar(f, a)
		if len(erros) == 0 {
			erros = conferirValor(p, precos)
		}
		if len(erros) > 0 {
			return erros
		}
		if recusa, err = conferirVagas(ctx, tx, e, a, precos, p); err != nil {
			return err
		}
		if recusa != nil {
			_, err := tx.Exec(ctx, "UPDATE links_de_compra SET ultima_recusa = $2, recusado_em = $3 WHERE id = $1",
				linkID, recusa["geral"], s.agora())
			return err
		}
		vendaID, err = criarVenda(ctx, tx, e.ID, linkID, a, precos, p)
		return err
	})
	if err == nil && recusa != nil {
		return 0, recusa
	}
	return vendaID, err
}

func conferirValor(p pedido, precos venda.Precos) Erros {
	total, err := precos.Total(p.extras)
	if err != nil {
		return Erros{"extras": "Quantidade grande demais."}
	}
	if p.parcelas != nil && total/int64(*p.parcelas) < minimoPorParcela {
		return Erros{"parcelas": "Cada parcela precisa ser de pelo menos " + dinheiro.Reais(minimoPorParcela) + "."}
	}
	return nil
}

// MsgJaTemPacote recusa o segundo pacote do mesmo CPF no evento.
const MsgJaTemPacote = "Este CPF já tem o pacote deste evento. Para comprar ingressos extras, fale com quem enviou o link."

// conferirVagas aplica o pacote único por CPF, o limite de extras (até ser
// liberado) e a capacidade. A mensagem não revela nada de outras vendas além do número que
// ainda cabe (e, no pacote, que o CPF já tem um: ADR 0012).
func conferirVagas(ctx context.Context, tx pgx.Tx, e evento.Evento, a Abertura, precos venda.Precos, p pedido) (Erros, error) {
	if !a.Extras {
		tem, err := venda.TemPacote(ctx, tx, e.ID, p.cpf)
		if err != nil {
			return nil, err
		}
		if tem {
			return Erros{"geral": MsgJaTemPacote}, nil
		}
	}
	var motivos []string
	if p.extras > 0 && e.ExtrasLiberadosEm == nil {
		doCPF, err := venda.ExtrasPorCPF(ctx, tx, e.ID, p.cpf)
		if err != nil {
			return nil, err
		}
		if resta := max(*e.LimitePorComprador-doCPF, 0); p.extras > resta {
			motivos = append(motivos, fmt.Sprintf(
				"O limite é de %d ingressos extras por comprador. Este CPF ainda pode comprar %d.",
				*e.LimitePorComprador, resta))
		}
	}
	ocupadas, err := venda.Ocupadas(ctx, tx, e.ID)
	if err != nil {
		return nil, err
	}
	if livres := max(*e.Capacidade-ocupadas, 0); precos.Ingressos(p.extras) > livres {
		switch {
		case livres == 0:
			motivos = append(motivos, "Os ingressos deste evento esgotaram.")
		case !a.Extras && livres < precos.IngressosNoPacote:
			motivos = append(motivos, fmt.Sprintf(
				"Restam apenas %d ingressos para este evento, menos que os %d do pacote.", livres, precos.IngressosNoPacote))
		case !a.Extras && livres == precos.IngressosNoPacote:
			motivos = append(motivos, fmt.Sprintf(
				"Restam apenas %d ingressos para este evento: só o pacote, sem extras.", livres))
		case !a.Extras:
			motivos = append(motivos, fmt.Sprintf(
				"Restam apenas %d ingressos para este evento: o pacote e até %d extras.", livres, livres-precos.IngressosNoPacote))
		default:
			motivos = append(motivos, fmt.Sprintf("Restam apenas %d ingressos para este evento.", livres))
		}
	}
	if len(motivos) == 0 {
		return nil, nil
	}
	return Erros{"geral": strings.Join(motivos, " ")}, nil
}

// criarVenda grava a venda com a cópia dos preços. Na venda de extras, o
// comprador é o do pacote, com o e-mail e o telefone mais recentes do cliente.
func criarVenda(ctx context.Context, tx pgx.Tx, eventoID, linkID int64, a Abertura, precos venda.Precos, p pedido) (id int64, err error) {
	tipo, cliente := venda.TipoPacote, int64(0)
	var vendaPacote *int64
	if a.Extras {
		tipo, cliente, vendaPacote = venda.TipoExtras, a.pacote.clienteID, &a.pacote.vendaID
		if err := tx.QueryRow(ctx, "SELECT nome, email, telefone FROM clientes WHERE id = $1",
			cliente).Scan(&p.nome, &p.email, &p.telefone); err != nil {
			return 0, err
		}
	} else if err := tx.QueryRow(ctx, `INSERT INTO clientes (cpf, nome, email, telefone) VALUES ($1, $2, $3, $4)
		ON CONFLICT (cpf) DO UPDATE SET nome = excluded.nome, email = excluded.email,
			telefone = excluded.telefone, atualizado_em = now()
		RETURNING id`, p.cpf, p.nome, p.email, p.telefone).Scan(&cliente); err != nil {
		return 0, err
	}
	total, err := precos.Total(p.extras)
	if err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO vendas (evento_id, link_de_compra_id, cliente_id, nome, email, telefone,
		tipo, venda_pacote_id, preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos,
		quantidade_extras, quantidade, valor_total_centavos, metodo, parcelas, dia_pagamento)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) RETURNING id`,
		eventoID, linkID, cliente, p.nome, p.email, p.telefone, tipo, vendaPacote, precos.Pacote,
		precos.IngressosNoPacote, precos.Extra, p.extras, precos.Ingressos(p.extras), total,
		p.metodo, p.parcelas, p.diaPagamento).Scan(&id)
	return id, err
}
