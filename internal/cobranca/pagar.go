package cobranca

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/guilo23/cobranca-api/internal/encargos"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/venda"
)

const (
	validadeCheckout = 24 * time.Hour
	// Checkout que vence antes disso não é reaproveitado.
	folgaCheckout = 30 * time.Minute
	// QR criado a menos disso da meia-noite vale também o dia seguinte (ADR 0014).
	folgaQR = time.Hour
)

// Destino é o que a página do link mostra.
type Destino struct {
	Evento        string
	Numero, Total int // parcela n de total
	ValorCentavos int64
	Quitada       bool
	// Pix: o copia e cola e até quando vale. Cartão: a URL do Checkout.
	QRTexto     string
	ValidoAte   time.Time
	URLCheckout string
}

// fimDoDia é 23:59:59 do dia de t em America/Sao_Paulo.
func fimDoDia(t time.Time) time.Time {
	a, m, d := t.In(evento.Fuso).Date()
	return time.Date(a, m, d, 23, 59, 59, 0, evento.Fuso)
}

// validadeDoQR é até quando vale um QR Pix pedido agora: o fim do dia ou,
// na última hora dele, o fim do dia seguinte (ADR 0014).
func validadeDoQR(agora time.Time) time.Time {
	a, m, d := agora.In(evento.Fuso).Date()
	if meiaNoite := time.Date(a, m, d+1, 0, 0, 0, 0, evento.Fuso); meiaNoite.Sub(agora) < folgaQR {
		return fimDoDia(meiaNoite)
	}
	return fimDoDia(agora)
}

type dadosDaParcela struct {
	parcelaID, vendaID int64
	metodo             string
	comprador          pagbank.Comprador
	evento             string
	numero, total      int
	parcela            encargos.Parcela
	regra              encargos.Regra
	quitada            bool
}

// Pagar devolve o QR ainda em uso ou o Checkout válido da parcela do token,
// criando um no PagBank só se ainda não houver.
//
// Tudo corre numa transação só, que trava a parcela: quem espera a trava já
// tem uma conexão, então quem a tem não pode pedir outra ao pool.
func (s *Servico) Pagar(ctx context.Context, token string) (Destino, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Destino{}, err
	}
	// Depois da chamada ao PagBank, gravar não depende de o comprador esperar.
	semCancelar := context.WithoutCancel(ctx)
	defer tx.Rollback(semCancelar)

	p, err := lerParcela(ctx, tx, hash(token))
	if err != nil {
		return Destino{}, err
	}
	d := Destino{Evento: p.evento, Numero: p.numero, Total: p.total, Quitada: p.quitada}
	if p.quitada {
		return d, tx.Commit(ctx)
	}
	agora := s.agora()
	d.ValorCentavos = encargos.ValorDoDia(p.parcela, p.regra, agora)
	if achou, err := reaproveitar(ctx, tx, p, agora, &d); err != nil {
		return Destino{}, err
	} else if achou {
		return d, tx.Commit(ctx)
	}
	// Passados os 90 dias, a venda só espera o QR já criado vencer para ser
	// cancelada: um QR novo adiaria o cancelamento sem fim.
	if passou, err := passouDoPrazo(ctx, tx, p.vendaID, encargos.Data(agora)); err != nil {
		return Destino{}, err
	} else if passou {
		return Destino{}, ErrLinkInvalido
	}
	if s.pb == nil {
		return Destino{}, ErrIndisponivel
	}
	errPB, err := s.criarNoPagBank(ctx, tx, p, token, agora, &d)
	if err != nil {
		return Destino{}, err
	}
	if err := tx.Commit(semCancelar); err != nil {
		return Destino{}, err
	}
	if errPB != nil {
		return Destino{}, errPB
	}
	return d, nil
}

