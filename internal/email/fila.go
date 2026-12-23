package email

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/ingresso/pdf"
)

const (
	// Um e-mail "enviando" há mais que isso teve o envio interrompido (o
	// processo caiu): volta para a fila, com o mesmo link (ADR 0005).
	envioPerdido = 5 * time.Minute
	// Falha de autorização: tenta de novo a cada hora.
	esperaAutorizacao = time.Hour
	// Cota sem hora indicada pelo Gmail.
	esperaCota = time.Hour
	// Falhas temporárias seguidas antes de desistir do e-mail e alertar.
	maxTentativas = 10

	motivoCota        = "cota"
	motivoAutorizacao = "autorizacao"
)

// Fila envia os e-mails enfileirados.
type Fila struct {
	pool     *pgxpool.Pool
	enviador Enviador
	base     string // início dos links, sem barra no fim
	agora    func() time.Time
}

// NovaFila recebe o enviador, o endereço base dos links e o relógio.
func NovaFila(pool *pgxpool.Pool, enviador Enviador, base string, agora func() time.Time) *Fila {
	return &Fila{pool, enviador, base, agora}
}

// Agendar processa a fila ao iniciar e a cada intervalo, até o contexto acabar.
// Ao iniciar, encerra a pausa por falha de autorização (RetomarAutorizacao).
func (f *Fila) Agendar(ctx context.Context, intervalo time.Duration) {
	if err := f.RetomarAutorizacao(ctx); err != nil && ctx.Err() == nil {
		slog.Error("fila de e-mail", "erro", err)
	}
	relogio := time.NewTicker(intervalo)
	defer relogio.Stop()
	for {
		if err := f.Processar(ctx); err != nil && ctx.Err() == nil {
			slog.Error("fila de e-mail", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-relogio.C:
		}
	}
}

// RetomarAutorizacao encerra a pausa por falha de autorização. Trocar o
// GMAIL_REFRESH_TOKEN exige reiniciar a aplicação, e não faz sentido esperar
// o resto da hora. O motivo fica: se o token ainda for ruim, a pausa volta sem
// repetir o alerta. A pausa por cota não muda, porque reiniciar não a resolve.
func (f *Fila) RetomarAutorizacao(ctx context.Context) error {
	_, err := f.pool.Exec(ctx, "UPDATE fila_de_email SET pausada_ate = NULL WHERE motivo = $1", motivoAutorizacao)
	return err
}

// pego é um e-mail retirado da fila para envio.
type pego struct {
	id, vendaID int64
	tipo        Tipo
	parcela     *int
	para, token string
	tentativas  int
	ingresso    *int64
	// Data e local impressos no PDF; preenchidos por montar.
	data  time.Time
	local string
}

// refazer diz, com o nome do botão, como mandar o e-mail de novo.
func (e pego) refazer() string {
	switch e.tipo {
	case Ingresso:
		return "use \"Reenviar ingressos\" na venda"
	case Formulario:
		return "use \"Reenviar link\" na venda"
	case Extras:
		return "use \"Link de extras\" na venda e envie o link ao comprador"
	case Pagamento:
		return "use \"Novo link\" na venda"
	default:
		return "avise o comprador por outro meio, como telefone ou WhatsApp"
	}
}

// Processar envia os e-mails prontos, um por vez, até a fila esvaziar ou
// pausar. Pode rodar em paralelo consigo mesma: cada e-mail sai uma vez.
func (f *Fila) Processar(ctx context.Context) error {
	for ctx.Err() == nil {
		var pausada bool
		if err := f.pool.QueryRow(ctx, "SELECT coalesce(pausada_ate > $1, false) FROM fila_de_email",
			f.agora()).Scan(&pausada); err != nil {
			return err
		}
		if pausada {
			return nil
		}
		e, ok, err := f.pegar(ctx)
		if err != nil || !ok {
			return err
		}
		m, err := f.montar(ctx, &e)
		if err == nil {
			err = f.enviador.Enviar(ctx, m)
		} else {
			err = fmt.Errorf("%w: %w", errMontar, err)
		}
		// Registra mesmo com o contexto encerrado: o envio pode ter saído.
		if err := f.registrar(context.WithoutCancel(ctx), e, err); err != nil {
			return err
		}
	}
	return nil
}

var errMontar = errors.New("montar e-mail")

// pegar marca o próximo e-mail como "enviando". SKIP LOCKED: duas execuções
// não pegam o mesmo e-mail.
func (f *Fila) pegar(ctx context.Context) (pego, bool, error) {
	agora := f.agora()
	var e pego
	err := f.pool.QueryRow(ctx, `UPDATE emails SET status = 'enviando', enviando_desde = $1,
			tentativas = tentativas + 1
		WHERE id = (SELECT id FROM emails
			WHERE (status = 'pendente' AND proxima_em <= $1) OR (status = 'enviando' AND enviando_desde < $2)
			ORDER BY prioridade, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, venda_id, tipo, parcela, para, coalesce(token, ''), tentativas, ingresso_id`,
		agora, agora.Add(-envioPerdido)).Scan(&e.id, &e.vendaID, &e.tipo, &e.parcela, &e.para, &e.token, &e.tentativas, &e.ingresso)
	if errors.Is(err, pgx.ErrNoRows) {
		return pego{}, false, nil
	}
	return e, err == nil, err
}

// montar busca os dados da venda e escreve a mensagem.
func (f *Fila) montar(ctx context.Context, e *pego) (Mensagem, error) {
	var d dados
	var anexos []Anexo
	if err := f.pool.QueryRow(ctx, `SELECT v.nome, e.nome, v.quantidade, v.metodo, coalesce(v.parcelas, 1)
		FROM vendas v JOIN eventos e ON e.id = v.evento_id WHERE v.id = $1`, e.vendaID).Scan(
		&d.Comprador, &d.Evento, &d.Quantidade, &d.Metodo, &d.DeTotal); err != nil {
		return Mensagem{}, err
	}
	if err := f.conferirLink(ctx, *e); err != nil {
		return Mensagem{}, err
	}
	switch e.tipo {
	case Formulario:
		d.Link = f.base + "/formulario/" + e.token
	case Pagamento:
		d.Link = f.base + "/pagar/" + e.token
		d.Parcela = *e.parcela
		if err := f.pool.QueryRow(ctx, `SELECT p.valor_centavos, p.vencimento FROM parcelas p
			JOIN cobrancas c ON c.id = p.cobranca_id WHERE c.venda_id = $1 AND p.numero = $2`,
			e.vendaID, d.Parcela).Scan(&d.ValorCentavos, &d.Vencimento); err != nil {
			return Mensagem{}, err
		}
		d.Vencida = d.Vencimento != nil && encargos.Data(f.agora()).After(*d.Vencimento)
	case Extras:
		d.Link = f.base + "/comprar/" + e.token
		var fim time.Time
		if err := f.pool.QueryRow(ctx, `SELECT e.vendas_fim FROM vendas v JOIN eventos e ON e.id = v.evento_id
			WHERE v.id = $1`, e.vendaID).Scan(&fim); err != nil {
			return Mensagem{}, err
		}
		d.FimDasVendas = fim.In(evento.Fuso).Format("02/01/2006 às 15:04")
	case Ingresso:
		i, err := pdf.Ler(ctx, f.pool, *e.ingresso)
		if err != nil {
			return Mensagem{}, err
		}
		conteudo, err := pdf.Montar(i)
		if err != nil {
			return Mensagem{}, err
		}
		d.Titular, d.Quando, d.Local = i.Titular, i.Quando(), i.Local
		e.data, e.local = i.Data, i.Local
		anexos = []Anexo{{Nome: fmt.Sprintf("ingresso-%d.pdf", *e.ingresso), Tipo: "application/pdf", Conteudo: conteudo}}
	}
	assunto, texto, html, err := escrever(e.tipo, d)
	return Mensagem{Para: e.para, NomePara: d.Comprador, Assunto: assunto, Texto: texto, HTML: html, Anexos: anexos}, err
}

// errLinkTrocado: o link do e-mail deixou de valer depois que ele saiu da
// fila para envio.
var errLinkTrocado = errors.New("o link do e-mail não vale mais")

// conferirLink garante que o e-mail leva o link atual de uma venda que não foi
// encerrada. Quem troca o link ou encerra a venda cancela os e-mails
// pendentes, mas não o que está em envio; se esse envio
// falha, o e-mail volta à fila com um link morto e, na correção do e-mail do
// comprador, com o endereço errado.
func (f *Fila) conferirLink(ctx context.Context, e pego) error {
	var consulta string
	h := sha256.Sum256([]byte(e.token))
	args := []any{e.vendaID, h[:]}
	switch e.tipo {
	case Formulario:
		consulta = "SELECT EXISTS (SELECT 1 FROM vendas WHERE id = $1 AND formulario_token_hash = $2)"
	case Pagamento:
		consulta = `SELECT EXISTS (SELECT 1 FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
			JOIN vendas v ON v.id = c.venda_id WHERE v.id = $1 AND p.link_token_hash = $2 AND p.numero = $3
				AND v.status NOT IN ('expirada', 'cancelada'))`
		args = append(args, *e.parcela)
	case Extras:
		// Revogado, usado ou com as vendas encerradas, não há o que oferecer.
		consulta = `SELECT EXISTS (SELECT 1 FROM links_de_compra l JOIN vendas v ON v.id = l.venda_pacote_id
			JOIN eventos e ON e.id = l.evento_id WHERE v.id = $1 AND l.token::text = $2 AND l.revogado_em IS NULL
				AND e.vendas_fim > $3 AND v.status NOT IN ('expirada', 'cancelada')
				AND NOT EXISTS (SELECT 1 FROM vendas x WHERE x.link_de_compra_id = l.id))`
		args = []any{e.vendaID, e.token, f.agora()}
	default:
		return nil
	}
	var vale bool
	if err := f.pool.QueryRow(ctx, consulta, args...).Scan(&vale); err != nil {
		return err
	}
	if !vale {
		return errLinkTrocado
	}
	return nil
}

// registrar grava o resultado do envio.
func (f *Fila) registrar(ctx context.Context, e pego, errEnvio error) error {
	agora := f.agora()
	cota, ehCota := errors.AsType[ErroDeCota](errEnvio)
	switch {
	case errEnvio == nil:
		return pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error { return f.enviado(ctx, tx, e, agora) })

	case errors.Is(errEnvio, pdf.ErrInvalido), errors.Is(errEnvio, errLinkTrocado):
		// O ingresso ou o link deixou de valer com o e-mail na fila (ou voltando
		// de uma falha): não há o que enviar nem o que avisar.
		_, err := f.pool.Exec(ctx, `UPDATE emails SET status = 'cancelado', enviando_desde = NULL, token = NULL
			WHERE id = $1 AND status = 'enviando'`, e.id)
		return err

	case ehCota:
		ate := cota.Ate
		if !ate.After(agora) {
			ate = agora.Add(esperaCota)
		}
		return f.pausar(ctx, e, ate, motivoCota, fmt.Sprintf(
			"O Gmail chegou ao limite de e-mails por dia. Os envios estão pausados até %s e continuam na fila; "+
				"depois disso saem sozinhos. Não é preciso fazer nada.",
			ate.In(evento.Fuso).Format("02/01 15:04")))

	case errors.Is(errEnvio, ErrAutorizacao):
		return f.pausar(ctx, e, agora.Add(esperaAutorizacao), motivoAutorizacao,
			"O Gmail parou de aceitar os e-mails do sistema: a permissão de envio venceu ou foi retirada. Nenhum e-mail "+
				"está saindo; eles esperam na fila, e o sistema tenta de novo a cada hora. O que fazer: peça ao responsável "+
				"técnico para renovar a permissão do Gmail.")

	case errors.Is(errEnvio, errMontar):
		slog.Warn("e-mail não montado", "email", e.id, "venda", e.vendaID, "erro", errEnvio)
		motivo := strings.TrimPrefix(errEnvio.Error(), errMontar.Error()+": ")
		return f.falhou(ctx, e, errEnvio, fmt.Sprintf(
			"O e-mail para %s não pôde ser preparado porque %s. O que fazer: corrija isso e depois %s.", e.para, motivo, e.refazer()))

	case errors.Is(errEnvio, ErrRecusado):
		slog.Warn("e-mail recusado", "email", e.id, "venda", e.vendaID, "erro", errEnvio)
		return f.falhou(ctx, e, errEnvio, fmt.Sprintf(
			"O e-mail para %s não foi entregue: o Gmail recusou o envio, e o endereço pode estar errado. O que fazer: "+
				"confira o endereço com o comprador, use \"Corrigir e-mail\" se precisar e depois %s.", e.para, e.refazer()))

	case e.tentativas >= maxTentativas:
		slog.Warn("e-mail desistido", "email", e.id, "venda", e.vendaID, "erro", errEnvio)
		return f.falhou(ctx, e, errEnvio, fmt.Sprintf(
			"O e-mail para %s não foi entregue depois de %d tentativas e saiu da fila. O que fazer: confira o endereço "+
				"e %s.", e.para, e.tentativas, e.refazer()))
	}

	// Falha temporária ou resultado desconhecido: sai de novo, com o mesmo link.
	slog.Warn("e-mail volta para a fila", "email", e.id, "tentativas", e.tentativas, "erro", errEnvio)
	_, err := f.pool.Exec(ctx, `UPDATE emails SET status = 'pendente', enviando_desde = NULL,
		proxima_em = $2, ultimo_erro = $3 WHERE id = $1 AND status = 'enviando'`,
		e.id, agora.Add(espera(e.tentativas)), errEnvio.Error())
	return err
}

