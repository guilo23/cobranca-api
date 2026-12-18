package cobranca_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/venda"
)

func data(a int, m time.Month, d int) time.Time { return time.Date(a, m, d, 0, 0, 0, 0, time.UTC) }

// dia é meio-dia de uma data em São Paulo.
func dia(a int, m time.Month, d int) time.Time { return time.Date(a, m, d, 12, 0, 0, 0, evento.Fuso) }

func TestVencimentos(t *testing.T) {
	casos := []struct {
		nome          string
		pago          time.Time
		dia, parcelas int
		quer          []time.Time
	}{
		{"mês seguinte", dia(2030, 1, 15), 10, 3, []time.Time{data(2030, 2, 10), data(2030, 3, 10)}},
		{"15 dias exatos", dia(2030, 1, 21), 5, 2, []time.Time{data(2030, 2, 5)}},
		{"14 dias: pula um mês", dia(2030, 1, 22), 5, 2, []time.Time{data(2030, 3, 5)}},
		{"fim do mês, dia 5", dia(2030, 1, 31), 5, 3, []time.Time{data(2030, 3, 5), data(2030, 4, 5)}},
		{"dia 31 em meses curtos", dia(2030, 1, 10), 31, 4,
			[]time.Time{data(2030, 2, 28), data(2030, 3, 31), data(2030, 4, 30)}},
		{"ano bissexto", dia(2032, 1, 10), 30, 3, []time.Time{data(2032, 2, 29), data(2032, 3, 30)}},
		{"virada do ano", dia(2030, 12, 20), 10, 3, []time.Time{data(2031, 1, 10), data(2031, 2, 10)}},
		// 23h30 de 31/01 em São Paulo já é 01/02 em UTC: vale a data de São Paulo.
		{"fuso de São Paulo", time.Date(2030, 1, 31, 23, 30, 0, 0, evento.Fuso), 20, 2, []time.Time{data(2030, 2, 20)}},
	}
	for _, c := range casos {
		got := cobranca.Vencimentos(c.pago, c.dia, c.parcelas)
		if len(got) != len(c.quer) {
			t.Fatalf("%s: %v", c.nome, got)
		}
		for i := range got {
			if !got[i].Equal(c.quer[i]) {
				t.Errorf("%s: parcela %d vence %s, quer %s", c.nome, i+2, got[i].Format(time.DateOnly), c.quer[i].Format(time.DateOnly))
			}
		}
	}
}

// pagarAgora abre o link e paga o QR do dia.
func (a *ambiente) pagarAgora(token string) {
	a.t.Helper()
	a.pagar(token)
	a.conciliar(a.pb.Pagar(a.ultimoPedido().ID, a.relogio()))
}

func (a *ambiente) processar() {
	a.t.Helper()
	if err := a.svc.ProcessarParcelas(context.Background()); err != nil {
		a.t.Fatal(err)
	}
}

// tokenDaParcela é o token guardado no e-mail ainda na fila.
func (a *ambiente) tokenDaParcela(vendaID int64, numero int) string {
	return a.texto(`SELECT token FROM emails WHERE venda_id = $1 AND tipo = 'pagamento' AND parcela = $2
		AND status = 'pendente'`, vendaID, numero)
}

func (a *ambiente) vencimentos(vendaID int64) string {
	return a.texto(`SELECT string_agg(p.numero || '=' || coalesce(p.vencimento::text, '-'), ' ' ORDER BY p.numero)
		FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id WHERE c.venda_id = $1`, vendaID)
}

func TestCalendarioNoPrimeiroPagamento(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 3, 1)
	a.processar()
	if got := a.vencimentos(id); got != "1=- 2=- 3=-" {
		t.Fatalf("antes do pagamento: %s", got)
	}
	a.pagarAgora(token) // 15/01, dia 10
	if got := a.vencimentos(id); got != "1=- 2=2030-02-10 3=2030-03-10" {
		t.Fatalf("vencimentos = %s", got)
	}
	if a.status(id) != "parcelando" {
		t.Fatalf("status = %s", a.status(id))
	}
}

