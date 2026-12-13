package email

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var agoraTeste = time.Date(2030, 1, 15, 15, 0, 0, 0, time.UTC)

// servidorGoogle imita o endpoint de token e o de envio.
type servidorGoogle struct {
	tokens atomic.Int32
	envios atomic.Int32
	token  func(w http.ResponseWriter, r *http.Request)
	envio  func(w http.ResponseWriter, n int32)
	ultimo []byte // última mensagem bruta recebida
	srv    *httptest.Server
	gmail  *Gmail
}

func montarGoogle(t *testing.T) *servidorGoogle {
	g := &servidorGoogle{}
	g.token = func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("refresh_token") != "r" || r.PostFormValue("grant_type") != "refresh_token" {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
			return
		}
		io.WriteString(w, `{"access_token":"acesso-`+string(rune('0'+g.tokens.Load()))+`","expires_in":3599}`)
	}
	g.envio = func(w http.ResponseWriter, _ int32) { io.WriteString(w, `{"id":"1"}`) }
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		g.tokens.Add(1)
		g.token(w, r)
	})
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		n := g.envios.Add(1)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer acesso-") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var corpo struct{ Raw string }
		if err := json.NewDecoder(r.Body).Decode(&corpo); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		g.ultimo, _ = base64.URLEncoding.DecodeString(corpo.Raw)
		g.envio(w, n)
	})
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	g.gmail = NovoGmail(Credenciais{"id", "segredo", "r"}, "ingressos@exemplo.com", "Ingressos\r\nBcc: x@y")
	g.gmail.urlToken = g.srv.URL + "/token"
	g.gmail.urlEnvio = g.srv.URL + "/send"
	g.gmail.agora = func() time.Time { return agoraTeste }
	return g
}

var mensagem = Mensagem{
	Para: "ana@exemplo.com", NomePara: "Ana\nBcc: intruso@exemplo.com",
	Assunto: "Pagamento: Formatura\r\nBcc: intruso@exemplo.com", Texto: "Olá, Ana!\nLink: https://x/pagar/ABC\n", HTML: "<p>Olá</p>",
}

func TestGmailEnviaMensagemMIME(t *testing.T) {
	g := montarGoogle(t)
	ctx := context.Background()
	if err := g.gmail.Enviar(ctx, mensagem); err != nil {
		t.Fatal(err)
	}
	if err := g.gmail.Enviar(ctx, mensagem); err != nil {
		t.Fatal(err)
	}
	if g.tokens.Load() != 1 {
		t.Fatalf("%d tokens pedidos; o de acesso deveria ser reaproveitado", g.tokens.Load())
	}

	m, err := mail.ReadMessage(strings.NewReader(string(g.ultimo)))
	if err != nil {
		t.Fatal(err)
	}
	if bcc := m.Header.Get("Bcc"); bcc != "" {
		t.Fatalf("cabeçalho injetado: Bcc %q", bcc)
	}
	para, err := m.Header.AddressList("To")
	if err != nil || len(para) != 1 || para[0].Address != "ana@exemplo.com" {
		t.Fatalf("To: %v %v", para, err)
	}
	de, err := m.Header.AddressList("From")
	if err != nil || de[0].Address != "ingressos@exemplo.com" || de[0].Name != "Ingressos Bcc: x@y" {
		t.Fatalf("From: %v %v", de, err)
	}
	assunto, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if err != nil || assunto != "Pagamento: Formatura Bcc: intruso@exemplo.com" {
		t.Fatalf("Subject: %q %v", assunto, err)
	}
	tipo, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || tipo != "multipart/alternative" {
		t.Fatalf("Content-Type: %s %v", tipo, err)
	}
	partes := multipart.NewReader(m.Body, params["boundary"])
	var corpos []string
	for {
		p, err := partes.NextPart() // decodifica o quoted-printable
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		corpos = append(corpos, p.Header.Get("Content-Type")+"|"+string(b))
	}
	quer := []string{"text/plain; charset=utf-8|Olá, Ana!\r\nLink: https://x/pagar/ABC\r\n", "text/html; charset=utf-8|<p>Olá</p>"}
	if strings.Join(corpos, "#") != strings.Join(quer, "#") {
		t.Fatalf("partes:\n%q\nquer\n%q", corpos, quer)
	}
}

func TestGmailRecusaDestinatarioInvalido(t *testing.T) {
	g := montarGoogle(t)
	m := mensagem
	m.Para = "ana@exemplo.com, outro@exemplo.com"
	if err := g.gmail.Enviar(context.Background(), m); !errors.Is(err, ErrRecusado) {
		t.Fatalf("erro = %v", err)
	}
	if g.envios.Load() != 0 {
		t.Fatal("chamou o Gmail")
	}
}

