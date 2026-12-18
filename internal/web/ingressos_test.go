package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/email"
	emailfalso "github.com/guilo23/cobranca-api/internal/email/falso"
	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
)

var (
	linkDoPDF     = regexp.MustCompile(`/ingressos/\d+/pdf`)
	linkDeCorrigi = regexp.MustCompile(`/vendas/\d+/titulares/\d+`)
)

func TestIngressosPeloPainel(t *testing.T) {
	pb := falso.Novo()
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true, PagBank: pb})
	a.entrar(t)
	if _, corpo := a.pedir(t, "GET", venda+"/ingressos", nil); !strings.Contains(corpo, "ainda não informou os titulares") {
		t.Fatal("venda sem titulares")
	}
	formulario := a.aprovar(t, venda)
	_, corpo := a.pedir(t, "POST", formulario, url.Values{"nome": {"Bia"}, "cpf": {"111.444.777-35"}})
	link := regexp.MustCompile(`/pagar/[A-Z0-9]+`).FindString(corpo)
	if _, corpo = a.pedir(t, "GET", "/vendas", nil); !strings.Contains(corpo, venda+"/ingressos") {
		t.Fatal("lista de vendas sem o botão Ingressos")
	}
	if _, corpo = a.pedir(t, "GET", venda+"/ingressos", nil); !strings.Contains(corpo, "não emitido") ||
		linkDoPDF.MatchString(corpo) || strings.Contains(corpo, "Reenviar ingressos") {
		t.Fatal("ingresso antes do pagamento")
	}

	a.pedir(t, "GET", link, nil)
	if err := a.srv.cobranca.Conciliar(context.Background(), pb.Pagar(pb.Pedidos()[0].ID, time.Now())); err != nil {
		t.Fatal(err)
	}
	caixa := &emailfalso.Enviador{}
	fila := email.NovaFila(a.pool, caixa, "https://x", time.Now)
	if err := fila.Processar(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, corpo = a.pedir(t, "GET", venda+"/ingressos", nil)
	pdfs := linkDoPDF.FindAllString(corpo, -1)
	if len(pdfs) != 2 || strings.Count(corpo, "enviado em") != 2 {
		t.Fatalf("PDFs = %v", pdfs)
	}
	resp, arquivo := a.pedir(t, "GET", pdfs[1], nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/pdf" ||
		resp.Header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(arquivo, "%PDF-") {
		t.Fatalf("PDF: %d %v", resp.StatusCode, resp.Header)
	}
	semLogin := ambiente{url: a.url, cliente: &http.Client{CheckRedirect: a.cliente.CheckRedirect}}
	resp, _ = semLogin.pedir(t, "GET", pdfs[1], nil)
	recusado(t, resp, pdfs[1])

	// Correção: do comprador, só o nome, mesmo forjando o campo; do outro, tudo.
	titulares := linkDeCorrigi.FindAllString(corpo, -1)
	if _, corpo = a.pedir(t, "GET", titulares[0], nil); strings.Contains(corpo, `name="cpf"`) {
		t.Fatal("CPF do comprador editável")
	}
	corpo = a.postar(t, titulares[0], url.Values{"nome": {"Ana Maria"}, "cpf": {"111.444.777-35"}})
	if !strings.Contains(corpo, "Titular corrigido") || !strings.Contains(corpo, "529.982.247-25") {
		t.Fatal("correção do nome do comprador")
	}
	resp, corpo = a.pedir(t, "POST", titulares[1], url.Values{"nome": {"Bia"}, "cpf": {"123"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "CPF inválido.") || !strings.Contains(corpo, `value="123"`) {
		t.Fatalf("CPF inválido: %d", resp.StatusCode)
	}
	conferirErroLigado(t, corpo, "cpf")
	a.postar(t, titulares[1], url.Values{"nome": {"Bia Souza"}, "cpf": {"111.444.777-35"}})
	if resp, _ = a.pedir(t, "GET", pdfs[1], nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("PDF invalidado: %d", resp.StatusCode)
	}
	for _, rota := range []string{"/ingressos/999/pdf", "/ingressos/x/pdf", venda + "/titulares/999", venda + "/titulares/x", "/vendas/999/ingressos"} {
		if resp, _ = a.pedir(t, "GET", rota, nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", rota, resp.StatusCode)
		}
	}
	if corpo = a.postar(t, venda+"/ingressos/reenviar", nil); !strings.Contains(corpo, "2 ingressos na fila de envio") {
		t.Fatal("reenvio")
	}
	if err := fila.Processar(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Mudança de local avisa no evento, e o botão reenvia.
	if _, corpo = a.pedir(t, "GET", "/eventos/1", nil); strings.Contains(corpo, "Reenviar ingressos") {
		t.Fatal("aviso sem mudança")
	}
	if _, err := a.pool.Exec(context.Background(), "UPDATE eventos SET local = 'Ginásio'"); err != nil {
		t.Fatal(err)
	}
	if _, corpo = a.pedir(t, "GET", "/eventos/1", nil); !strings.Contains(corpo, "2 ingressos já enviados mostram") {
		t.Fatal("evento sem o aviso dos PDFs antigos")
	}
	corpo = a.postar(t, "/eventos/1/reenviar-ingressos", nil)
	if !strings.Contains(corpo, "2 ingressos na fila de envio") || strings.Contains(corpo, "mostram a data") {
		t.Fatal("reenvio pelo evento")
	}
}
