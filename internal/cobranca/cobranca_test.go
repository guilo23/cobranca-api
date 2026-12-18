package cobranca_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
	"github.com/guilo23/cobranca-api/internal/testebanco"
	"github.com/guilo23/cobranca-api/internal/venda"
)

var inicio = time.Date(2030, 1, 15, 10, 0, 0, 0, evento.Fuso)

type ambiente struct {
	t     *testing.T
	pool  *pgxpool.Pool
	pb    *falso.PagBank
	svc   *cobranca.Servico
	agora time.Time
	mu    sync.Mutex
}

func montar(t *testing.T) *ambiente {
	t.Helper()
	a := &ambiente{t: t, pool: testebanco.Migrado(t), pb: falso.Novo(), agora: inicio}
	a.svc = cobranca.Novo(a.pool, a.pb, a.relogio, "https://cobranca.exemplo")
	if _, err := a.pool.Exec(context.Background(), `INSERT INTO eventos (nome, data, local, preco_pacote_centavos,
		ingressos_no_pacote, preco_extra_centavos, capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status)
		VALUES ('Festa', '2030-06-10', 'Salão', 10000, 1, 10000, 100, 10, '2030-01-01', '2030-06-01', 'publicado')`); err != nil {
		t.Fatal(err)
	}
	return a
}

func (a *ambiente) relogio() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.agora
}

func (a *ambiente) em(t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.agora = t
}

// venda cria uma venda aguardando pagamento, com a cobrança, e devolve o id
// e o token do link da 1ª parcela.
func (a *ambiente) venda(metodo string, parcelas, quantidade int) (int64, string) {
	a.t.Helper()
	ctx := context.Background()
	var id int64
	var token string
	var nParcelas *int
	if metodo == "pix" {
		nParcelas = &parcelas
	}
	var dia *int
	if parcelas > 1 {
		d := 10
		dia = &d
	}
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `WITH c AS (INSERT INTO clientes (cpf, nome, email, telefone)
				VALUES (lpad((floor(random() * 1e11))::bigint::text, 11, '0'), 'Ana', 'ana@exemplo.com', '1199')
				RETURNING id)
			INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo,
				preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos, quantidade_extras,
				valor_total_centavos, metodo, parcelas, dia_pagamento, status)
			SELECT 1, c.id, 'Ana', 'ana@exemplo.com', '1199', $1, 'pacote', 10000, 1, 10000, $1 - 1, $1 * 10000,
				$2, $3, $4, 'aguardando_pagamento' FROM c RETURNING id`,
			quantidade, metodo, nParcelas, dia).Scan(&id); err != nil {
			return err
		}
		var err error
		token, err = cobranca.Criar(ctx, tx, id)
		return err
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return id, token
}

func (a *ambiente) pagar(token string) cobranca.Destino {
	a.t.Helper()
	d, err := a.svc.Pagar(context.Background(), token)
	if err != nil {
		a.t.Fatal(err)
	}
	return d
}

func (a *ambiente) texto(sql string, args ...any) (s string) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		a.t.Fatal(err)
	}
	return s
}

func (a *ambiente) status(vendaID int64) string {
	return a.texto("SELECT status FROM vendas WHERE id = $1", vendaID)
}

// pagamentos resume como "valor:quitou:motivo", na ordem de registro.
func (a *ambiente) pagamentos() string {
	return a.texto(`SELECT coalesce(string_agg(valor_centavos || ':' || quitou || ':' || motivo, ' | ' ORDER BY id), '')
		FROM pagamentos`)
}

func (a *ambiente) alertas() string {
	return a.texto(`SELECT coalesce(string_agg(mensagem, ' | ' ORDER BY id), '') FROM alertas`)
}

func (a *ambiente) conciliar(p pagbank.Pedido) {
	a.t.Helper()
	if err := a.svc.Conciliar(context.Background(), p); err != nil {
		a.t.Fatal(err)
	}
}

// pedidoPix devolve o único pedido Pix criado no falso.
func (a *ambiente) ultimoPedido() pagbank.Pedido {
	a.t.Helper()
	ps := a.pb.Pedidos()
	return ps[len(ps)-1]
}