// espera cresce a cada tentativa: 1, 2, 4… minutos, até uma hora.
func espera(tentativas int) time.Duration {
	d := time.Minute << min(max(tentativas-1, 0), 6)
	return min(d, time.Hour)
}

// enviado fecha o e-mail. No formulário, as 24h do link começam agora, se o
// link ainda for o deste e-mail.
func (f *Fila) enviado(ctx context.Context, tx pgx.Tx, e pego, agora time.Time) error {
	if e.tipo == Formulario {
		h := sha256.Sum256([]byte(e.token))
		if _, err := tx.Exec(ctx, `UPDATE vendas SET formulario_valido_ate = $3, atualizado_em = now()
			WHERE id = $1 AND formulario_token_hash = $2 AND formulario_valido_ate IS NULL`,
			e.vendaID, h[:], agora.Add(ValidadeDoFormulario)); err != nil {
			return err
		}
	}
	if e.tipo == Ingresso {
		if _, err := tx.Exec(ctx, "UPDATE ingressos SET enviado_data = $2, enviado_local = $3 WHERE id = $1",
			*e.ingresso, e.data, e.local); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE emails SET status = 'enviado', enviado_em = $2, enviando_desde = NULL,
		token = NULL, ultimo_erro = NULL WHERE id = $1 AND status = 'enviando'`, e.id, agora); err != nil {
		return err
	}
	// Um envio certo prova que a autorização e a cota voltaram.
	_, err := tx.Exec(ctx, "UPDATE fila_de_email SET pausada_ate = NULL, motivo = NULL WHERE motivo IS NOT NULL")
	return err
}

// pausar devolve o e-mail à fila, sem contar a tentativa, e pausa a fila.
// Alerta só quando o motivo muda, para não repetir o alerta a cada hora.
func (f *Fila) pausar(ctx context.Context, e pego, ate time.Time, motivo, alerta string) error {
	slog.Warn("fila de e-mail pausada", "motivo", motivo, "ate", ate)
	return pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE emails SET status = 'pendente', enviando_desde = NULL,
			tentativas = tentativas - 1, proxima_em = $2, ultimo_erro = $3 WHERE id = $1 AND status = 'enviando'`,
			e.id, f.agora(), motivo); err != nil {
			return err
		}
		var anterior *string
		if err := tx.QueryRow(ctx, "SELECT motivo FROM fila_de_email FOR UPDATE").Scan(&anterior); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE fila_de_email SET pausada_ate = $1, motivo = $2", ate, motivo); err != nil {
			return err
		}
		if anterior != nil && *anterior == motivo {
			return nil
		}
		_, err := tx.Exec(ctx, "INSERT INTO alertas (mensagem) VALUES ($1)", alerta)
		return err
	})
}

