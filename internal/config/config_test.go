package config

import "testing"

func TestCarregar(t *testing.T) {
	casos := []struct {
		nome string
		env  map[string]string
		quer Config
		erro bool
	}{
		{"sem banco", map[string]string{}, Config{}, true},
		{"padrões", map[string]string{"DATABASE_URL": "x"}, Config{"x", ":8080", true}, false},
		{"explícito", map[string]string{"DATABASE_URL": "x", "HTTP_ADDR": ":9", "COOKIE_SECURE": "false"}, Config{"x", ":9", false}, false},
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