func TestSomaDasParcelasIgualAoTotal(t *testing.T) {
	for _, total := range []int64{100, 101, 999, 10000, 12345, 99999, 100001} {
		for n := 1; n <= 12; n++ {
			v := cobranca.Dividir(total, n)
			var soma int64
			for i, x := range v {
				soma += x
				if i > 0 && x != v[1] || x > v[0] {
					t.Fatalf("Dividir(%d, %d) = %v", total, n, v)
				}
			}
			if soma != total || len(v) != n {
				t.Fatalf("Dividir(%d, %d) = %v", total, n, v)
			}
		}
	}

	a := montar(t)
	id, _ := a.venda("pix", 3, 1) // R$ 100 em 3
	got := a.texto(`SELECT string_agg(p.numero || '=' || p.valor_centavos, ' ' ORDER BY p.numero)
		FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id WHERE c.venda_id = $1`, id)
	if got != "1=3334 2=3333 3=3333" {
		t.Fatalf("parcelas = %s", got)
	}
	// A regra de encargos fica gravada na cobrança.
	if got := a.texto("SELECT multa_bp || ' ' || juros_mes_bp || ' ' || dias_no_mes FROM cobrancas"); got != "200 100 30" {
		t.Fatalf("regra = %s", got)
	}
	// Só a 1ª parcela tem link nesta fase.
	if got := a.texto("SELECT count(*)::text FROM parcelas WHERE link_token_hash IS NOT NULL"); got != "1" {
		t.Fatalf("links = %s", got)
	}
	cartao, _ := a.venda("cartao", 0, 2)
	if got := a.texto(`SELECT count(*) || ':' || sum(valor_centavos) FROM parcelas p
		JOIN cobrancas c ON c.id = p.cobranca_id WHERE c.venda_id = $1`, cartao); got != "1:20000" {
		t.Fatalf("cartão = %s", got)
	}
}

func TestMesmoQRReaproveitadoNoDia(t *testing.T) {
	a := montar(t)
	_, token := a.venda("pix", 1, 1)

	// Acessos simultâneos criam um pedido só.
	var wg sync.WaitGroup
	qrs := make([]string, 6)
	for i := range qrs {
		wg.Go(func() { qrs[i] = a.pagar(token).QRTexto })
	}
	wg.Wait()
	a.em(inicio.Add(12*time.Hour + 59*time.Minute)) // 22:59
	d := a.pagar(token)
	for _, qr := range qrs {
		if qr != d.QRTexto {
			t.Fatalf("QRs diferentes no mesmo dia: %v e %s", qrs, d.QRTexto)
		}
	}
	if a.pb.PedidosPix != 1 || d.ValorCentavos != 10000 {
		t.Fatalf("pedidos = %d, valor = %d", a.pb.PedidosPix, d.ValorCentavos)
	}
	if !d.ValidoAte.Equal(time.Date(2030, 1, 15, 23, 59, 59, 0, evento.Fuso)) {
		t.Fatalf("validade = %v", d.ValidoAte)
	}

	a.em(inicio.Add(14 * time.Hour)) // 00:00 do dia seguinte
	if d2 := a.pagar(token); d2.QRTexto == d.QRTexto || a.pb.PedidosPix != 2 {
		t.Fatalf("dia seguinte reaproveitou o QR (pedidos = %d)", a.pb.PedidosPix)
	}
}

// Com o pool menor que o número de acessos, quem tem a trava da parcela não
// pode depender de outra conexão (no CI, com 2 CPUs, o pool tem 4 conexões).
func TestAcessosSimultaneosComPoolPequeno(t *testing.T) {
	a := montar(t)
	_, token := a.venda("pix", 1, 1)
	cfg, err := pgxpool.ParseConfig(a.pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 2
	pequeno, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pequeno.Close)
	svc := cobranca.Novo(pequeno, a.pb, a.relogio, "https://cobranca.exemplo")

	ctx, cancelar := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelar()
	var wg sync.WaitGroup
	erros := make([]error, 6)
	for i := range erros {
		wg.Go(func() { _, erros[i] = svc.Pagar(ctx, token) })
	}
	wg.Wait()
	if err := errors.Join(erros...); err != nil {
		t.Fatalf("acessos simultâneos travaram: %v", err)
	}
	if a.pb.PedidosPix != 1 {
		t.Fatalf("pedidos = %d", a.pb.PedidosPix)
	}
}