// Venda que já parcelava antes desta fase ganha o calendário pelo agendador.
func TestAgendadorGravaCalendarioQueFalta(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 3, 1)
	a.pagarAgora(token)
	if _, err := a.pool.Exec(context.Background(), "UPDATE parcelas SET vencimento = NULL"); err != nil {
		t.Fatal(err)
	}
	a.processar()
	if got := a.vencimentos(id); got != "1=- 2=2030-02-10 3=2030-03-10" {
		t.Fatalf("vencimentos = %s", got)
	}
}

func TestLinkSeteDiasAntesSemDuplicar(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 3, 1)
	a.pagarAgora(token)
	contar := func() string {
		return a.texto(`SELECT (SELECT count(*) FROM parcelas WHERE link_token_hash IS NOT NULL) || ' links, ' ||
			(SELECT count(*) FROM emails WHERE tipo = 'pagamento' AND parcela = 2 AND prioridade = 1) || ' e-mails'`)
	}

	a.em(dia(2030, 2, 2)) // 8 dias antes de 10/02
	a.processar()
	if got := contar(); got != "1 links, 0 e-mails" {
		t.Fatalf("8 dias antes: %s", got)
	}
	a.em(dia(2030, 2, 3)) // 7 dias antes
	// Com a venda travada, todas as execuções leem a parcela sem link e param
	// na trava; ao soltar, só uma pode gerar o link.
	ctx := context.Background()
	trava, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer trava.Rollback(ctx) // se o teste falhar antes de soltar
	if _, err := trava.Exec(ctx, "SELECT 1 FROM vendas WHERE id = $1 FOR UPDATE", id); err != nil {
		t.Fatal(err)
	}
	// O pool tem pelo menos 4 conexões: uma fica com a trava.
	const execucoes = 3
	var wg sync.WaitGroup
	for range execucoes {
		wg.Go(func() {
			if err := a.svc.ProcessarParcelas(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	// A espera usa a conexão da trava: as outras do pool estão com as execuções.
	// Dentro de uma transação, pg_stat_activity é um retrato: limpa a cada volta.
	for prazo := time.Now().Add(10 * time.Second); ; {
		var esperando int
		if _, err := trava.Exec(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
			t.Fatal(err)
		}
		if err := trava.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&esperando); err != nil {
			t.Fatal(err)
		}
		if esperando == execucoes {
			break
		}
		if time.Now().After(prazo) {
			st := a.pool.Stat()
			t.Fatalf("as execuções não chegaram à trava: %d esperando; pool %d/%d em uso", esperando, st.AcquiredConns(), st.MaxConns())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := trava.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	a.processar()
	if got := contar(); got != "2 links, 1 e-mails" {
		t.Fatalf("7 dias antes: %s", got)
	}
	if got := a.texto("SELECT count(*)::text FROM emails WHERE status = 'cancelado'"); got != "0" {
		t.Fatalf("e-mails cancelados por link refeito = %s", got)
	}
	// O link abre com o valor nominal antes do vencimento.
	if d := a.pagar(a.tokenDaParcela(id, 2)); d.Numero != 2 || d.ValorCentavos != 3333 {
		t.Fatalf("destino = %+v", d)
	}
}

func TestAtrasoEncargosEInadimplencia(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 4, 1) // 2500 cada; vencem 10/02, 10/03, 10/04
	a.pagarAgora(token)

	a.em(dia(2030, 2, 10))
	a.processar()
	if a.status(id) != "parcelando" {
		t.Fatalf("no vencimento: %s", a.status(id))
	}
	a.em(dia(2030, 2, 11))
	a.processar()
	if a.status(id) != "inadimplente" {
		t.Fatalf("1 dia de atraso: %s", a.status(id))
	}
	if d := a.pagar(a.tokenDaParcela(id, 2)); d.ValorCentavos != 2551 { // 2500 + 50 + 0,83 → 51
		t.Fatalf("valor com 1 dia = %d", d.ValorCentavos)
	}

	// 12/03: parcelas 2 (30 dias) e 3 (2 dias) em atraso.
	a.em(dia(2030, 3, 12))
	a.processar()
	a.pagarAgora(a.tokenDaParcela(id, 2))
	if got := a.pagamentos(); !strings.HasSuffix(got, "2575:true:") {
		t.Fatalf("pagamentos = %s", got)
	}
	if a.status(id) != "inadimplente" {
		t.Fatalf("ainda com a 3ª em atraso: %s", a.status(id))
	}
	a.pagarAgora(a.tokenDaParcela(id, 3))
	if got := a.pagamentos(); !strings.HasSuffix(got, "2552:true:") {
		t.Fatalf("pagamentos = %s", got)
	}
	if a.status(id) != "parcelando" {
		t.Fatalf("sem parcela em atraso: %s", a.status(id))
	}
	a.processar()
	if a.status(id) != "parcelando" {
		t.Fatalf("depois do agendador: %s", a.status(id))
	}
}

func TestAlertaQuandoOEmailNaoSaiAteOVencimento(t *testing.T) {
	a := montar(t)
	semEnvio, t1 := a.venda("pix", 2, 1)
	enviado, t2 := a.venda("pix", 2, 1)
	a.pagarAgora(t1)
	a.pagarAgora(t2)
	a.em(dia(2030, 2, 3))
	a.processar()
	if _, err := a.pool.Exec(context.Background(), `UPDATE emails SET status = 'enviado', enviado_em = now(),
		token = NULL WHERE venda_id = $1`, enviado); err != nil {
		t.Fatal(err)
	}

	a.em(dia(2030, 2, 9))
	a.processar()
	if a.alertas() != "" {
		t.Fatalf("antes do vencimento: %s", a.alertas())
	}
	a.em(dia(2030, 2, 10))
	a.processar()
	a.processar()
	quer := "O e-mail com o link de pagamento da parcela 2, que vence em 10/02/2030, não foi enviado a tempo"
	if got := a.texto("SELECT string_agg(venda_id || ': ' || mensagem, ' | ') FROM alertas"); !strings.HasPrefix(got,
		strconv.FormatInt(semEnvio, 10)+": "+quer) || strings.Count(got, "|") != 0 {
		t.Fatalf("alertas = %s", got)
	}
}

func TestCancelamentoAos90Dias(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 2, 1) // 2ª vence 10/02
	a.pagarAgora(token)
	a.em(dia(2030, 2, 3))
	a.processar() // link e e-mail da 2ª

	a.em(dia(2030, 5, 11)) // 90 dias de atraso: ainda cobra
	a.processar()
	if a.status(id) != "inadimplente" {
		t.Fatalf("90 dias: %s", a.status(id))
	}
	a.em(dia(2030, 5, 12)) // 91 dias
	a.processar()
	a.processar()
	if a.status(id) != "cancelada" {
		t.Fatalf("91 dias: %s", a.status(id))
	}
	quer := "Cancelada automaticamente: a parcela 2, vencida em 10/02/2030, passou de 90 dias de atraso."
	if got := a.texto("SELECT motivo_cancelamento FROM vendas WHERE id = $1", id); got != quer {
		t.Fatalf("motivo = %s", got)
	}
	if got := a.alertas(); !strings.HasSuffix(got, " | "+quer) || strings.Count(got, "Cancelada") != 1 {
		t.Fatalf("alertas = %s", got)
	}
	// O e-mail da parcela que ainda estava na fila não sai; o aviso sai uma vez.
	if got := a.texto(`SELECT string_agg(tipo || coalesce(parcela::text, '') || ':' || status, ' ' ORDER BY id)
		FROM emails`); got != "pagamento1:cancelado pagamento2:cancelado cancelamento:pendente" {
		t.Fatalf("e-mails = %s", got)
	}
}

func TestCancelamentoManual(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	pix, token := a.venda("pix", 1, 2)
	cartao, tokenCartao := a.venda("cartao", 0, 1)
	a.pagar(tokenCartao) // Checkout aberto

	var recusa venda.Recusa
	if err := a.svc.Cancelar(ctx, pix, "   "); !errors.As(err, &recusa) || recusa != "Informe o motivo do cancelamento." {
		t.Fatalf("sem motivo: %v", err)
	}
	for _, id := range []int64{pix, cartao} {
		if err := a.svc.Cancelar(ctx, id, "  comprador   desistiu "); err != nil {
			t.Fatal(err)
		}
	}
	if got := a.texto(`SELECT status || ':' || motivo_cancelamento || ':' || (cancelada_em = $2) FROM vendas
		WHERE id = $1`, pix, inicio); got != "cancelada:comprador desistiu:true" {
		t.Fatalf("venda = %s", got)
	}
	if _, err := a.svc.Pagar(ctx, token); !errors.Is(err, cobranca.ErrLinkInvalido) {
		t.Fatalf("link depois de cancelar: %v", err)
	}
	if err := a.svc.InativarCheckouts(ctx); err != nil || len(a.pb.Inativados) != 1 {
		t.Fatalf("checkouts inativados = %v, %v", a.pb.Inativados, err)
	}
	if err := a.svc.Cancelar(ctx, pix, "de novo"); !errors.As(err, &recusa) || recusa != "Nada foi feito: a venda está cancelada." {
		t.Fatalf("cancelar de novo: %v", err)
	}
	if got := a.texto("SELECT count(*)::text FROM emails WHERE tipo = 'cancelamento' AND status = 'pendente'"); got != "2" {
		t.Fatalf("avisos = %s", got)
	}
	// O cancelamento manual não alerta: foi o admin que fez.
	if a.alertas() != "" {
		t.Fatalf("alertas = %s", a.alertas())
	}
}

// Venda que ainda não chegou ao pagamento também ocupa vaga e pode ser cancelada.
func TestCancelarVendaPendente(t *testing.T) {
	a := montar(t)
	id, _ := a.venda("pix", 1, 1)
	if _, err := a.pool.Exec(context.Background(), "UPDATE vendas SET status = 'pendente' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.Cancelar(context.Background(), id, "não estuda na escola"); err != nil {
		t.Fatal(err)
	}
	if a.status(id) != "cancelada" {
		t.Fatalf("status = %s", a.status(id))
	}
}

// extras cria uma venda de extras ligada ao pacote, com o status dado.
func (a *ambiente) extras(pacote int64, status string) int64 {
	a.t.Helper()
	var id int64
	if err := a.pool.QueryRow(context.Background(), `INSERT INTO vendas (evento_id, cliente_id, nome, email,
			telefone, quantidade, tipo, venda_pacote_id, preco_pacote_centavos, ingressos_no_pacote,
			preco_extra_centavos, quantidade_extras, valor_total_centavos, metodo, parcelas, status,
			cancelada_em, motivo_cancelamento)
		SELECT evento_id, cliente_id, nome, email, telefone, 1, 'extras', id, 0, 0, 10000, 1, 10000, 'pix', 1, $2,
			CASE WHEN $2 = 'cancelada' THEN now() END, CASE WHEN $2 = 'cancelada' THEN 'antes' END
		FROM vendas WHERE id = $1 RETURNING id`, pacote, status).Scan(&id); err != nil {
		a.t.Fatal(err)
	}
	return id
}

// Cancelar o pacote cancela junto as vendas de extras ativas (ADR 0012).
func TestCancelarPacoteCancelaOsExtras(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	pacote, _ := a.venda("pix", 1, 2)
	pendente := a.extras(pacote, "pendente")
	paga := a.extras(pacote, "paga")
	antes := a.extras(pacote, "cancelada")
	outro, _ := a.venda("pix", 1, 1)
	sozinha := a.extras(outro, "aguardando_pagamento")

	// Extras cancelados sozinhos não mexem no pacote.
	if err := a.svc.Cancelar(ctx, sozinha, "não quis mais"); err != nil {
		t.Fatal(err)
	}
	if a.status(outro) != "aguardando_pagamento" {
		t.Fatalf("pacote = %s", a.status(outro))
	}

	if err := a.svc.Cancelar(ctx, pacote, "desistiu"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{pacote, pendente, paga} {
		if a.status(id) != "cancelada" {
			t.Fatalf("venda %d = %s", id, a.status(id))
		}
	}
	quer := fmt.Sprintf("Cancelada junto com a venda do pacote (#%d): desistiu", pacote)
	if got := a.texto("SELECT motivo_cancelamento FROM vendas WHERE id = $1", paga); got != quer {
		t.Fatalf("motivo = %s", got)
	}
	if got := a.texto("SELECT motivo_cancelamento FROM vendas WHERE id = $1", antes); got != "antes" {
		t.Fatalf("venda já cancelada mudou: %s", got)
	}
	// Um aviso de cancelamento por venda.
	if got := a.texto(`SELECT string_agg(venda_id::text, ' ' ORDER BY venda_id) FROM emails
		WHERE tipo = 'cancelamento'`); got != fmt.Sprintf("%d %d %d %d", pacote, pendente, paga, sozinha) {
		t.Fatalf("avisos = %s", got)
	}
}

// Servidor parado do meio do mês até depois do vencimento: a volta recupera
// inadimplência, links e encargos, uma vez só.
func TestRecuperaDepoisDeDiasParado(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 3, 1) // vencem 10/02 e 10/03
	a.pagarAgora(token)

	a.em(dia(2030, 3, 5)) // parado desde 15/01: 2ª com 23 dias de atraso, 3ª a 5 dias
	a.processar()
	a.processar()
	if a.status(id) != "inadimplente" {
		t.Fatalf("status = %s", a.status(id))
	}
	if got := a.texto(`SELECT string_agg(parcela || ':' || status, ' ' ORDER BY parcela) FROM emails
		WHERE tipo = 'pagamento' AND parcela > 1`); got != "2:pendente 3:pendente" {
		t.Fatalf("e-mails = %s", got)
	}
	if n := strings.Count(a.alertas(), "não foi enviado a tempo"); n != 1 {
		t.Fatalf("alertas = %s", a.alertas())
	}
	// 3333 + 2% (66,66) + 23 dias de 1% ao mês (25,55) = 3425,21 → 3426
	if d := a.pagar(a.tokenDaParcela(id, 2)); d.Numero != 2 || d.ValorCentavos != 3426 {
		t.Fatalf("destino = %+v", d)
	}
}

// Servidor parado até passar dos 90 dias: cancela uma vez, com um e-mail só.
func TestRecuperaCancelamentoDepoisDeParado(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 2, 1) // 2ª vence 10/02
	a.pagarAgora(token)
	a.em(dia(2030, 2, 3))
	a.processar()
	if _, err := a.pool.Exec(context.Background(), `UPDATE emails SET status = 'enviado', enviado_em = now(),
		token = NULL`); err != nil {
		t.Fatal(err)
	}

	a.em(dia(2030, 6, 1))
	a.processar()
	a.processar()
	if a.status(id) != "cancelada" {
		t.Fatalf("status = %s", a.status(id))
	}
	if got := a.texto("SELECT count(*)::text FROM emails WHERE tipo = 'cancelamento'"); got != "1" {
		t.Fatalf("e-mails de cancelamento = %s", got)
	}
}

// Pagou no 90º dia e o servidor caiu antes do aviso. Na volta, no 91º, o
// pagamento é visto antes de cancelar; sem resposta do PagBank, não cancela.
func TestPagamentoFeitoAntesDaParadaEvitaOCancelamento(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 2, 1) // 2ª vence 10/02
	a.pagarAgora(token)
	a.em(dia(2030, 2, 3))
	a.processar()
	link := a.tokenDaParcela(id, 2)

	a.em(dia(2030, 5, 11)) // 90 dias
	a.processar()
	a.pagar(link)
	pedido := a.ultimoPedido().ID
	a.pb.Pagar(pedido, a.relogio()) // sem webhook

	a.em(dia(2030, 5, 12))
	a.pb.ForaDoAr = true
	if err := a.svc.ProcessarParcelas(context.Background()); !errors.Is(err, pagbank.ErrSemResposta) {
		t.Fatalf("erro = %v", err)
	}
	if a.status(id) != "inadimplente" {
		t.Fatalf("PagBank fora do ar: %s", a.status(id))
	}
	a.pb.ForaDoAr = false
	a.processar()
	if a.status(id) != "paga" {
		t.Fatalf("status = %s, pagamentos = %s, alertas = %s", a.status(id), a.pagamentos(), a.alertas())
	}
}