// lerParcela trava a venda (compartilhada, só para não ser encerrada no meio)
// e a parcela, que serializa os acessos ao mesmo link.
func lerParcela(ctx context.Context, tx pgx.Tx, h []byte) (dadosDaParcela, error) {
	var p dadosDaParcela
	err := tx.QueryRow(ctx, `SELECT p.id, c.venda_id FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE p.link_token_hash = $1`, h).Scan(&p.parcelaID, &p.vendaID)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrLinkInvalido
	}
	if err != nil {
		return p, err
	}
	var st venda.Status
	err = tx.QueryRow(ctx, `SELECT v.status, v.metodo, v.nome, v.email, cl.cpf, e.nome
		FROM vendas v JOIN clientes cl ON cl.id = v.cliente_id JOIN eventos e ON e.id = v.evento_id
		WHERE v.id = $1 FOR SHARE OF v`, p.vendaID).Scan(&st, &p.metodo, &p.comprador.Nome,
		&p.comprador.Email, &p.comprador.CPF, &p.evento)
	if err != nil {
		return p, err
	}
	// Venda paga ainda mostra a confirmação; encerrada desliga o link.
	if !st.Cobravel() && st != venda.Paga {
		return p, ErrLinkInvalido
	}
	var quitada *time.Time
	err = tx.QueryRow(ctx, `SELECT p.numero, p.valor_centavos, p.vencimento, p.quitada_em,
			(SELECT count(*) FROM parcelas o WHERE o.cobranca_id = p.cobranca_id),
			c.multa_bp, c.juros_mes_bp, c.dias_no_mes
		FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE p.id = $1 AND p.link_token_hash = $2 FOR NO KEY UPDATE OF p`, p.parcelaID, h).Scan(
		&p.numero, &p.parcela.ValorCentavos, &p.parcela.Vencimento, &quitada, &p.total,
		&p.regra.MultaBP, &p.regra.JurosMesBP, &p.regra.DiasNoMes)
	if errors.Is(err, pgx.ErrNoRows) { // link trocado enquanto esperava a trava
		return p, ErrLinkInvalido
	}
	p.quitada = quitada != nil
	return p, err
}

