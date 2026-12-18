package web

import (
	"bytes"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
)

var linkDePagamento = regexp.MustCompile(`href="(/pagar/[A-Z0-9]+)"`)

func TestFluxoDePagamentoPix(t *testing.T) {
	pb := falso.Novo()
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true, PagBank: pb})
	a.entrar(t)
	formulario := a.aprovar(t, venda)

	comprador := ambiente{url: a.url, cliente: &http.Client{CheckRedirect: a.cliente.CheckRedirect}}
	_, corpo := comprador.pedir(t, "POST", formulario, url.Values{"nome": {"Bruno"}, "cpf": {"11144477735"}})
	m := linkDePagamento.FindStringSubmatch(corpo)
	if m == nil {
		t.Fatalf("sem link de pagamento: %s", corpo)
	}
	link := m[1]

	resp, corpo := comprador.pedir(t, "GET", link, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "R$ 200,00") || !strings.Contains(corpo, "00020126PIX-") {
		t.Fatalf("página do Pix: %d %s", resp.StatusCode, corpo)
	}
	// O botão de copiar aponta para o código e só aparece com o script.
	if !regexp.MustCompile(`<textarea id="pix-codigo" readonly[^>]*>00020126PIX-`).MatchString(corpo) ||
		!strings.Contains(corpo, `<button type="button" data-copiar="pix-codigo" hidden>`) ||
		!strings.Contains(corpo, `<script src="/static/copiar.js" defer>`) || !strings.Contains(corpo, `role="status" data-copiado`) {
		t.Error("Pix sem o botão de copiar")
	}
	if resp, js := comprador.pedir(t, "GET", "/static/copiar.js", nil); resp.StatusCode != http.StatusOK || !strings.Contains(js, "clipboard") {
		t.Errorf("copiar.js: %d", resp.StatusCode)
	}
	resp, corpo = comprador.pedir(t, "GET", link+"/qr.png", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(corpo, "\x89PNG") {
		t.Fatalf("imagem do QR: %d", resp.StatusCode)
	}

	// Aviso de pedido que o PagBank não conhece é recusado; o verdadeiro quita.
	pedidos := pb.Pedidos()
	enviar := func(corpo []byte) int {
		req, _ := http.NewRequest("POST", a.url+"/api/pagbank", bytes.NewReader(corpo))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := enviar([]byte(`{"id":"ORDE_FALSO"}`)); got != http.StatusBadRequest {
		t.Fatalf("pedido desconhecido: %d", got)
	}
	if a.status(t) != "aguardando_pagamento" {
		t.Fatal("pedido desconhecido mudou a venda")
	}
	pago := pb.Webhook(pb.Pagar(pedidos[0].ID, time.Now()))
	for range 2 {
		if got := enviar(pago); got != http.StatusNoContent {
			t.Fatalf("webhook: %d", got)
		}
	}
	if a.status(t) != "paga" {
		t.Fatalf("status = %s", a.status(t))
	}
	if _, corpo = comprador.pedir(t, "GET", link, nil); !strings.Contains(corpo, "Pagamento confirmado") {
		t.Fatal("parcela quitada sem confirmação na página")
	}

	// Devolução bloqueia; o admin libera.
	enviar(pb.Webhook(pb.Devolver(pedidos[0].ID, 20000)))
	_, corpo = a.pedir(t, "GET", "/cobrancas", nil)
	if !strings.Contains(corpo, "Entrada bloqueada") {
		t.Fatal("bloqueio fora da tela")
	}
	if corpo = a.postar(t, venda+"/liberar-entrada", nil); !strings.Contains(corpo, "Entrada liberada.") || strings.Contains(corpo, "Entrada bloqueada") {
		t.Fatal("liberar entrada")
	}

	if resp, _ = comprador.pedir(t, "GET", "/pagar/NAOEXISTE", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("link inexistente: %d", resp.StatusCode)
	}
}

func TestPagamentoIndisponivelSemPagBank(t *testing.T) {
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true})
	a.entrar(t)
	formulario := a.aprovar(t, venda)
	_, corpo := a.pedir(t, "POST", formulario, url.Values{"nome": {"Bruno"}, "cpf": {"11144477735"}})
	link := linkDePagamento.FindStringSubmatch(corpo)[1]
	if resp, corpo := a.pedir(t, "GET", link, nil); resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(corpo, "indisponível") {
		t.Fatalf("sem PagBank: %d", resp.StatusCode)
	}
	// Novo link pelo painel, que invalida o anterior.
	novo := linkDePagamento.FindStringSubmatch(a.postar(t, venda+"/link-pagamento", nil))[1]
	if resp, _ := a.pedir(t, "GET", link, nil); novo == link || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("link antigo: %d", resp.StatusCode)
	}
}

func TestCartaoRedirecionaParaOCheckout(t *testing.T) {
	pb := falso.Novo()
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true, PagBank: pb})
	if _, err := a.pool.Exec(t.Context(), "UPDATE vendas SET metodo = 'cartao', parcelas = NULL"); err != nil {
		t.Fatal(err)
	}
	a.entrar(t)
	formulario := a.aprovar(t, venda)
	_, corpo := a.pedir(t, "POST", formulario, url.Values{"nome": {"Bruno"}, "cpf": {"11144477735"}})
	link := linkDePagamento.FindStringSubmatch(corpo)[1]
	resp, _ := a.pedir(t, "GET", link, nil)
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "https://pagamento.exemplo/CHEC_") {
		t.Fatalf("cartão: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Expirar a venda inativa o Checkout.
	a.postar(t, venda+"/expirar", nil)
	if len(pb.Inativados) != 1 {
		t.Fatalf("inativados = %v", pb.Inativados)
	}
}

func TestRecusaDoPagBankAvisaCompradorEPainel(t *testing.T) {
	pb := falso.Novo()
	pb.Recusar = "O PagBank não aceitou o pedido: " + pagbank.MotivoEmailDaConta + "."
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true, PagBank: pb})
	a.entrar(t)
	formulario := a.aprovar(t, venda)
	comprador := ambiente{url: a.url, cliente: &http.Client{}}
	_, corpo := comprador.pedir(t, "POST", formulario, url.Values{"nome": {"Bruno"}, "cpf": {"11144477735"}})
	link := linkDePagamento.FindStringSubmatch(corpo)[1]

	resp, corpo := comprador.pedir(t, "GET", link, nil)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(corpo, "Não foi possível gerar o pagamento") ||
		!strings.Contains(corpo, "Já avisamos quem atende você") || strings.Contains(corpo, "e-mail do comprador") {
		t.Fatalf("página do comprador: %d", resp.StatusCode)
	}
	if _, corpo = a.pedir(t, "GET", "/alertas", nil); !strings.Contains(corpo, "o e-mail do comprador é o mesmo da conta PagBank") {
		t.Fatal("alerta fora do painel")
	}
}
