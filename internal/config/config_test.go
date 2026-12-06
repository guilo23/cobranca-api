package config

import "testing"

const sandbox = "https://sandbox.api.pagseguro.com"

func TestCarregar(t *testing.T) {
	casos := []struct {
		nome string
		env  map[string]string
		quer Config
		erro bool
	}{
		{"sem banco", map[string]string{}, Config{}, true},
		{"padrões", map[string]string{"DATABASE_URL": "x"}, Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, PagBankURL: sandbox}, false},
		{"explícito", map[string]string{"DATABASE_URL": "x", "HTTP_ADDR": ":9", "COOKIE_SECURE": "false"}, Config{DatabaseURL: "x", HTTPAddr: ":9", PagBankURL: sandbox}, false},
		{"proxy", map[string]string{"DATABASE_URL": "x", "PROXY_REVERSO": "true"}, Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, ProxyReverso: true, PagBankURL: sandbox}, false},
		{"proxy inválido", map[string]string{"DATABASE_URL": "x", "PROXY_REVERSO": "sim"}, Config{}, true},
		{"links", map[string]string{"DATABASE_URL": "x", "MOSTRAR_LINKS": "true"}, Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, MostrarLinks: true, PagBankURL: sandbox}, false},
		{"pagbank", map[string]string{"DATABASE_URL": "x", "PAGBANK_TOKEN": "t", "PAGBANK_AMBIENTE": "producao", "URL_PUBLICA": "https://ingressos.exemplo/"},
			Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, PagBankToken: "t", PagBankURL: "https://api.pagseguro.com", URLPublica: "https://ingressos.exemplo"}, false},
		{"ambiente inválido", map[string]string{"DATABASE_URL": "x", "PAGBANK_AMBIENTE": "teste"}, Config{}, true},
		{"url sem https", map[string]string{"DATABASE_URL": "x", "URL_PUBLICA": "http://ingressos.exemplo"}, Config{}, true},
		{"links inválido", map[string]string{"DATABASE_URL": "x", "MOSTRAR_LINKS": "sim"}, Config{}, true},
		{"gmail", map[string]string{"DATABASE_URL": "x", "GMAIL_CLIENT_ID": "id", "GMAIL_CLIENT_SECRET": "s", "GMAIL_REFRESH_TOKEN": "r",
			"GMAIL_REMETENTE": "ingressos@exemplo.com", "GMAIL_NOME_REMETENTE": " Ingressos "},
			Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, PagBankURL: sandbox, GmailClientID: "id", GmailClientSecret: "s",
				GmailRefreshToken: "r", GmailRemetente: "ingressos@exemplo.com", GmailNomeRemetente: "Ingressos"}, false},
		{"gmail sem remetente", map[string]string{"DATABASE_URL": "x", "GMAIL_CLIENT_ID": "id", "GMAIL_CLIENT_SECRET": "s", "GMAIL_REFRESH_TOKEN": "r"}, Config{}, true},
		{"gmail remetente com nome", map[string]string{"DATABASE_URL": "x", "GMAIL_REMETENTE": "Ingressos <i@exemplo.com>"}, Config{}, true},
		{"só para autorizar", map[string]string{"DATABASE_URL": "x", "GMAIL_CLIENT_ID": "id", "GMAIL_CLIENT_SECRET": "s"},
			Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, PagBankURL: sandbox, GmailClientID: "id", GmailClientSecret: "s"}, false},
		{"booleano inválido", map[string]string{"DATABASE_URL": "x", "COOKIE_SECURE": "talvez"}, Config{}, true},
	}
	for _, c := range casos {
		t.Run(c.nome, func(t *testing.T) {
			got, err := Carregar(func(k string) string { return c.env[k] })
			if (err != nil) != c.erro || got != c.quer {
				t.Fatalf("got %+v, erro %v", got, err)
			}
		})
	}
}

func TestBaseDosLinks(t *testing.T) {
	casos := map[string]Config{
		"https://ingressos.exemplo": {URLPublica: "https://ingressos.exemplo", HTTPAddr: ":9"},
		"http://localhost:9":        {HTTPAddr: ":9"},
		"http://localhost:8081":     {HTTPAddr: "0.0.0.0:8081"},
	}
	for quer, c := range casos {
		if got := c.BaseDosLinks(); got != quer {
			t.Errorf("%+v: got %q, quer %q", c, got, quer)
		}
	}
}