func TestTimeoutDeixaOrfaoMasNaoDuplicaAParcela(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 1, 1)
	a.pb.PerderResposta = true
	if _, err := a.svc.Pagar(context.Background(), token); !errors.Is(err, pagbank.ErrSemResposta) {
		t.Fatalf("erro = %v", err)
	}
	// A tentativa fica gravada, com a falha, mesmo com o erro.
	if got := a.texto("SELECT count(*) || ':' || count(falha) FROM pedidos_pagbank"); got != "1:1" {
		t.Fatalf("tentativas:falhas = %s", got)
	}
	a.pagar(token)
	pedidos := a.pb.Pedidos()
	if len(pedidos) != 2 {
		t.Fatalf("pedidos no PagBank = %d", len(pedidos))
	}
	// O comprador paga o QR que viu; o órfão (que ele nunca viu) também é pago.
	a.conciliar(a.pb.Pagar(pedidos[1].ID, inicio.Add(time.Minute)))
	a.conciliar(a.pb.Pagar(pedidos[0].ID, inicio.Add(2*time.Minute)))

	if got := a.texto(`SELECT count(*) || ':' || count(quitada_em) FROM parcelas`); got != "1:1" {
		t.Fatalf("parcelas = %s", got)
	}
	if got := a.pagamentos(); got != "10000:true: | 10000:false:a parcela já estava paga" {
		t.Fatalf("pagamentos = %s", got)
	}
	if a.status(id) != "paga" || !strings.Contains(a.alertas(), "não foi aceito automaticamente porque a parcela já estava paga") {
		t.Fatalf("status = %s, alertas = %s", a.status(id), a.alertas())
	}
	// O órfão ficou identificado pelo reference_id.
	if got := a.texto("SELECT count(pagbank_id)::text FROM pedidos_pagbank"); got != "2" {
		t.Fatalf("pedidos identificados = %s", got)
	}
}

func TestWebhookRepetidoOuForaDeOrdem(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 1, 1)
	a.pagar(token)
	ctx := context.Background()
	webhook := func(p pagbank.Pedido) error {
		return a.svc.ReceberWebhook(ctx, a.pb.Webhook(p))
	}

	pago := a.pb.Pagar(a.ultimoPedido().ID, inicio.Add(time.Hour))
	for range 3 {
		if err := webhook(pago); err != nil {
			t.Fatal(err)
		}
	}
	devolvido := a.pb.Devolver(pago.ID, 10000)
	if err := webhook(devolvido); err != nil {
		t.Fatal(err)
	}
	// Avisos antigos chegando depois não desfazem nada.
	for _, p := range []pagbank.Pedido{pago, devolvido, pago} {
		if err := webhook(p); err != nil {
			t.Fatal(err)
		}
	}
	if got := a.pagamentos(); got != "10000:true:" {
		t.Fatalf("pagamentos = %s", got)
	}
	if got := a.texto("SELECT devolvido_centavos::text FROM pagamentos"); got != "10000" {
		t.Fatalf("devolvido = %s", got)
	}
	if a.status(id) != "paga" || strings.Count(a.alertas(), "O PagBank devolveu") != 1 {
		t.Fatalf("status = %s, alertas = %s", a.status(id), a.alertas())
	}

	// Pedido que o PagBank não conhece é guardado e recusado.
	if err := a.svc.ReceberWebhook(ctx, []byte(`{"id":"ORDE_FALSO"}`)); !errors.Is(err, cobranca.ErrPedidoDesconhecido) {
		t.Fatalf("erro = %v", err)
	}
	if got := a.texto("SELECT count(*) || ':' || count(*) FILTER (WHERE erro <> '') FROM webhooks_recebidos"); got != "8:1" {
		t.Fatalf("webhooks = %s", got)
	}
}

// O corpo do aviso não é assinado (o sandbox não manda assinatura): vale só o
// que a consulta ao PagBank devolve.
func TestWebhookForjadoNaoQuita(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 1, 1)
	a.pagar(token)
	ctx := context.Background()
	forjado := a.pb.Webhook(a.pb.Pagar(a.ultimoPedido().ID, inicio.Add(time.Hour)))
	a.pb.Desfazer(a.ultimoPedido().ID) // no PagBank continua aguardando
	if err := a.svc.ReceberWebhook(ctx, forjado); err != nil {
		t.Fatal(err)
	}
	if a.status(id) != "aguardando_pagamento" || a.pagamentos() != "" {
		t.Fatalf("status = %s, pagamentos = %s", a.status(id), a.pagamentos())
	}
	for _, corpo := range []string{`lixo`, `{"reference_id":"x"}`} {
		if err := a.svc.ReceberWebhook(ctx, []byte(corpo)); !errors.Is(err, cobranca.ErrCorpo) {
			t.Fatalf("%s: erro = %v", corpo, err)
		}
	}
}