// falhou tira o e-mail da fila e alerta, ligado à venda.
func (f *Fila) falhou(ctx context.Context, e pego, errEnvio error, alerta string) error {
	return pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE emails SET status = 'falhou', enviando_desde = NULL, token = NULL,
			ultimo_erro = $2 WHERE id = $1 AND status = 'enviando'`, e.id, errEnvio.Error()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO alertas (venda_id, mensagem) VALUES ($1, $2)", e.vendaID, alerta)
		return err
	})
}

// Situacao é o estado da fila para o painel.
type Situacao struct {
	NaFila     int
	PausadaAte *time.Time
	Motivo     string // da última pausa (cota ou autorizacao); vazio depois de um envio certo
}

// Pausada diz se a fila está parada agora.
func (s Situacao) Pausada(agora time.Time) bool {
	return s.PausadaAte != nil && s.PausadaAte.After(agora)
}

// ConsultarSituacao lê o estado da fila.
func ConsultarSituacao(ctx context.Context, pool *pgxpool.Pool) (Situacao, error) {
	var s Situacao
	var motivo *string
	err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM emails WHERE status IN ('pendente', 'enviando')),
		pausada_ate, motivo FROM fila_de_email`).Scan(&s.NaFila, &s.PausadaAte, &motivo)
	if motivo != nil {
		s.Motivo = *motivo
	}
	return s, err
}
