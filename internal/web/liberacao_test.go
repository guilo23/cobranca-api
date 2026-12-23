package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/evento"
)

func TestLiberarExtrasPeloPainel(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	ctx := context.Background()
	ev := eventoAberto(t, a.pool)
	comprador := ambiente{url: a.url, cliente: &http.Client{}}
	if resp, _ := comprador.pedir(t, "POST", a.gerarLink(t, ev, ""), compraValida()); resp.StatusCode != http.StatusOK {
		t.Fatalf("compra: %d", resp.StatusCode)
	}
	if _, err := a.pool.Exec(ctx, "UPDATE vendas SET status = 'inadimplente'"); err != nil {
		t.Fatal(err)
	}
	botaoDeExtras := "/link-de-extras"
	_, corpo := a.pedir(t, "GET", "/vendas", nil)
	conter(t, corpo, false, botaoDeExtras)

	_, corpo = a.pedir(t, "GET", ev, nil)
	conter(t, corpo, true, ev+"/extras", "até 2 por comprador")
	_, corpo = a.pedir(t, "GET", ev+"/extras", nil)
	conter(t, corpo, true, "8 vagas", "1 e-mail", "Depois de liberar, não há como voltar.", "Liberar agora")
	conter(t, corpo, false, "Cancelar programação")

	// Programar: erro volta à tela, com a explicação; certo aparece no evento.
	for _, dias := range []string{"", "abc", "0"} {
		conter(t, a.postar(t, ev+"/extras/programar", url.Values{"dias": {dias}}), true, "Informe quantos dias antes do evento, de 1 a 365.")
	}
	conter(t, a.postar(t, ev+"/extras/programar", url.Values{"dias": {"60"}}), true, "Liberação dos extras programada.", "programada para")
	_, corpo = a.pedir(t, "GET", ev+"/extras", nil)
	conter(t, corpo, true, `value="60"`, "Cancelar programação")
	conter(t, a.postar(t, ev+"/extras/cancelar", nil), true, "Programação cancelada.")

	conter(t, a.postar(t, ev+"/extras/liberar", nil), true, "Na fila de envio: 1 e-mail com o link de extras.", "sem limite por comprador")
	_, corpo = a.pedir(t, "GET", ev, nil)
	conter(t, corpo, false, `href="`+ev+`/extras"`)
	conter(t, a.postar(t, ev+"/extras/liberar", nil), true, "eles já foram liberados")
	_, corpo = a.pedir(t, "GET", ev+"/editar", nil)
	conter(t, corpo, true, "Sem limite por comprador")
	conter(t, corpo, false, `name="limite_por_comprador"`)

	// O admin repõe o link do inadimplente, na lista e no detalhe.
	_, corpo = a.pedir(t, "GET", "/vendas", nil)
	conter(t, corpo, true, botaoDeExtras)
	_, corpo = a.pedir(t, "GET", "/vendas/1", nil)
	conter(t, corpo, true, botaoDeExtras, "Link de extras")

	var token string
	if err := a.pool.QueryRow(ctx, "SELECT token::text FROM links_de_compra WHERE ate_fim_das_vendas").Scan(&token); err != nil {
		t.Fatal(err)
	}
	_, corpo = comprador.pedir(t, "GET", "/comprar/"+token, nil)
	conter(t, corpo, true, "enquanto houver vagas")
	conter(t, corpo, false, `max=`, "por comprador")
	resp, corpo := comprador.pedir(t, "POST", "/comprar/"+token, url.Values{"extras": {"5"}, "forma": {"pix_avista"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Compra recebida") {
		t.Fatalf("compra acima do antigo limite: %d", resp.StatusCode)
	}
}

func TestDataNovaAvisaQueAProgramacaoCaiu(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	ev := eventoAberto(t, a.pool)
	a.postar(t, ev+"/extras/programar", url.Values{"dias": {"365"}})
	f := url.Values{"nome": {"Formatura"}, "data": {"2099-01-01T00:00"}, "local": {"Ginásio"}, "preco_pacote": {"100"},
		"ingressos_no_pacote": {"1"}, "preco_extra": {"100"}, "capacidade": {"10"}, "limite_por_comprador": {"2"},
		"vendas_inicio": {"2020-01-01T00:00"}, "vendas_fim": {"2098-12-01T00:00"}}
	corpo := a.postar(t, ev, f)
	conter(t, corpo, true, "Alterações salvas.", "programada para")
	conter(t, corpo, false, "foi cancelada")
	// Data daqui a pouco: 365 dias antes dela já passou.
	if _, err := a.pool.Exec(context.Background(), "UPDATE eventos SET liberar_extras_dias = 365"); err != nil {
		t.Fatal(err)
	}
	perto := horaDeBrasilia(48)
	f.Set("data", perto)
	f.Set("vendas_fim", perto)
	corpo = a.postar(t, ev, f)
	conter(t, corpo, true, "A liberação programada dos extras foi cancelada")
	conter(t, corpo, false, "programada para")
}

// horaDeBrasilia é daqui a tantas horas, no formato do campo de data.
func horaDeBrasilia(horas int) string {
	return time.Now().Add(time.Duration(horas) * time.Hour).In(evento.Fuso).Format(evento.FormatoCampo)
}
