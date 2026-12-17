package web

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
)

// conter confere que a página tem (ou não tem) cada trecho.
func conter(t *testing.T, corpo string, tem bool, trechos ...string) {
	t.Helper()
	for _, s := range trechos {
		if strings.Contains(corpo, s) != tem {
			t.Errorf("%q na página = %v", s, !tem)
		}
	}
}

// O detalhe acompanha a venda do começo ao fim: cada status mostra só as
// ações que valem, e a ação feita ali volta para ali.
func TestDetalheDaVenda(t *testing.T) {
	ctx := context.Background()
	pb := falso.Novo()
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true, PagBank: pb})
	a.entrar(t)
	voltar := url.Values{"voltar": {"venda"}}

	_, corpo := a.pedir(t, "GET", venda, nil)
	conter(t, corpo, true, "Ana Compradora", "529.982.247-25", "Aprovar", "Rejeitar", "/cancelar", "Nenhum pagamento recebido.")
	conter(t, corpo, false, "/expirar", "/link-de-extras", "/liberar-entrada", "/link-pagamento")

	resp, _ := a.pedir(t, "POST", venda+"/aprovar", voltar)
	if resp.Header.Get("Location") != venda {
		t.Fatalf("aprovar pelo detalhe levou a %q", resp.Header.Get("Location"))
	}
	_, corpo = a.pedir(t, "GET", venda, nil)
	conter(t, corpo, true, "Venda aprovada.", "/reenviar-formulario", "/expirar", "Formulário dos titulares", "na fila de envio")
	conter(t, corpo, false, venda+"/aprovar")
	a.entregar(t)

	_, corpo = a.pedir(t, "POST", linkDoFormulario.FindStringSubmatch(corpo)[1],
		url.Values{"nome": {"Bia"}, "cpf": {"111.444.777-35"}})
	link := regexp.MustCompile(`/pagar/[A-Z0-9]+`).FindString(corpo)
	_, corpo = a.pedir(t, "GET", venda, nil)
	conter(t, corpo, true, "Bia", "111.444.777-35", "1 de 1", "em aberto, com link de pagamento", "/link-pagamento", "Link da parcela 1")
	a.pedir(t, "GET", link, nil)
	if err := a.srv.cobranca.Conciliar(ctx, pb.Pagar(pb.Pedidos()[0].ID, time.Now())); err != nil {
		t.Fatal(err)
	}
	_, corpo = a.pedir(t, "GET", venda, nil)
	conter(t, corpo, true, "quitou a parcela", "quitada em", "/link-de-extras", "Reenviar ingressos", "Ingresso (PDF)")
	conter(t, corpo, false, "/link-pagamento", "/expirar", "/liberar-entrada")

	// Check-in desfeito aparece com o motivo.
	if _, err := a.pool.Exec(ctx, `INSERT INTO check_ins_desfeitos (ingresso_id, usado_em, usado_por, usado_via,
		desfeito_em, desfeito_por, motivo) SELECT min(id), now(), 1, 'qr', now(), 1, 'Leu o <b>errado' FROM ingressos`); err != nil {
		t.Fatal(err)
	}
	if err := a.srv.cobranca.Conciliar(ctx, pb.Devolver(pb.Pedidos()[0].ID, 20000)); err != nil {
		t.Fatal(err)
	}
	_, corpo = a.pedir(t, "GET", venda, nil)
	conter(t, corpo, true, "Leu o &lt;b&gt;errado", "Entrada bloqueada", "devolvido R$ 200,00", "/liberar-entrada", "<h2>Alertas</h2>")
	resp, _ = a.pedir(t, "POST", venda+"/liberar-entrada", voltar)
	if resp.Header.Get("Location") != venda {
		t.Fatalf("liberar pelo detalhe levou a %q", resp.Header.Get("Location"))
	}
	corpo = a.postar(t, venda+"/cancelar", url.Values{"motivo": {"Desistiu"}})
	conter(t, corpo, true, "Venda cancelada.", "Motivo: Desistiu", "Aviso de cancelamento")
	conter(t, corpo, false, "/link-de-extras", venda+"/cancelar", "Reenviar ingressos")

	for _, rota := range []string{"/vendas/999", "/vendas/x"} {
		if resp, _ = a.pedir(t, "GET", rota, nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", rota, resp.StatusCode)
		}
	}
}

func TestVisaoGeralEInadimplentes(t *testing.T) {
	ctx := context.Background()
	a, venda := montarVenda(t, Opcoes{})
	a.entrar(t)
	_, corpo := a.pedir(t, "GET", "/", nil)
	conter(t, corpo, true, "esperando aprovação", "Festa", "2 de 10 vagas ocupadas", `class="f-pendente"`, "Nenhum alerta em aberto.",
		// Sem script, o cartão do gráfico fica escondido e a lista traz os números.
		`<section class="cartao" hidden>`, `&#34;tipo&#34;:&#34;barras&#34;`, `&#34;cor&#34;:&#34;f-pendente&#34;,&#34;valores&#34;:[2]`)
	_, corpo = a.pedir(t, "GET", "/eventos/1", nil)
	conter(t, corpo, true, "Ocupação", "Vagas livres", "Em vendas ainda sem aprovação: R$ 200,00.", `&#34;tipo&#34;:&#34;rosca&#34;`,
		`<svg class="barra"`, "20%", "/static/chartjs/chart.umd.min.js")
	// A CSP bloqueia estilo e script inline.
	conter(t, corpo, false, "style=", "<style", "onclick")

	_, corpo = a.pedir(t, "GET", "/inadimplentes", nil)
	conter(t, corpo, true, "Nenhuma venda com parcela em atraso.")
	if _, err := a.pool.Exec(ctx, `WITH v AS (UPDATE vendas SET status = 'parcelando', parcelas = 2, dia_pagamento = 10 RETURNING id),
		c AS (INSERT INTO cobrancas (venda_id, multa_bp, juros_mes_bp, dias_no_mes) SELECT id, 200, 100, 30 FROM v RETURNING id)
		INSERT INTO parcelas (cobranca_id, numero, valor_centavos, vencimento)
		SELECT id, 2, 10000, (now() AT TIME ZONE 'America/Sao_Paulo')::date - 30 FROM c`); err != nil {
		t.Fatal(err)
	}
	_, corpo = a.pedir(t, "GET", "/inadimplentes", nil)
	conter(t, corpo, true, `href="`+venda+`"`, "30 dias", "R$ 103,00", "R$ 3,00 de multa e juros")
	_, corpo = a.pedir(t, "GET", venda, nil)
	conter(t, corpo, true, "30 dias de atraso; hoje custa R$ 103,00")
}

func TestRepartirAsFatiasDaBarra(t *testing.T) {
	if got := repartir([]fatia{{Nome: "a"}, {Nome: "b"}}); got != nil {
		t.Errorf("sem valores = %v", got)
	}
	// Uma fatia minúscula continua visível, e a barra não passa da largura.
	got := repartir([]fatia{{Valor: 1}, {Valor: 0}, {Valor: 100000}, {Valor: 50000}})
	if len(got) != 3 || got[0].Largura < 3 {
		t.Fatalf("fatias = %+v", got)
	}
	ultima := got[2]
	if fim := ultima.X + ultima.Largura; math.Abs(fim-larguraDaBarra) > 0.01 {
		t.Errorf("a barra termina em %f", fim)
	}
}
