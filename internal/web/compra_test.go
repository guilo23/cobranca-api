package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/testebanco"
)

// eventoAberto cria um evento publicado com vendas abertas agora: R$ 100,00,
// capacidade 10 e limite de 2 por comprador.
func eventoAberto(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), `INSERT INTO eventos (nome, data, local, preco_pacote_centavos,
		ingressos_no_pacote, preco_extra_centavos, capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status)
		VALUES ('Formatura 3º B', '2099-01-01', 'Ginásio', 10000, 1, 10000, 10, 2, '2020-01-01', '2098-12-01', 'publicado')
		RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return "/eventos/" + strconv.FormatInt(id, 10)
}

var (
	linkDeCompra = regexp.MustCompile(`/comprar/([0-9a-f-]{36})`)
	revogar      = regexp.MustCompile(`/links/(\d+)/revogar`)
)

// gerarLink gera um link de compra pelo painel e devolve o caminho público.
func (a ambiente) gerarLink(t *testing.T, evento, apelido string) string {
	t.Helper()
	corpo := a.postar(t, evento+"/links", url.Values{"apelido": {apelido}})
	m := linkDeCompra.FindStringSubmatch(corpo)
	if m == nil || !strings.Contains(corpo, "Link de compra gerado.") || !strings.Contains(corpo, "Link gerado") {
		t.Fatalf("link gerado não apareceu para copiar")
	}
	return m[0]
}

func compraValida() url.Values {
	return url.Values{
		"nome": {"Ana Compradora"}, "cpf": {"529.982.247-25"}, "email": {"ana@exemplo.com"},
		"telefone": {"(11) 99999-0000"}, "quer_extras": {"sim"}, "extras": {"1"}, "forma": {"pix_parcelado"},
		"parcelas": {"2"}, "dia_pagamento": {"10"},
	}
}

func TestFluxoDeCompra(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	evento := eventoAberto(t, a.pool)
	link := a.gerarLink(t, evento, "Ana do WhatsApp")
	if _, corpo := a.pedir(t, "GET", evento+"/links", nil); !strings.Contains(corpo, "Ana do WhatsApp") || !strings.Contains(corpo, "aberto") {
		t.Fatal("link fora do histórico de links")
	}

	// O comprador não tem sessão.
	comprador := ambiente{url: a.url, cliente: &http.Client{}}
	resp, corpo := comprador.pedir(t, "GET", link, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Formatura 3º B") || !strings.Contains(corpo, "R$ 100,00") ||
		!strings.Contains(corpo, "/static/compra.js") || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("formulário: %d", resp.StatusCode)
	}

	invalida := compraValida()
	invalida.Set("cpf", "123")
	resp, corpo = comprador.pedir(t, "POST", link, invalida)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "CPF inválido.") || !strings.Contains(corpo, `value="Ana Compradora"`) {
		t.Fatalf("CPF inválido: %d", resp.StatusCode)
	}
	conferirErroLigado(t, corpo, "cpf")
	semForma := compraValida()
	semForma.Del("forma")
	semForma.Set("email", "sem-arroba")
	_, corpo = comprador.pedir(t, "POST", link, semForma)
	conferirErroLigado(t, corpo, "email")
	if !strings.Contains(corpo, `aria-describedby="erro-forma"`) || !strings.Contains(corpo, `id="campo-forma"`) || !strings.Contains(corpo, `href="#campo-forma"`) {
		t.Error("forma de pagamento sem o erro ligado ao grupo")
	}
	acima := compraValida()
	acima.Set("extras", "3")
	resp, corpo = comprador.pedir(t, "POST", link, acima)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "Este CPF ainda pode comprar 2.") {
		t.Fatalf("acima do limite: %d", resp.StatusCode)
	}
	if _, corpo = a.pedir(t, "GET", evento+"/links", nil); !strings.Contains(corpo, "Última recusa") {
		t.Fatal("recusa fora do histórico de links")
	}

	resp, corpo = comprador.pedir(t, "POST", link, compraValida())
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Compra recebida") {
		t.Fatalf("compra: %d", resp.StatusCode)
	}
	// Reenvio e nova visita: o link já foi usado, e nada é duplicado.
	for _, metodo := range []string{"POST", "GET"} {
		resp, corpo = comprador.pedir(t, metodo, link, compraValida())
		if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Este link já foi usado") {
			t.Errorf("%s de link usado: %d", metodo, resp.StatusCode)
		}
	}
	var vendas int
	if err := a.pool.QueryRow(context.Background(), "SELECT count(*) FROM vendas").Scan(&vendas); err != nil || vendas != 1 {
		t.Fatalf("vendas = %d, %v", vendas, err)
	}

	if _, corpo = a.pedir(t, "GET", "/aprovacoes", nil); !strings.Contains(corpo, "Ana Compradora") {
		t.Fatal("venda fora das aprovações")
	}
	if _, corpo = a.pedir(t, "GET", evento+"/links", nil); !strings.Contains(corpo, "usado") {
		t.Fatal("link não aparece como usado")
	}

	// Link revogado deixa de abrir.
	outro := a.gerarLink(t, evento, "")
	_, corpo = a.pedir(t, "GET", evento+"/links", nil)
	m := revogar.FindStringSubmatch(corpo)
	if m == nil {
		t.Fatal("sem botão de revogar")
	}
	if corpo = a.postar(t, m[0], nil); !strings.Contains(corpo, "Link revogado.") || !strings.Contains(corpo, "Histórico de links") {
		t.Fatal("revogação sem aviso")
	}
	if resp, corpo = comprador.pedir(t, "GET", outro, nil); resp.StatusCode != http.StatusNotFound || !strings.Contains(corpo, "indisponível") {
		t.Fatalf("link revogado: %d", resp.StatusCode)
	}
	if resp, _ = comprador.pedir(t, "GET", "/comprar/nao-existe", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("link desconhecido: %d", resp.StatusCode)
	}
	if resp, _ = a.pedir(t, "POST", "/links/999/revogar", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("revogar inexistente: %d", resp.StatusCode)
	}
}

func TestLinkSoParaEventoPublicado(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	resp, _ := a.pedir(t, "POST", "/eventos", url.Values{"nome": {"Rascunho"}})
	evento := resp.Header.Get("Location")
	if _, corpo := a.pedir(t, "GET", evento, nil); !strings.Contains(corpo, "Publique o evento para gerar links de compra.") {
		t.Fatal("rascunho oferece link")
	}
	if corpo := a.postar(t, evento+"/links", nil); !strings.Contains(corpo, "Publique o evento antes de gerar links de compra.") {
		t.Fatal("link de rascunho sem recusa")
	}
}

func TestListaDeVendasECSV(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	evento := eventoAberto(t, a.pool)
	comprador := ambiente{url: a.url, cliente: &http.Client{}}
	dados := compraValida()
	dados.Set("nome", "=HYPERLINK(\"x\")")
	if resp, _ := comprador.pedir(t, "POST", a.gerarLink(t, evento, ""), dados); resp.StatusCode != http.StatusOK {
		t.Fatalf("compra: %d", resp.StatusCode)
	}

	for consulta, quer := range map[string]string{
		"":                          "HYPERLINK",
		"?busca=529.982":            "HYPERLINK",
		"?busca=ANA@EXEMPLO":        "HYPERLINK",
		"?forma=pix_parcelado":      "Pix em 2x",
		"?status=pendente":          "R$ 200,00",
		"?status=paga":              "Nenhuma venda encontrada.",
		"?forma=cartao":             "Nenhuma venda encontrada.",
		"?status=invalido&evento=x": "HYPERLINK", // filtros estranhos são ignorados
	} {
		resp, corpo := a.pedir(t, "GET", "/vendas"+consulta, nil)
		if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, quer) {
			t.Errorf("/vendas%s sem %q", consulta, quer)
		}
	}

	resp, corpo := a.pedir(t, "GET", "/vendas.csv?forma=pix_parcelado", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/csv; charset=utf-8" {
		t.Fatalf("csv: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	linhas := strings.Split(strings.TrimPrefix(corpo, "\ufeff"), "\n")
	if !strings.HasPrefix(corpo, "\ufeff") || !strings.HasPrefix(linhas[0], "venda;evento;comprador;cpf") {
		t.Fatalf("cabeçalho do csv: %q", linhas[0])
	}
	// O nome vira texto, não fórmula, ao abrir na planilha.
	if !strings.Contains(linhas[1], `"'=HYPERLINK(""x"")"`) || !strings.Contains(linhas[1], ";200,00;Pix em 2x;pendente;0,00;200,00;") {
		t.Fatalf("linha do csv: %q", linhas[1])
	}
}

func TestAlertas(t *testing.T) {
	a, venda := montarVenda(t, Opcoes{})
	a.entrar(t)
	id := strings.TrimPrefix(venda, "/vendas/")
	if _, err := a.pool.Exec(context.Background(),
		"INSERT INTO alertas (venda_id, mensagem) VALUES ($1, 'QR vencido pago')", id); err != nil {
		t.Fatal(err)
	}
	if _, corpo := a.pedir(t, "GET", "/alertas", nil); !strings.Contains(corpo, "QR vencido pago") || !strings.Contains(corpo, "Ana Compradora") {
		t.Fatal("alerta fora da tela")
	}
}

func TestLimiteDeEnviosPorIP(t *testing.T) {
	for _, proxy := range []bool{false, true} {
		t.Run("proxy="+strconv.FormatBool(proxy), func(t *testing.T) {
			a := montarCom(t, testebanco.Migrado(t), Opcoes{ProxyReverso: proxy})
			a.entrar(t)
			evento := eventoAberto(t, a.pool)
			var links []string
			for range enviosPorHora + 1 {
				links = append(links, a.gerarLink(t, evento, ""))
			}
			comprador := ambiente{url: a.url, cliente: &http.Client{}}
			vazio := url.Values{"nome": {""}}
			// Envios com erro também contam; cada um num link diferente.
			for _, l := range links[:enviosPorHora] {
				if resp, _ := comprador.pedir(t, "POST", l, vazio, "X-Forwarded-For", "203.0.113.1"); resp.StatusCode != http.StatusUnprocessableEntity {
					t.Fatalf("envio: %d", resp.StatusCode)
				}
			}
			resp, corpo := comprador.pedir(t, "POST", links[enviosPorHora], vazio, "X-Forwarded-For", "203.0.113.1")
			if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(corpo, "Muitas tentativas") {
				t.Fatalf("envio acima do limite: %d", resp.StatusCode)
			}
			// Atrás do proxy, outro visitante não é afetado; sem proxy, o
			// cabeçalho é ignorado e o IP é o mesmo.
			resp, _ = comprador.pedir(t, "POST", links[enviosPorHora], vazio, "X-Forwarded-For", "203.0.113.2")
			if quer := map[bool]int{true: http.StatusUnprocessableEntity, false: http.StatusTooManyRequests}[proxy]; resp.StatusCode != quer {
				t.Fatalf("outro IP: %d; quer %d", resp.StatusCode, quer)
			}
		})
	}
}

func TestLimitePorLink(t *testing.T) {
	a := montarCom(t, testebanco.Migrado(t), Opcoes{ProxyReverso: true})
	a.entrar(t)
	link := a.gerarLink(t, eventoAberto(t, a.pool), "")
	comprador := ambiente{url: a.url, cliente: &http.Client{}}
	for i := range enviosPorHora + 1 {
		// Cada envio de um IP diferente: o limite do link segura.
		resp, _ := comprador.pedir(t, "POST", link, url.Values{}, "X-Forwarded-For", "198.51.100."+strconv.Itoa(i))
		if quer := map[bool]int{true: http.StatusTooManyRequests, false: http.StatusUnprocessableEntity}[i == enviosPorHora]; resp.StatusCode != quer {
			t.Fatalf("envio %d: %d; quer %d", i, resp.StatusCode, quer)
		}
	}
}

func TestLimitadorJanelaDeslizante(t *testing.T) {
	agora := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	l := novoLimitador(2, time.Hour, func() time.Time { return agora })
	if !l.permitir("a") || !l.permitir("a") || l.permitir("a") {
		t.Fatal("deveria permitir 2 e recusar a 3ª")
	}
	// Recusado em uma chave, não conta na outra.
	if l.permitir("a", "b") || !l.permitir("b") || !l.permitir("b") || l.permitir("b") {
		t.Fatal("recusa não deveria registrar tentativa")
	}
	agora = agora.Add(time.Hour + time.Second)
	if !l.permitir("a") {
		t.Fatal("depois da janela deveria permitir")
	}
}

func TestCelulaSegura(t *testing.T) {
	for entrada, quer := range map[string]string{
		"Ana": "Ana", "=1+1": "'=1+1", "+55 11": "'+55 11", "-2": "'-2", "@x": "'@x", "": "",
	} {
		if got := celulaSegura(entrada); got != quer {
			t.Errorf("celulaSegura(%q) = %q", entrada, got)
		}
	}
}

func TestLinkComDiasIniciais(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	evento := eventoAberto(t, a.pool)
	comprador := ambiente{url: a.url, cliente: &http.Client{}}

	comum := a.gerarLink(t, evento, "comum")
	if _, corpo := comprador.pedir(t, "GET", comum, nil); strings.Contains(corpo, `<option value="4">4</option>`) ||
		!strings.Contains(corpo, `<option value="5">5</option>`) {
		t.Fatal("link comum oferece os dias 1 a 4")
	}
	corpo := a.postar(t, evento+"/links", url.Values{"apelido": {"combinado"}, "dias_iniciais": {"sim"}})
	m := linkDeCompra.FindStringSubmatch(corpo) // o mais novo vem primeiro
	if m == nil || !strings.Contains(corpo, "permite dias 1 a 4") {
		t.Fatal("link com dias iniciais fora da página do link gerado")
	}
	if _, corpo := comprador.pedir(t, "GET", m[0], nil); !strings.Contains(corpo, `<option value="1">1</option>`) {
		t.Fatal("link combinado sem os dias 1 a 4")
	}
	f := compraValida()
	f.Set("dia_pagamento", "1")
	if resp, _ := comprador.pedir(t, "POST", m[0], f); resp.StatusCode != http.StatusOK {
		t.Fatalf("compra com dia 1: %d", resp.StatusCode)
	}
}

func TestLinkDeExtrasPeloPainel(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	evento := eventoAberto(t, a.pool)
	comprador := ambiente{url: a.url, cliente: &http.Client{}}
	if resp, _ := comprador.pedir(t, "POST", a.gerarLink(t, evento, ""), compraValida()); resp.StatusCode != http.StatusOK {
		t.Fatalf("compra: %d", resp.StatusCode)
	}
	ctx := context.Background()
	var venda int64
	if err := a.pool.QueryRow(ctx, "SELECT id FROM vendas").Scan(&venda); err != nil {
		t.Fatal(err)
	}
	rota := "/vendas/" + strconv.FormatInt(venda, 10) + "/link-de-extras"
	// Pendente: sem botão, e o pedido direto é recusado.
	if _, corpo := a.pedir(t, "GET", "/vendas", nil); strings.Contains(corpo, rota) {
		t.Fatal("botão de extras em venda pendente")
	}
	if corpo := a.postar(t, rota, nil); !strings.Contains(corpo, "1º pagamento") {
		t.Fatal("link de extras de venda pendente sem recusa")
	}
	if _, err := a.pool.Exec(ctx, "UPDATE vendas SET status = 'parcelando'"); err != nil {
		t.Fatal(err)
	}
	if _, corpo := a.pedir(t, "GET", "/vendas", nil); !strings.Contains(corpo, rota) {
		t.Fatal("sem botão de extras")
	}
	if corpo := a.postar(t, rota, nil); !strings.Contains(corpo, "Link de extras gerado.") || !strings.Contains(corpo, "Extras de Ana Compradora") {
		t.Fatal("link de extras fora do detalhe do evento")
	}
	var token string
	if err := a.pool.QueryRow(ctx, "SELECT token::text FROM links_de_compra WHERE venda_pacote_id = $1", venda).Scan(&token); err != nil {
		t.Fatal(err)
	}
	link := "/comprar/" + token
	resp, corpo := comprador.pedir(t, "GET", link, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Olá, Ana.") || strings.Contains(corpo, `name="cpf"`) ||
		!strings.Contains(corpo, `data-pacote="0"`) {
		t.Fatalf("formulário de extras: %d", resp.StatusCode)
	}
	// Limite de 2 extras por comprador; a compra do pacote já levou 1.
	resp, corpo = comprador.pedir(t, "POST", link, url.Values{"extras": {"2"}, "forma": {"pix_avista"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "Este CPF ainda pode comprar 1.") {
		t.Fatalf("acima do limite: %d", resp.StatusCode)
	}
	resp, corpo = comprador.pedir(t, "POST", link, url.Values{"extras": {"1"}, "forma": {"pix_avista"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Compra recebida") {
		t.Fatalf("compra de extras: %d", resp.StatusCode)
	}
	if _, corpo = a.pedir(t, "GET", "/vendas", nil); !strings.Contains(corpo, "do pacote #"+strconv.FormatInt(venda, 10)) {
		t.Fatal("venda de extras sem o pacote na lista")
	}
	if _, corpo = a.pedir(t, "GET", "/aprovacoes", nil); !strings.Contains(corpo, "só extras, do pacote <a href=\"/vendas/") {
		t.Fatal("venda de extras fora das aprovações")
	}
}

// A página do link gerado só mostra link aberto do próprio evento.
func TestPaginaDoLinkGerado(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	evento := eventoAberto(t, a.pool)
	outro := eventoAberto(t, a.pool)
	resp, _ := a.pedir(t, "POST", evento+"/links", url.Values{"apelido": {"Bia"}})
	pagina := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(pagina, evento+"/links/novo?link=") {
		t.Fatalf("geração: %d %q", resp.StatusCode, pagina)
	}
	_, corpo := a.pedir(t, "GET", pagina, nil)
	m := linkDeCompra.FindStringSubmatch(corpo)
	if m == nil || !strings.Contains(corpo, "Link gerado: Bia") || !strings.Contains(corpo, "Gerar outro link") {
		t.Fatal("link gerado fora da página")
	}
	consulta := strings.TrimPrefix(pagina, evento+"/links/novo")
	if _, corpo = a.pedir(t, "GET", outro+"/links/novo"+consulta, nil); strings.Contains(corpo, "Link gerado") {
		t.Fatal("link de outro evento mostrado")
	}
	comprador := ambiente{url: a.url, cliente: &http.Client{}}
	if resp, _ := comprador.pedir(t, "POST", m[0], compraValida()); resp.StatusCode != http.StatusOK {
		t.Fatalf("compra: %d", resp.StatusCode)
	}
	if _, corpo = a.pedir(t, "GET", pagina, nil); strings.Contains(corpo, "Link gerado") {
		t.Fatal("link usado mostrado como novo")
	}
}