func as(a int, m time.Month, d, h, min int) time.Time {
	return time.Date(a, m, d, h, min, 0, 0, evento.Fuso)
}

// Na última hora do vencimento, o QR vale até o fim do dia seguinte, com o
// mesmo valor, e quita a parcela (ADR 0014).
func TestQRDaUltimaHoraValeNoDiaSeguinte(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 2, 1) // 5000 cada; 2ª vence 10/02
	a.pagarAgora(token)
	a.em(dia(2030, 2, 3))
	a.processar()
	link := a.tokenDaParcela(id, 2)

	a.em(as(2030, 2, 10, 23, 0)) // falta 1 hora exata: ainda o QR do dia
	doDia := a.pagar(link)
	if !doDia.ValidoAte.Equal(time.Date(2030, 2, 10, 23, 59, 59, 0, evento.Fuso)) {
		t.Fatalf("23:00: validade = %v", doDia.ValidoAte)
	}
	a.em(as(2030, 2, 10, 23, 1))
	estendido := a.pagar(link)
	if estendido.QRTexto == doDia.QRTexto || estendido.ValorCentavos != 5000 ||
		!estendido.ValidoAte.Equal(time.Date(2030, 2, 11, 23, 59, 59, 0, evento.Fuso)) {
		t.Fatalf("23:01: %+v", estendido)
	}
	pedido := a.ultimoPedido().ID

	// O mesmo QR na mesma hora, depois do último segundo do dia e no dia
	// seguinte, sem encargo.
	for _, quando := range []time.Time{as(2030, 2, 10, 23, 58),
		time.Date(2030, 2, 10, 23, 59, 59, 5e8, evento.Fuso), as(2030, 2, 11, 0, 0), as(2030, 2, 11, 22, 59)} {
		a.em(quando)
		d := a.pagar(link)
		if d.QRTexto != estendido.QRTexto || d.ValorCentavos != 5000 {
			t.Fatalf("%v: %+v", quando, d)
		}
		if qr, err := a.svc.QRTexto(context.Background(), link); err != nil || qr != d.QRTexto {
			t.Fatalf("%v: imagem com outro QR: %v", quando, err)
		}
	}

	// Na última hora do dia seguinte, já é outro, com o valor desse dia.
	a.em(as(2030, 2, 11, 23, 30))
	if d := a.pagar(link); d.QRTexto == estendido.QRTexto || d.ValorCentavos != 5102 { // 5000 + 100 + 1,67
		t.Fatalf("última hora do dia seguinte: %+v", d)
	}

	// Pago no dia seguinte, dentro da validade: quita, sem diferença de valor.
	a.conciliar(a.pb.Pagar(pedido, as(2030, 2, 11, 22, 0)))
	if a.status(id) != "paga" || !strings.HasSuffix(a.pagamentos(), "5000:true:") {
		t.Fatalf("status = %s, pagamentos = %s", a.status(id), a.pagamentos())
	}
}