// O comprador fechar a página no meio da chamada não perde o pedido criado.
func TestPagarComCompradorQueDesiste(t *testing.T) {
	a := montar(t)
	_, token := a.venda("pix", 1, 1)
	ctx, cancelar := context.WithCancel(context.Background())
	a.pb.AntesDeCriar = cancelar
	if _, err := a.svc.Pagar(ctx, token); err != nil {
		t.Fatal(err)
	}
	a.pb.AntesDeCriar = nil
	if got := a.texto("SELECT count(pagbank_id) || ':' || count(falha) FROM pedidos_pagbank"); got != "1:0" {
		t.Fatalf("pedidos identificados:com falha = %s", got)
	}
	a.pagar(token) // reaproveita o QR
	if a.pb.PedidosPix != 1 {
		t.Fatalf("pedidos Pix = %d", a.pb.PedidosPix)
	}
}

func TestWebhookPerdidoRecuperadoPelaConsulta(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 1, 1)
	a.pagar(token)
	a.pb.Pagar(a.ultimoPedido().ID, inicio.Add(time.Hour)) // sem webhook
	a.em(inicio.Add(2 * time.Hour))
	ctx := context.Background()
	if err := a.svc.ConsultarAbertos(ctx); err != nil {
		t.Fatal(err)
	}
	if a.status(id) != "paga" || a.pagamentos() != "10000:true:" {
		t.Fatalf("status = %s, pagamentos = %s", a.status(id), a.pagamentos())
	}
	// Pago, deixa de ser consultado.
	if got := a.texto("SELECT count(*)::text FROM pedidos_pagbank WHERE encerrado_em IS NULL"); got != "0" {
		t.Fatalf("abertos = %s", got)
	}
}

func TestQRVencidoPagoNaoQuitaEAlerta(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 1, 1)
	a.pagar(token)
	// Pago às 00:10 do dia seguinte, depois da validade.
	a.em(inicio.Add(16 * time.Hour))
	a.conciliar(a.pb.Pagar(a.ultimoPedido().ID, inicio.Add(14*time.Hour+10*time.Minute)))
	if got := a.pagamentos(); got != "10000:false:o comprador pagou o código Pix depois de ele vencer" {
		t.Fatalf("pagamentos = %s", got)
	}
	if a.status(id) != "aguardando_pagamento" || !strings.Contains(a.alertas(), "escolha entre aceitar o pagamento como está") {
		t.Fatalf("status = %s, alertas = %s", a.status(id), a.alertas())
	}
	if d := a.pagar(token); d.Quitada {
		t.Fatal("parcela quitada por QR vencido")
	}
}

func TestDevolucaoBloqueiaAEntrada(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 1, 1)
	a.pagar(token)
	pedido := a.ultimoPedido().ID
	a.conciliar(a.pb.Pagar(pedido, inicio.Add(time.Minute)))
	// Estorno parcial (uma cortesia, por exemplo) também bloqueia.
	a.conciliar(a.pb.Devolver(pedido, 1000))

	bloqueio := func() string {
		return a.texto("SELECT coalesce(bloqueio_motivo, '') FROM vendas WHERE id = $1", id)
	}
	if !strings.Contains(bloqueio(), "R$ 10,00") || a.status(id) != "paga" {
		t.Fatalf("bloqueio = %q, status = %s", bloqueio(), a.status(id))
	}
	ctx := context.Background()
	if err := a.svc.LiberarEntrada(ctx, id); err != nil {
		t.Fatal(err)
	}
	if bloqueio() != "" {
		t.Fatal("continuou bloqueada")
	}
	if _, ok := errors.AsType[venda.Recusa](a.svc.LiberarEntrada(ctx, id)); !ok {
		t.Fatal("liberar duas vezes não foi recusado")
	}
	// Uma devolução maior depois bloqueia de novo.
	a.conciliar(a.pb.Devolver(pedido, 10000))
	if !strings.Contains(bloqueio(), "R$ 100,00") {
		t.Fatalf("bloqueio = %q", bloqueio())
	}
}

