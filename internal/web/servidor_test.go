package web

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/auth"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

type ambiente struct {
	srv     *Servidor
	pool    *pgxpool.Pool
	url     string
	cliente *http.Client
}

func montar(t *testing.T) ambiente {
	t.Helper()
	return montarCom(t, testebanco.Migrado(t), Opcoes{})
}

func montarCom(t *testing.T, pool *pgxpool.Pool, op Opcoes) ambiente {
	t.Helper()
	if err := auth.Novo(pool).Criar(context.Background(), "admin@exemplo.com", "Admin", "senha-correta", auth.Admin); err != nil {
		t.Fatal(err)
	}
	srv := Novo(pool, op)
	t.Cleanup(srv.Fechar)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	cliente := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return ambiente{srv, pool, ts.URL, cliente}
}

func (a ambiente) pedir(t *testing.T, metodo, rota string, dados url.Values, cabecalhos ...string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(metodo, a.url+rota, strings.NewReader(dados.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if metodo == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for i := 0; i+1 < len(cabecalhos); i += 2 {
		req.Header.Set(cabecalhos[i], cabecalhos[i+1])
	}
	resp, err := a.cliente.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	corpo, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(corpo)
}

func (a ambiente) entrar(t *testing.T) {
	t.Helper()
	resp, _ := a.pedir(t, "POST", "/login", url.Values{"email": {"admin@exemplo.com"}, "senha": {"senha-correta"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("login: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func (a ambiente) contarEventos(t *testing.T) (n int) {
	t.Helper()
	if err := a.pool.QueryRow(context.Background(), "SELECT count(*) FROM eventos").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func recusado(t *testing.T, resp *http.Response, rota string) {
	t.Helper()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Errorf("%s sem login: %d %q", rota, resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestAcessoSemLoginRecusado(t *testing.T) {
	a := montar(t)
	var publicas []string
	for _, r := range a.srv.rotas() {
		if r.acesso == todos {
			publicas = append(publicas, r.padrao)
			continue
		}
		metodo, caminho, _ := strings.Cut(r.padrao, " ")
		caminho = strings.NewReplacer("{id}", "1", "{titular}", "1", "{$}", "").Replace(caminho)
		resp, _ := a.pedir(t, metodo, caminho, url.Values{"nome": {"invasor"}})
		recusado(t, resp, r.padrao)
	}
	// Tornar uma rota pública precisa ser uma decisão explícita.
	if quer := []string{"GET /static/", "GET /saude", "GET /login", "POST /login",
		"GET /comprar/{token}", "POST /comprar/{token}", "GET /formulario/{token}", "POST /formulario/{token}", "GET /pagar/{token}", "GET /pagar/{token}/qr.png",
		"POST /api/pagbank"}; !slices.Equal(publicas, quer) {
		t.Errorf("rotas públicas = %v", publicas)
	}
	if n := a.contarEventos(t); n != 0 {
		t.Errorf("evento criado sem login: %d", n)
	}
}

func TestLoginELogout(t *testing.T) {
	a := montar(t)

	resp, corpo := a.pedir(t, "POST", "/login", url.Values{"email": {"admin@exemplo.com"}, "senha": {"errada"}})
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(corpo, "E-mail ou senha inválidos.") {
		t.Fatalf("senha errada: %d", resp.StatusCode)
	}

	a.entrar(t)
	if resp, _ = a.pedir(t, "GET", "/eventos", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("logado: %d", resp.StatusCode)
	}
	base, _ := url.Parse(a.url)
	antigo := a.cliente.Jar.Cookies(base)

	a.pedir(t, "POST", "/logout", nil)
	// Mesmo reapresentando o cookie antigo, a sessão não vale mais.
	a.cliente.Jar.SetCookies(base, antigo)
	resp, _ = a.pedir(t, "GET", "/eventos", nil)
	recusado(t, resp, "após logout")
}

func TestSessaoExpirada(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	if _, err := a.pool.Exec(context.Background(), "UPDATE sessions SET expiry = now() - interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	resp, _ := a.pedir(t, "GET", "/eventos", nil)
	recusado(t, resp, "sessão expirada")
}

func TestOutraOrigemRecusada(t *testing.T) {
	a := montar(t)
	a.entrar(t)
	for _, c := range [][]string{{"Sec-Fetch-Site", "cross-site"}, {"Origin", "https://atacante.exemplo"}} {
		resp, _ := a.pedir(t, "POST", "/eventos", url.Values{"nome": {"x"}}, c...)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%v: %d", c, resp.StatusCode)
		}
	}
	if n := a.contarEventos(t); n != 0 {
		t.Errorf("eventos = %d", n)
	}
}

func TestFluxoDeEvento(t *testing.T) {
	a := montar(t)
	a.entrar(t)

	resp, corpo := a.pedir(t, "POST", "/eventos", url.Values{"nome": {""}, "preco_pacote": {"abc"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "Informe o nome.") || !strings.Contains(corpo, `value="abc"`) {
		t.Fatalf("inválido: %d", resp.StatusCode)
	}
	conferirErroLigado(t, corpo, "nome", "preco_pacote")
	if !strings.Contains(corpo, ">Nome: Informe o nome.</a>") {
		t.Error("resumo não diz de qual campo é o erro")
	}

	resp, _ = a.pedir(t, "POST", "/eventos", url.Values{"nome": {"<script>x</script>"}})
	rota := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(rota, "/eventos/") {
		t.Fatalf("criar: %d %q", resp.StatusCode, rota)
	}
	_, corpo = a.pedir(t, "GET", rota, nil)
	if strings.Contains(corpo, "<script>x") || !strings.Contains(corpo, "Evento criado como rascunho.") {
		t.Fatal("detalhe sem escape ou sem aviso")
	}
	// Visão geral: botões, sem o formulário; em rascunho, sem gerar link.
	for _, quer := range []string{`href="` + rota + `/editar"`, `href="` + rota + `/links"`,
		`class="botao desabilitado"`, "Publique o evento para gerar links de compra."} {
		if !strings.Contains(corpo, quer) {
			t.Errorf("visão geral do rascunho sem %q", quer)
		}
	}
	if strings.Contains(corpo, `name="preco_pacote"`) || strings.Contains(corpo, `href="`+rota+`/links/novo"`) {
		t.Error("visão geral com formulário ou com link para gerar link")
	}

	// Publicar incompleto e salvar com erro levam à edição, com os campos marcados.
	resp, corpo = a.pedir(t, "POST", rota+"/publicar", nil)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "Obrigatório para publicar.") ||
		!strings.Contains(corpo, "Editar evento") || !strings.Contains(corpo, `name="preco_pacote"`) {
		t.Fatalf("publicar incompleto: %d", resp.StatusCode)
	}
	if _, corpo = a.pedir(t, "GET", rota+"/editar", nil); !strings.Contains(corpo, `name="preco_pacote"`) {
		t.Fatal("edição sem formulário")
	}
	resp, corpo = a.pedir(t, "POST", rota, url.Values{"nome": {"Festa"}, "capacidade": {"0"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "Editar evento") || !strings.Contains(corpo, `value="0"`) {
		t.Fatalf("edição com erro: %d", resp.StatusCode)
	}

	dados := url.Values{
		"nome": {"Festa"}, "data": {"2099-06-10T20:00"}, "local": {"Salão"}, "preco_pacote": {"100,00"},
		"ingressos_no_pacote": {"1"}, "preco_extra": {"50,00"},
		"capacidade": {"10"}, "limite_por_comprador": {"2"}, "vendas_inicio": {"2099-01-01T00:00"},
		"vendas_fim": {"2099-06-01T00:00"},
	}
	for _, passo := range []struct {
		rota  string
		dados url.Values
	}{{rota, dados}, {rota + "/publicar", nil}} {
		if resp, _ = a.pedir(t, "POST", passo.rota, passo.dados); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("%s: %d", passo.rota, resp.StatusCode)
		}
	}
	_, corpo = a.pedir(t, "GET", "/eventos", nil)
	for _, quer := range []string{"Festa", "10/06/2099 20:00", "R$ 100,00", "publicado"} {
		if !strings.Contains(corpo, quer) {
			t.Errorf("lista sem %q", quer)
		}
	}
	_, corpo = a.pedir(t, "GET", rota, nil)
	for _, quer := range []string{`href="` + rota + `/links/novo"`, "R$ 100,00 (1 ingresso)", "R$ 50,00", ">Despublicar</button>"} {
		if !strings.Contains(corpo, quer) {
			t.Errorf("visão geral do publicado sem %q", quer)
		}
	}
	if _, corpo = a.pedir(t, "GET", rota+"/links/novo", nil); !strings.Contains(corpo, "Gerar link de compra") {
		t.Error("página de novo link sem o formulário")
	}
	if _, corpo = a.pedir(t, "GET", rota+"/links", nil); !strings.Contains(corpo, "Nenhum link gerado.") {
		t.Error("histórico vazio")
	}
	if resp, _ = a.pedir(t, "POST", rota+"/rascunho", nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("rascunho: %d", resp.StatusCode)
	}

	for _, inexistente := range []string{"/eventos/999", "/eventos/abc", "/eventos/999/editar",
		"/eventos/999/links", "/eventos/999/links/novo"} {
		if resp, _ = a.pedir(t, "GET", inexistente, nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", inexistente, resp.StatusCode)
		}
	}
}

func TestMenuMarcaAPaginaAtual(t *testing.T) {
	for _, c := range []struct{ pagina, link, quer string }{
		{"/", "/", "page"}, {"/", "/vendas", ""}, {"/vendas", "/vendas", "page"}, {"/vendas/3/email", "/vendas", "true"},
		{"/pagamentos/3/quitar", "/vendas", "true"}, {"/ingressos/3/desfazer", "/vendas", "true"},
		{"/eventos/1/links", "/eventos", "true"}, {"/eventos/1", "/", ""},
	} {
		if got := (itemDoMenu{Link: c.link}).atual(c.pagina); got != c.quer {
			t.Errorf("%s em %s = %q, quer %q", c.link, c.pagina, got, c.quer)
		}
	}
	a := montar(t)
	a.entrar(t)
	_, corpo := a.pedir(t, "GET", "/eventos", nil)
	if !strings.Contains(corpo, `href="/eventos" aria-current="page"`) || strings.Count(corpo, "aria-current") != 1 ||
		!strings.Contains(corpo, `href="#conteudo"`) {
		t.Errorf("menu: %s", corpo)
	}
}

// O navegador guarda os estáticos e só baixa de novo o que mudou.
func TestEstaticosComETag(t *testing.T) {
	a := montar(t)
	for _, arquivo := range []string{"estilo.css", "graficos.js", "chartjs/chart.umd.min.js", "lucide/icones.svg", "geist/geist-latin-wght-normal.woff2"} {
		resp, _ := a.pedir(t, "GET", "/static/"+arquivo, nil)
		etag := resp.Header.Get("ETag")
		if resp.StatusCode != http.StatusOK || etag == "" {
			t.Fatalf("%s: %d, ETag %q", arquivo, resp.StatusCode, etag)
		}
		req := httptest.NewRequest("GET", "/static/"+arquivo, nil)
		req.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		a.srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusNotModified {
			t.Errorf("%s com ETag: %d", arquivo, w.Code)
		}
	}
}