func TestGmailErros(t *testing.T) {
	casos := []struct {
		nome   string
		status int
		corpo  string
		header string
		testar func(t *testing.T, err error)
	}{
		{"429 com hora na mensagem", 429,
			`{"error":{"code":429,"message":"User-rate limit exceeded.  Retry after 2030-01-15T17:30:00.000Z","errors":[{"reason":"rateLimitExceeded"}]}}`, "",
			func(t *testing.T, err error) {
				c, ok := errors.AsType[ErroDeCota](err)
				if !ok || !c.Ate.Equal(time.Date(2030, 1, 15, 17, 30, 0, 0, time.UTC)) {
					t.Fatalf("erro = %v", err)
				}
			}},
		{"429 com Retry-After", 429, `{}`, "120",
			func(t *testing.T, err error) {
				c, ok := errors.AsType[ErroDeCota](err)
				if !ok || !c.Ate.Equal(agoraTeste.Add(2*time.Minute)) {
					t.Fatalf("erro = %v", err)
				}
			}},
		{"cota diária", 403, `{"error":{"message":"Daily limit","errors":[{"reason":"dailyLimitExceeded"}]}}`, "",
			func(t *testing.T, err error) {
				if c, ok := errors.AsType[ErroDeCota](err); !ok || !c.Ate.IsZero() {
					t.Fatalf("erro = %v", err)
				}
			}},
		{"sem permissão", 403, `{"error":{"message":"Insufficient Permission","errors":[{"reason":"insufficientPermissions"}]}}`, "",
			func(t *testing.T, err error) {
				if !errors.Is(err, ErrAutorizacao) {
					t.Fatalf("erro = %v", err)
				}
			}},
		{"destinatário recusado", 400, `{"error":{"message":"Invalid To header"}}`, "",
			func(t *testing.T, err error) {
				if !errors.Is(err, ErrRecusado) || !strings.Contains(err.Error(), "Invalid To header") {
					t.Fatalf("erro = %v", err)
				}
			}},
		{"erro do servidor", 503, `{"error":{"message":"Backend Error"}}`, "",
			func(t *testing.T, err error) {
				if err == nil || errors.Is(err, ErrRecusado) || errors.Is(err, ErrAutorizacao) {
					t.Fatalf("erro = %v; quer temporário", err)
				}
				if _, ok := errors.AsType[ErroDeCota](err); ok {
					t.Fatalf("erro = %v; quer temporário", err)
				}
			}},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			g := montarGoogle(t)
			g.envio = func(w http.ResponseWriter, _ int32) {
				if c.header != "" {
					w.Header().Set("Retry-After", c.header)
				}
				w.WriteHeader(c.status)
				io.WriteString(w, c.corpo)
			}
			c.testar(t, g.gmail.Enviar(context.Background(), mensagem))
		})
	}
}