func TestPixParceladoVaiParaParcelando(t *testing.T) {
	a := montar(t)
	id, token := a.venda("pix", 3, 1)
	if d := a.pagar(token); d.ValorCentavos != 3334 || d.Numero != 1 || d.Total != 3 {
		t.Fatalf("destino = %+v", d)
	}
	a.conciliar(a.pb.Pagar(a.ultimoPedido().ID, inicio.Add(time.Minute)))
	if a.status(id) != "parcelando" {
		t.Fatalf("status = %s", a.status(id))
	}
	if d := a.pagar(token); !d.Quitada {
		t.Fatal("parcela paga sem aparecer como quitada")
	}
}

func TestCartaoComCheckout(t *testing.T) {
	a := montar(t)
	id, token := a.venda("cartao", 0, 2)
	d := a.pagar(token)
	if d.URLCheckout == "" || a.pagar(token).URLCheckout != d.URLCheckout || a.pb.Checkouts != 1 {
		t.Fatalf("checkout = %+v, criados = %d", d, a.pb.Checkouts)
	}
	// Perto de vencer, cria outro.
	a.em(inicio.Add(24*time.Hour - 10*time.Minute))
	if a.pagar(token); a.pb.Checkouts != 2 {
		t.Fatalf("criados = %d", a.pb.Checkouts)
	}
	// Pago no Checkout dois dias depois: cartão não tem validade nossa.
	a.em(inicio.Add(48 * time.Hour))
	a.conciliar(a.pb.PagarCheckout("CHEC_0001", inicio.Add(23*time.Hour)))
	if a.status(id) != "paga" || a.pagamentos() != "20000:true:" {
		t.Fatalf("status = %s, pagamentos = %s", a.status(id), a.pagamentos())
	}
	if d := a.pagar(token); !d.Quitada {
		t.Fatal("venda paga sem a confirmação no link")
	}
}

// Parcelado no cartão, os juros são do comprador (configuração da conta): o
// PagBank cobra a mais e informa os juros à parte. A parcela quita.
func TestCartaoParceladoComJurosDoComprador(t *testing.T) {
	a := montar(t)
	id, token := a.venda("cartao", 0, 1)
	a.pagar(token)
	a.pb.JurosCartao = 424
	if err := a.svc.ReceberWebhook(context.Background(),
		a.pb.Webhook(a.pb.PagarCheckout("CHEC_0001", inicio.Add(time.Hour)))); err != nil {
		t.Fatal(err)
	}
	if a.status(id) != "paga" || a.pagamentos() != "10424:true:" {
		t.Fatalf("status = %s, pagamentos = %s, alertas = %s", a.status(id), a.pagamentos(), a.alertas())
	}
	if got := a.texto("SELECT juros_centavos::text FROM pagamentos"); got != "424" {
		t.Fatalf("juros = %s", got)
	}
}

// O PagBank também manda avisos no formato antigo (notificationCode), sem o
// pedido: são guardados e ignorados, sem pedir reenvio.
func TestAvisoNoFormatoAntigoIgnorado(t *testing.T) {
	a := montar(t)
	corpo := []byte("notificationCode=35286B-EEBCF3BCF379-1AA4C7AF87CD-1846E0&notificationType=transaction")
	if err := a.svc.ReceberWebhook(context.Background(), corpo); err != nil {
		t.Fatal(err)
	}
	if got := a.texto("SELECT erro FROM webhooks_recebidos"); !strings.Contains(got, "formato antigo") {
		t.Fatalf("erro = %q", got)
	}
}

