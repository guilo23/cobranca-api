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
		{"sincronização", map[string]string{"DATABASE_URL": "x", "SYNC_TOKEN": "0123456789012345678901234567890a", "GOOGLE_CREDENTIALS_BASE64": "e30="},
			Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, SyncToken: "0123456789012345678901234567890a", GoogleCredenciais: "{}", PagBankURL: sandbox}, false},
		{"token curto", map[string]string{"DATABASE_URL": "x", "SYNC_TOKEN": "curto"}, Config{}, true},
		{"base64 inválido", map[string]string{"DATABASE_URL": "x", "GOOGLE_CREDENTIALS_BASE64": "%%"}, Config{}, true},
		{"links", map[string]string{"DATABASE_URL": "x", "MOSTRAR_LINKS": "true"}, Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, MostrarLinks: true, PagBankURL: sandbox}, false},
		{"pagbank", map[string]string{"DATABASE_URL": "x", "PAGBANK_TOKEN": "t", "PAGBANK_AMBIENTE": "producao", "URL_PUBLICA": "https://ingressos.exemplo/"},
			Config{DatabaseURL: "x", HTTPAddr: ":8080", CookieSecure: true, PagBankToken: "t", PagBankURL: "https://api.pagseguro.com", URLPublica: "https://ingressos.exemplo"}, false},
		{"ambiente inválido", map[string]string{"DATABASE_URL": "x", "PAGBANK_AMBIENTE": "teste"}, Config{}, true},
		{"url sem https", map[string]string{"DATABASE_URL": "x", "URL_PUBLICA": "http://ingressos.exemplo"}, Config{}, true},
		{"links inválido", map[string]string{"DATABASE_URL": "x", "MOSTRAR_LINKS": "sim"}, Config{}, true},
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