// reaproveitar procura um QR com a mesma validade de um criado agora, ou um
// Checkout ainda válido. O QR estendido na última hora da véspera mantém o
// valor de quando foi criado, sem o encargo do dia a mais (ADR 0014).
func reaproveitar(ctx context.Context, tx pgx.Tx, p dadosDaParcela, agora time.Time, d *Destino) (bool, error) {
	var err error
	if p.metodo == "pix" {
		err = tx.QueryRow(ctx, `SELECT qr_texto, valido_ate, valor_centavos FROM pedidos_pagbank
			WHERE parcela_id = $1 AND tipo = 'pix' AND qr_texto IS NOT NULL AND valido_ate = $2
			ORDER BY id DESC LIMIT 1`, p.parcelaID, validadeDoQR(agora)).Scan(&d.QRTexto, &d.ValidoAte, &d.ValorCentavos)
	} else {
		err = tx.QueryRow(ctx, `SELECT link_checkout, valido_ate FROM pedidos_pagbank
			WHERE parcela_id = $1 AND tipo = 'checkout' AND link_checkout IS NOT NULL
				AND inativado_em IS NULL AND valido_ate > $2
			ORDER BY id DESC LIMIT 1`, p.parcelaID, agora.Add(folgaCheckout)).Scan(&d.URLCheckout, &d.ValidoAte)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Servico) urlWebhook() string {
	if s.url == "" {
		return ""
	}
	return s.url + "/api/pagbank"
}

// criarNoPagBank grava a tentativa, chama a API e grava o resultado, tudo na
// transação de Pagar. Se o PagBank falhar (inclusive sem resposta, quando o
// pedido pode ter sido criado), a falha é gravada e devolvida em errPB, e
// Pagar faz o commit mesmo assim: o webhook ainda reconhece o pedido pelo
// reference_id. A parcela não é duplicada; no máximo fica um pedido órfão no
// PagBank. Se o processo morrer antes do commit, a tentativa se perde, mas o
// comprador também não viu o QR nem o Checkout dela. err é erro do banco.
func (s *Servico) criarNoPagBank(ctx context.Context, tx pgx.Tx, p dadosDaParcela, token string, agora time.Time, d *Destino) (errPB, err error) {
	tipo, validade := "pix", validadeDoQR(agora)
	if p.metodo == "cartao" {
		tipo, validade = "checkout", agora.Add(validadeCheckout)
	}
	ref := fmt.Sprintf("parcela-%d-%s", p.parcelaID, strings.ToLower(rand.Text()[:10]))
	var pedidoID int64
	if err := tx.QueryRow(ctx, `INSERT INTO pedidos_pagbank (parcela_id, tipo, reference_id, valor_centavos, valido_ate)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, p.parcelaID, tipo, ref, d.ValorCentavos, validade).Scan(&pedidoID); err != nil {
		return nil, err
	}
	descricao := fmt.Sprintf("Ingressos %s - parcela %d de %d", p.evento, p.numero, p.total)
	// Daqui em diante nada depende de o comprador esperar: se ele fechar a
	// página no meio da chamada, o PagBank pode criar o pedido mesmo assim, e
	// só gravando a resposta o QR é reaproveitado. O cliente HTTP tem prazo.
	semCancelar := context.WithoutCancel(ctx)
	falhou := func(errPB error) (error, error) {
		slog.Warn("criar no PagBank", "pedido", pedidoID, "erro", errPB)
		if _, err := tx.Exec(semCancelar, "UPDATE pedidos_pagbank SET falha = $2 WHERE id = $1", pedidoID, errPB.Error()); err != nil {
			return errPB, err
		}
		recusa, ok := errors.AsType[pagbank.Erro](errPB)
		if !ok {
			return errPB, nil
		}
		return fmt.Errorf("%w: %w", ErrRecusado, errPB), alertarRecusa(semCancelar, tx, p, recusa)
	}
	if tipo == "pix" {
		ped, err := s.pb.CriarPedidoPix(semCancelar, pagbank.NovoPix{ReferenceID: ref, Descricao: descricao,
			ValorCentavos: d.ValorCentavos, ValidoAte: validade, Comprador: p.comprador, NotificacaoURL: s.urlWebhook()})
		if err != nil {
			return falhou(err)
		}
		d.QRTexto, d.ValidoAte = ped.QRTexto, validade
		_, err = tx.Exec(semCancelar, "UPDATE pedidos_pagbank SET pagbank_id = $2, qr_texto = $3 WHERE id = $1",
			pedidoID, ped.ID, ped.QRTexto)
		return nil, err
	}
	retorno := ""
	if s.url != "" {
		retorno = s.url + "/pagar/" + token
	}
	ch, err := s.pb.CriarCheckout(semCancelar, pagbank.NovoCheckout{ReferenceID: ref, Descricao: descricao,
		ValorCentavos: d.ValorCentavos, ValidoAte: validade, Comprador: p.comprador,
		NotificacaoURL: s.urlWebhook(), RetornoURL: retorno})
	if err != nil {
		return falhou(err)
	}
	d.URLCheckout, d.ValidoAte = ch.LinkPagamento, validade
	_, err = tx.Exec(semCancelar, "UPDATE pedidos_pagbank SET pagbank_id = $2, link_checkout = $3 WHERE id = $1",
		pedidoID, ch.ID, ch.LinkPagamento)
	return nil, err
}

// alertaRecusa é o tipo do alerta de recusa do PagBank: um em aberto por venda.
const alertaRecusa = "pagbank_recusou"

// alertarRecusa avisa o painel de que o comprador não consegue pagar. Enquanto
// o alerta estiver em aberto, novas recusas da mesma venda não o repetem.
func alertarRecusa(ctx context.Context, tx pgx.Tx, p dadosDaParcela, recusa pagbank.Erro) error {
	fazer := "O que fazer: confira os dados do comprador na venda (nome, CPF e e-mail), corrija o que estiver errado " +
		"e avise o comprador. Se estiver tudo certo, fale com o suporte técnico."
	if strings.Contains(recusa.Error(), pagbank.MotivoEmailDaConta) {
		fazer = "O que fazer: use \"Corrigir e-mail\" na venda para trocar o endereço; o comprador recebe um link novo."
	}
	msg := fmt.Sprintf("O pagamento da parcela %d de %d não pôde ser gerado. %s %s", p.numero, p.total, recusa.Error(), fazer)
	_, err := tx.Exec(ctx, `INSERT INTO alertas (venda_id, mensagem, tipo) VALUES ($1, $2, $3)
		ON CONFLICT (venda_id, tipo) WHERE resolvido_em IS NULL AND tipo IS NOT NULL DO NOTHING`,
		p.vendaID, msg, alertaRecusa)
	return err
}

// QRTexto devolve o copia e cola válido do link, sem criar nada; serve à
// imagem do QR.
func (s *Servico) QRTexto(ctx context.Context, token string) (texto string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT pp.qr_texto FROM pedidos_pagbank pp
		JOIN parcelas p ON p.id = pp.parcela_id
		WHERE p.link_token_hash = $1 AND p.quitada_em IS NULL AND pp.tipo = 'pix'
			AND pp.qr_texto IS NOT NULL AND pp.valido_ate > $2
		ORDER BY pp.id DESC LIMIT 1`, hash(token), s.agora()).Scan(&texto)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrLinkInvalido
	}
	return texto, err
}
