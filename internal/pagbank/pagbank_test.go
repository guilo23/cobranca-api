package pagbank

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// respostaPix segue o exemplo de resposta da documentação (campos usados).
const respostaPix = `{"id":"ORDE_1","reference_id":"parcela-1-x","charges":[{"id":"CHAR_1",
	"reference_id":"parcela-1-x","status":"WAITING","amount":{"value":10000,"currency":"BRL",
	"summary":{"total":10000,"paid":0,"refunded":0}},"qr_code":{"id":"QRCO_1","text":"000201PIX"},
	"links":[{"rel":"QRCODE.PNG","href":"https://x/qr.png"}]}]}`

func TestCriarPedidoPix(t *testing.T) {
	var recebido map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/orders" || r.Header.Get("Authorization") != "Bearer tk" {
			t.Errorf("requisição: %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&recebido)
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, respostaPix)
	}))
	defer srv.Close()

	validade := time.Date(2030, 1, 15, 23, 59, 59, 0, time.UTC)
	p, err := NovoHTTP(srv.URL, "tk").CriarPedidoPix(context.Background(), NovoPix{
		ReferenceID: "parcela-1-x", Descricao: "Ingressos", ValorCentavos: 10000, ValidoAte: validade,
		Comprador: Comprador{"Ana", "ana@exemplo.com", "52998224725"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "ORDE_1" || p.QRTexto != "000201PIX" || len(p.Transacoes) != 1 || p.Transacoes[0].ID != "CHAR_1" {
		t.Fatalf("pedido = %+v", p)
	}
	b, _ := json.Marshal(recebido)
	for _, quer := range []string{`"tax_id":"52998224725"`, `"type":"PIX"`, `"expiration_date":"2030-01-15T20:59:59-03:00"`,
		`"value":10000`, `"reference_id":"parcela-1-x"`} {
		if !strings.Contains(string(b), quer) {
			t.Errorf("requisição sem %s: %s", quer, b)
		}
	}
	if strings.Contains(string(b), "notification_urls") {
		t.Error("notification_urls sem URL pública")
	}
}

func TestSemRespostaNaCriacao(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lento" {
			time.Sleep(200 * time.Millisecond)
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	c := NovoHTTP(srv.URL, "tk")
	// 5xx depois do envio: pode ter sido criado.
	if _, err := c.CriarPedidoPix(context.Background(), NovoPix{}); !errors.Is(err, ErrSemResposta) {
		t.Fatalf("5xx: %v", err)
	}
	c.http.Timeout = 50 * time.Millisecond
	c.base = srv.URL + "/lento"
	if _, err := c.CriarCheckout(context.Background(), NovoCheckout{}); !errors.Is(err, ErrSemResposta) {
		t.Fatalf("timeout: %v", err)
	}
}

func TestRecusaNaoEhSemResposta(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error_messages":[{"code":"40002"}]}`)
	}))
	defer srv.Close()
	_, err := NovoHTTP(srv.URL, "tk").CriarPedidoPix(context.Background(), NovoPix{})
	if _, ok := errors.AsType[Erro](err); !ok || errors.Is(err, ErrSemResposta) {
		t.Fatalf("erro = %v", err)
	}
}

func TestCriarCheckout(t *testing.T) {
	var recebido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		recebido = string(b)
		io.WriteString(w, `{"id":"CHEC_1","links":[{"rel":"SELF","href":"x"},{"rel":"PAY","href":"https://pagar/CHEC_1"}]}`)
	}))
	defer srv.Close()
	ch, err := NovoHTTP(srv.URL, "tk").CriarCheckout(context.Background(), NovoCheckout{
		ReferenceID: "r", ValorCentavos: 500, NotificacaoURL: "https://s/api/pagbank", RetornoURL: "https://s/pagar/T",
	})
	if err != nil || ch.ID != "CHEC_1" || ch.LinkPagamento != "https://pagar/CHEC_1" {
		t.Fatalf("checkout = %+v, %v", ch, err)
	}
	for _, quer := range []string{`"type":"CREDIT_CARD"`, `"payment_notification_urls":["https://s/api/pagbank"]`,
		`"redirect_url":"https://s/pagar/T"`, `"customer_modifiable":true`} {
		if !strings.Contains(recebido, quer) {
			t.Errorf("requisição sem %s: %s", quer, recebido)
		}
	}
}

func TestLerPedidoPago(t *testing.T) {
	p, err := LerPedido([]byte(`{"id":"ORDE_1","charges":[{"id":"CHAR_1","status":"PAID",
		"paid_at":"2030-01-15T10:01:00-03:00","amount":{"value":100,"summary":{"paid":100,"refunded":30}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	tr := p.Transacoes[0]
	if !tr.Paga() || tr.Devolvido != 30 || tr.PagoEm.Hour() != 10 {
		t.Fatalf("transação = %+v", tr)
	}
	// Cartão em 3x com juros do comprador, como o sandbox mandou em 13/12/2026.
	p, err = LerPedido([]byte(`{"id":"ORDE_2","charges":[{"id":"CHAR_2","status":"PAID","amount":{"value":6424,
		"summary":{"total":6424,"paid":6424,"refunded":0},"fees":{"buyer":{"interest":{"total":424,"installments":3}}}}}]}`))
	if err != nil || p.Transacoes[0].JurosComprador != 424 || p.Transacoes[0].Pago != 6424 {
		t.Fatalf("pedido = %+v, erro = %v", p, err)
	}
	if _, err := LerPedido([]byte(`{}`)); err == nil {
		t.Fatal("pedido sem id aceito")
	}
}
