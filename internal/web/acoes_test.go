package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
)

// Do pagamento que não quitou ao reembolso, pelas telas.
func TestAcoesSobreOPagamento(t *testing.T) {
	ctx := context.Background()
	pb := falso.Novo()
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true, PagBank: pb})
	a.entrar(t)
	formulario := a.aprovar(t, venda)
	_, corpo := a.pedir(t, "POST", formulario, url.Values{"nome": {"Bia"}, "cpf": {"111.444.777-35"}})
	link := regexp.MustCompile(`/pagar/[A-Z0-9]+`).FindString(corpo)
	a.pedir(t, "GET", link, nil)
	// Pago depois da validade do QR.
	if err := a.srv.cobranca.Conciliar(ctx, pb.Pagar(pb.Pedidos()[0].ID, time.Now().AddDate(0, 0, 3))); err != nil {
		t.Fatal(err)
	}
	_, corpo = a.pedir(t, "GET", venda, nil)
	conter(t, corpo, true, "não quitou: o comprador pagou o código Pix depois de ele vencer", "/pagamentos/1/quitar", "/pagamentos/1/reembolso",
		`name="parcela" value="1"`, ">Resolver</button>")

	_, corpo = a.pedir(t, "GET", "/pagamentos/1/quitar", nil)
	conter(t, corpo, true, ">Aceitar pagamento</button>", "R$ 200,00")
	if a.status(t) != "aguardando_pagamento" {
		t.Fatal("a tela de confirmação já quitou")
	}
	corpo = a.postar(t, "/pagamentos/1/quitar", nil)
	conter(t, corpo, true, "Parcela quitada com este pagamento.", "diferença perdoada em", "por Admin")
	conter(t, corpo, false, "/pagamentos/1/quitar")
	if a.status(t) != "paga" {
		t.Fatalf("status = %s", a.status(t))
	}

	// Alerta: some dos abertos e fica nos resolvidos, com quem resolveu.
	_, corpo = a.pedir(t, "GET", "/", nil)
	conter(t, corpo, true, "escolha entre aceitar o pagamento como está")
	corpo = a.postar(t, "/alertas/1/resolver", url.Values{"voltar": {"venda"}})
	conter(t, corpo, true, "Alerta resolvido.", "resolvido em", "Venda #1")
	for _, rota := range []string{"/", "/alertas"} {
		_, corpo = a.pedir(t, "GET", rota, nil)
		conter(t, corpo, false, "escolha entre aceitar o pagamento como está")
	}
	_, corpo = a.pedir(t, "GET", "/alertas?resolvidos=sim", nil)
	conter(t, corpo, true, "escolha entre aceitar o pagamento como está", "por Admin")

	// O pagamento foi simulado no futuro: traz para agora, para a devolução caber.
	if _, err := a.pool.Exec(ctx, "UPDATE pagamentos SET pago_em = now() - interval '2 days'"); err != nil {
		t.Fatal(err)
	}
	_, corpo = a.pedir(t, "GET", "/pagamentos/1/reembolso", nil)
	conter(t, corpo, true, `value="200,00"`, "Isto só registra.")
	hoje := regexp.MustCompile(`name="data" value="([0-9-]+)"`).FindStringSubmatch(corpo)[1]
	resp, corpo := a.pedir(t, "POST", "/pagamentos/1/reembolso", url.Values{"valor": {"200,01"}, "data": {hoje}, "motivo": {"Acordo"}})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("acima do pago: %d", resp.StatusCode)
	}
	conter(t, corpo, true, "ainda pode ter R$ 200,00", `value="200,01"`, "Acordo", ">Valor devolvido: O pagamento foi de")
	conferirErroLigado(t, corpo, "valor")
	corpo = a.postar(t, "/pagamentos/1/reembolso", url.Values{"valor": {"50,00"}, "data": {hoje}, "motivo": {"Acordo"}})
	conter(t, corpo, true, "Reembolso registrado.", "Reembolsos registrados", "R$ 50,00", "Motivo: Acordo")
	_, corpo = a.pedir(t, "GET", "/eventos/1", nil)
	conter(t, corpo, true, "R$ 150,00") // recebido, sem o reembolso

	for _, rota := range []string{"/pagamentos/999/quitar", "/pagamentos/999/reembolso", "/pagamentos/x/quitar"} {
		for _, metodo := range []string{"GET", "POST"} {
			if resp, _ = a.pedir(t, metodo, rota, nil); resp.StatusCode != http.StatusNotFound {
				t.Errorf("%s %s: %d", metodo, rota, resp.StatusCode)
			}
		}
	}
	if resp, _ = a.pedir(t, "POST", "/alertas/999/resolver", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("alerta inexistente: %d", resp.StatusCode)
	}
}

func TestCorrigirEmailPeloPainel(t *testing.T) {
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true})
	a.entrar(t)
	// Pendente: não há o que reenviar, e o aviso não promete e-mail.
	corpo := a.postar(t, venda+"/email", url.Values{"email": {"ana.nova@exemplo.com"}})
	conter(t, corpo, true, "E-mail corrigido. Nada foi enviado")
	conter(t, corpo, false, "na fila de envio")
	a.aprovar(t, venda)
	_, corpo = a.pedir(t, "GET", venda, nil)
	conter(t, corpo, true, venda+"/email")
	_, corpo = a.pedir(t, "GET", venda+"/email", nil)
	conter(t, corpo, true, `value="ana.nova@exemplo.com"`)
	resp, corpo := a.pedir(t, "POST", venda+"/email", url.Values{"email": {"errado"}})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("inválido: %d", resp.StatusCode)
	}
	conter(t, corpo, true, "Informe um e-mail válido.", `value="errado"`)
	corpo = a.postar(t, venda+"/email", url.Values{"email": {"ana.certa@exemplo.com"}})
	conter(t, corpo, true, "E-mail corrigido. Os links", "os novos estão na fila de envio", "ana.certa@exemplo.com")
	if resp, _ = a.pedir(t, "GET", "/vendas/999/email", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("inexistente: %d", resp.StatusCode)
	}
}