func TestVendaEncerradaDesligaLinkEInativaCheckout(t *testing.T) {
	a := montar(t)
	id, token := a.venda("cartao", 0, 1)
	a.pagar(token)
	ctx := context.Background()
	if _, err := a.pool.Exec(ctx, "UPDATE vendas SET status = 'expirada' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Pagar(ctx, token); !errors.Is(err, cobranca.ErrLinkInvalido) {
		t.Fatalf("erro = %v", err)
	}
	for range 2 {
		if err := a.svc.InativarCheckouts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(a.pb.Inativados) != 1 {
		t.Fatalf("inativados = %v", a.pb.Inativados)
	}
	// Pagamento de venda encerrada é registrado, não quita e alerta.
	a.conciliar(a.pb.PagarCheckout("CHEC_0001", inicio.Add(time.Hour)))
	if got := a.pagamentos(); got != "10000:false:a venda está expirada" {
		t.Fatalf("pagamentos = %s", got)
	}
}

func TestNovoLinkInvalidaOAnterior(t *testing.T) {
	a := montar(t)
	id, antigo := a.venda("pix", 1, 1)
	ctx := context.Background()
	novo, err := a.svc.NovoLink(ctx, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Pagar(ctx, antigo); !errors.Is(err, cobranca.ErrLinkInvalido) {
		t.Fatalf("erro = %v", err)
	}
	a.pagar(novo)
}

func TestSemPagBankIndisponivel(t *testing.T) {
	a := montar(t)
	_, token := a.venda("pix", 1, 1)
	svc := cobranca.Novo(a.pool, nil, a.relogio, "")
	if _, err := svc.Pagar(context.Background(), token); !errors.Is(err, cobranca.ErrIndisponivel) {
		t.Fatalf("erro = %v", err)
	}
}

func TestWebhookEConsultaSimultaneosRegistramUmPagamento(t *testing.T) {
	a := montar(t)
	_, token := a.venda("pix", 1, 1)
	a.pagar(token)
	pago := a.pb.Pagar(a.ultimoPedido().ID, inicio.Add(time.Minute))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := a.svc.Conciliar(context.Background(), pago); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if err := a.svc.ConsultarAbertos(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := a.pagamentos(); got != "10000:true:" {
		t.Fatalf("pagamentos = %s", got)
	}
}

func TestRecusaDoPagBankAlertaUmaVezPorVenda(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	vendaID, token := a.venda("pix", 1, 1)
	a.pb.Recusar = pagbank.Erro("O PagBank não aceitou o pedido: " + pagbank.MotivoEmailDaConta + ".")
	tentar := func(token string) {
		t.Helper()
		if _, err := a.svc.Pagar(ctx, token); !errors.Is(err, cobranca.ErrRecusado) || !errors.Is(err, a.pb.Recusar) {
			t.Fatalf("erro = %v", err)
		}
	}
	abertos := func(vendaID int64) string {
		return a.texto(`SELECT count(*)::text FROM alertas WHERE venda_id = $1 AND tipo = 'pagbank_recusou' AND resolvido_em IS NULL`, vendaID)
	}

	// O comprador recarrega a página: um só alerta, com o motivo.
	tentar(token)
	tentar(token)
	if abertos(vendaID) != "1" || !strings.Contains(a.alertas(), "parcela 1 de 1 não pôde ser gerado. O PagBank não aceitou o pedido: o e-mail do comprador é o mesmo da conta PagBank") ||
		!strings.Contains(a.alertas(), `use "Corrigir e-mail" na venda`) {
		t.Fatalf("alertas: %s", a.alertas())
	}
	if a.texto("SELECT count(*)::text FROM pedidos_pagbank WHERE falha IS NOT NULL") != "2" {
		t.Error("tentativa recusada sem o registro da falha")
	}

	// Outra venda, no cartão, tem o próprio alerta.
	outra, tokenCartao := a.venda("cartao", 1, 1)
	tentar(tokenCartao)
	if abertos(outra) != "1" {
		t.Error("recusa no cartão sem alerta")
	}

	// Resolvido o alerta, uma nova recusa volta a avisar.
	var usuario int64
	if err := a.pool.QueryRow(ctx, "INSERT INTO usuarios (email, nome, senha_hash, papel) VALUES ('a@x.com', 'Ana', 'x', 'admin') RETURNING id").Scan(&usuario); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool.Exec(ctx, "UPDATE alertas SET resolvido_em = now(), resolvido_por = $1 WHERE venda_id = $2", usuario, vendaID); err != nil {
		t.Fatal(err)
	}
	tentar(token)
	if abertos(vendaID) != "1" || a.texto("SELECT count(*)::text FROM alertas WHERE venda_id = $1", vendaID) != "2" {
		t.Fatal("nova recusa depois de resolvido não alertou")
	}

	// Sem resposta não é recusa: só o log, sem alerta.
	a.pb.Recusar = ""
	semResposta, tokenSem := a.venda("pix", 1, 1)
	a.pb.PerderResposta = true
	if _, err := a.svc.Pagar(ctx, tokenSem); err == nil || errors.Is(err, cobranca.ErrRecusado) {
		t.Fatalf("sem resposta: %v", err)
	}
	if abertos(semResposta) != "0" {
		t.Error("falta de resposta gerou alerta")
	}

	// Corrigida a causa, o mesmo link gera o Pix.
	if d := a.pagar(token); d.QRTexto == "" {
		t.Fatal("sem QR depois de corrigida a causa")
	}
}