func TestGmailRenovaOTokenDeAcessoUmaVez(t *testing.T) {
	g := montarGoogle(t)
	g.envio = func(w http.ResponseWriter, n int32) {
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"id":"1"}`)
	}
	if err := g.gmail.Enviar(context.Background(), mensagem); err != nil {
		t.Fatal(err)
	}
	if g.tokens.Load() != 2 || g.envios.Load() != 2 {
		t.Fatalf("tokens %d, envios %d", g.tokens.Load(), g.envios.Load())
	}

	// 401 de novo depois de renovar: autorização recusada.
	g.envio = func(w http.ResponseWriter, _ int32) { w.WriteHeader(http.StatusUnauthorized) }
	if err := g.gmail.Enviar(context.Background(), mensagem); !errors.Is(err, ErrAutorizacao) {
		t.Fatalf("erro = %v", err)
	}
}

func TestGmailRefreshTokenRevogado(t *testing.T) {
	g := montarGoogle(t)
	g.gmail.cred.RefreshToken = "revogado"
	err := g.gmail.Enviar(context.Background(), mensagem)
	if !errors.Is(err, ErrAutorizacao) || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("erro = %v", err)
	}
	if g.envios.Load() != 0 {
		t.Fatal("enviou sem token")
	}
}

func TestAutorizacao(t *testing.T) {
	var recebido url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		recebido = r.PostForm
		io.WriteString(w, `{"access_token":"a","refresh_token":"novo-refresh","expires_in":3599}`)
	}))
	defer srv.Close()
	a := NovaAutorizacao("id", "segredo", "http://127.0.0.1:8085")
	a.urlToken = srv.URL

	u, err := url.Parse(a.URL())
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("scope") != EscopoEnvio || q.Get("access_type") != "offline" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("URL: %s", a.URL())
	}
	if _, err := a.Codigo(url.Values{"code": {"c"}, "state": {"outro"}}); err == nil {
		t.Fatal("aceitou state de outra autorização")
	}
	if _, err := a.Codigo(url.Values{"error": {"access_denied"}, "state": {q.Get("state")}}); err == nil {
		t.Fatal("aceitou recusa")
	}
	codigo, err := a.Codigo(url.Values{"code": {"c"}, "state": {q.Get("state")}})
	if err != nil {
		t.Fatal(err)
	}
	token, err := a.Trocar(context.Background(), codigo)
	if err != nil || token != "novo-refresh" {
		t.Fatalf("token %q, erro %v", token, err)
	}
	if recebido.Get("code_verifier") == "" || recebido.Get("grant_type") != "authorization_code" {
		t.Fatalf("troca: %v", recebido)
	}
}

func TestTextosEscapamOHTML(t *testing.T) {
	assunto, texto, html, err := escrever(Pagamento, dados{
		Comprador: "<script>", Evento: "Festa\nBcc: x", Quantidade: 1, Link: "https://x/pagar/A",
		Metodo: "cartao", Parcela: 1, DeTotal: 1, ValorCentavos: 123456,
	})
	if err != nil {
		t.Fatal(err)
	}
	if assunto != "Pagamento dos ingressos: Festa Bcc: x" {
		t.Fatalf("assunto %q", assunto)
	}
	if !strings.Contains(texto, "pague R$ 1.234,56 com cartão de crédito pelo link:\nhttps://x/pagar/A") {
		t.Fatalf("texto %q", texto)
	}
	if strings.Contains(html, "<script>") || !strings.Contains(html, "&lt;script&gt;") {
		t.Fatalf("html sem escape: %s", html)
	}
}

func TestTextosDaParcelaEDoCancelamento(t *testing.T) {
	venc := time.Date(2030, 3, 10, 0, 0, 0, 0, time.UTC)
	assunto, texto, html, err := escrever(Pagamento, dados{Comprador: "Ana", Evento: "Festa", Quantidade: 2,
		Link: "https://x/pagar/B", Metodo: "pix", Parcela: 2, DeTotal: 3, ValorCentavos: 3333, Vencimento: &venc})
	if err != nil {
		t.Fatal(err)
	}
	if assunto != "Parcela 2 de 3: Festa" ||
		!strings.Contains(texto, "A 2ª parcela (de 3) dos seus ingressos para Festa, de R$ 33,33, vence em 10/03/2030. Pague por Pix pelo link:\nhttps://x/pagar/B") ||
		!strings.Contains(texto, "Depois do vencimento, entram multa e juros") || !strings.Contains(html, "10/03/2030") {
		t.Fatalf("parcela: %q\n%s", assunto, texto)
	}
	// Link gerado depois do vencimento: o texto não diz "vence" numa data passada.
	_, texto, _, err = escrever(Pagamento, dados{Comprador: "Ana", Evento: "Festa", Quantidade: 2,
		Link: "https://x/pagar/C", Metodo: "pix", Parcela: 2, DeTotal: 3, ValorCentavos: 3333, Vencimento: &venc, Vencida: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(texto, "de R$ 33,33, venceu em 10/03/2030. O valor com multa e juros aparece na página do link. Pague por Pix pelo link:") ||
		strings.Contains(texto, "vence em") || strings.Contains(texto, "Depois do vencimento") {
		t.Fatalf("vencida: %s", texto)
	}
	assunto, texto, html, err = escrever(Cancelamento, dados{Comprador: "Ana", Evento: "Festa", Quantidade: 2})
	if err != nil {
		t.Fatal(err)
	}
	if assunto != "Compra cancelada: Festa" || !strings.Contains(texto, "Sua compra de 2 ingressos para Festa foi cancelada.") ||
		strings.Contains(texto, "http") || !strings.Contains(html, "foi cancelada") {
		t.Fatalf("cancelamento: %q\n%s", assunto, texto)
	}
}

func TestGmailEnviaAnexo(t *testing.T) {
	g := montarGoogle(t)
	m := mensagem
	conteudo := bytes.Repeat([]byte{0, 1, 2, 250, '\n', '.'}, 500)
	m.Anexos = []Anexo{{Nome: "ingresso-7.pdf", Tipo: "application/pdf", Conteudo: conteudo}}
	if err := g.gmail.Enviar(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	for l := range strings.Lines(string(g.ultimo)) {
		if len(l) > 200 {
			t.Fatalf("linha de %d bytes", len(l))
		}
	}
	lida, err := mail.ReadMessage(bytes.NewReader(g.ultimo))
	if err != nil {
		t.Fatal(err)
	}
	tipo, params, err := mime.ParseMediaType(lida.Header.Get("Content-Type"))
	if err != nil || tipo != "multipart/mixed" {
		t.Fatalf("Content-Type: %s %v", tipo, err)
	}
	partes := multipart.NewReader(lida.Body, params["boundary"])
	textos, err := partes.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	tipo, params, err = mime.ParseMediaType(textos.Header.Get("Content-Type"))
	if err != nil || tipo != "multipart/alternative" {
		t.Fatalf("1ª parte: %s %v", tipo, err)
	}
	dentro := multipart.NewReader(textos, params["boundary"])
	for _, quer := range []string{"Olá, Ana!", "<p>Olá</p>"} {
		p, err := dentro.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := io.ReadAll(p); !strings.Contains(string(b), quer) {
			t.Fatalf("texto = %q", b)
		}
	}
	anexo, err := partes.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if anexo.FileName() != "ingresso-7.pdf" || anexo.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("anexo: %v", anexo.Header)
	}
	if b, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, anexo)); err != nil || !bytes.Equal(b, conteudo) {
		t.Fatalf("conteúdo do anexo mudou: %d bytes, %v", len(b), err)
	}
	if _, err := partes.NextPart(); !errors.Is(err, io.EOF) {
		t.Fatalf("parte a mais: %v", err)
	}
}
