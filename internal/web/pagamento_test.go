package web

import (
	"bytes"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
)

var linkDePagamento = regexp.MustCompile(`href="(/pagar/[A-Z0-9]+)"`)

func TestFluxoDePagamentoPix(t *testing.T) {
	pb := falso.Novo()
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true, PagBank: pb})
	a.entrar(t)
	formulario := linkDoFormulario.FindStringSubmatch(a.postar(t, venda+"/aprovar", nil))[1]

	comprador := ambiente{url: a.url, cliente: &http.Client{CheckRedirect: a.cliente.CheckRedirect}}
	_, corpo := comprador.pedir(t, "POST", formulario, url.Values{"nome": {"Ana", "Bruno"}, "cpf": {"52998224725", "11144477735"}})
	m := linkDePagamento.FindStringSubmatch(corpo)
	if m == nil {
		t.Fatalf("sem link de pagamento: %s", corpo)
	}
	link := m[1]

	resp, corpo := comprador.pedir(t, "GET", link, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "R$ 200,00") || !strings.Contains(corpo, "00020126PIX-") {
		t.Fatalf("página do Pix: %d %s", resp.StatusCode, corpo)
	}
	resp, corpo = comprador.pedir(t, "GET", link+"/qr.png", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(corpo, "\x89PNG") {
		t.Fatalf("imagem do QR: %d", resp.StatusCode)
	}

	// Webhook com assinatura falsa é recusado; com a verdadeira, quita.
	pedidos := pb.Pedidos()
	corpoWebhook, assinatura := pb.Webhook(pb.Pagar(pedidos[0].ID, time.Now()))
	enviar := func(sig string) int {
		req, _ := http.NewRequest("POST", a.url+"/api/pagbank", bytes.NewReader(corpoWebhook))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-payload-signature", sig)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := enviar("MEUCIQ=="); got != http.StatusUnauthorized {
		t.Fatalf("assinatura falsa: %d", got)
	}
	if a.status(t) != "aguardando_pagamento" {
		t.Fatal("assinatura falsa mudou a venda")
	}
	for range 2 {
		if got := enviar(assinatura); got != http.StatusNoContent {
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
	corpoWebhook, assinatura = pb.Webhook(pb.Devolver(pedidos[0].ID, 20000))
	enviar(assinatura)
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
	formulario := linkDoFormulario.FindStringSubmatch(a.postar(t, venda+"/aprovar", nil))[1]
	_, corpo := a.pedir(t, "POST", formulario, url.Values{"nome": {"Ana", "Bruno"}, "cpf": {"52998224725", "11144477735"}})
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
	formulario := linkDoFormulario.FindStringSubmatch(a.postar(t, venda+"/aprovar", nil))[1]
	_, corpo := a.pedir(t, "POST", formulario, url.Values{"nome": {"Ana", "Bruno"}, "cpf": {"52998224725", "11144477735"}})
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