// O QR criado na última hora do 90º dia adia o cancelamento até vencer, e só
// ele: no 91º dia o link não cria outro.
func TestCancelamentoEsperaOQRValido(t *testing.T) {
	for _, paga := range []bool{false, true} {
		t.Run("paga="+strconv.FormatBool(paga), func(t *testing.T) {
			a := montar(t)
			id, token := a.venda("pix", 3, 1) // 2ª vence 10/02; 3ª, 10/03
			a.pagarAgora(token)
			a.em(dia(2030, 3, 5))
			a.processar()
			link, outra := a.tokenDaParcela(id, 2), a.tokenDaParcela(id, 3)

			a.em(as(2030, 5, 11, 23, 30)) // 90 dias
			qr := a.pagar(link).QRTexto
			pedido := a.ultimoPedido().ID

			a.em(as(2030, 5, 12, 0, 10)) // 91 dias
			a.processar()
			if a.status(id) != "inadimplente" {
				t.Fatalf("91º dia com QR válido: %s", a.status(id))
			}
			if d := a.pagar(link); d.QRTexto != qr {
				t.Fatal("91º dia: outro QR")
			}
			if _, err := a.svc.Pagar(context.Background(), outra); !errors.Is(err, cobranca.ErrLinkInvalido) {
				t.Fatalf("91º dia criou QR para outra parcela: %v", err)
			}
			a.em(as(2030, 5, 12, 23, 30))
			if _, err := a.svc.Pagar(context.Background(), link); !errors.Is(err, cobranca.ErrLinkInvalido) {
				t.Fatalf("última hora do 91º dia estendeu de novo: %v", err)
			}
			quer := "cancelada"
			if paga { // sem webhook: a consulta vê antes de cancelar
				a.pb.Pagar(pedido, a.relogio())
				quer = "inadimplente" // a 3ª segue em atraso, há menos de 90 dias
			}
			a.em(as(2030, 5, 13, 0, 10))
			a.processar()
			if a.status(id) != quer {
				t.Fatalf("depois de vencido: %s; quer %s", a.status(id), quer)
			}
		})
	}
}
