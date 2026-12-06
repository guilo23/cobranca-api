// Package config lê a configuração das variáveis de ambiente.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type Config struct {
	DatabaseURL  string
	HTTPAddr     string
	CookieSecure bool
	// Atrás de um proxy reverso, o IP do visitante (limite de envios do
	// formulário de compra) vem do último item de X-Forwarded-For.
	ProxyReverso bool
	// Só em ambiente local: mostra no painel e no log o link do formulário,
	// enquanto não há envio de e-mail.
	MostrarLinks bool
	// Sem token, o pagamento fica indisponível.
	PagBankToken string
	PagBankURL   string // sandbox ou produção
	// Endereço público (https) do sistema: webhook e retorno do Checkout.
	URLPublica string
}

// Carregar recebe a função de leitura (os.Getenv em produção).
func Carregar(env func(string) string) (Config, error) {
	c := Config{
		DatabaseURL:  env("DATABASE_URL"),
		HTTPAddr:     env("HTTP_ADDR"),
		CookieSecure: true,
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL não definida")
	}
	if c.HTTPAddr == "" {
		c.HTTPAddr = ":8080"
	}
	if v := env("COOKIE_SECURE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("COOKIE_SECURE inválida: %q", v)
		}
		c.CookieSecure = b
	}
	for nome, destino := range map[string]*bool{"MOSTRAR_LINKS": &c.MostrarLinks, "PROXY_REVERSO": &c.ProxyReverso} {
		if v := env(nome); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return Config{}, fmt.Errorf("%s inválida: %q", nome, v)
			}
			*destino = b
		}
	}
	c.PagBankToken = env("PAGBANK_TOKEN")
	switch env("PAGBANK_AMBIENTE") {
	case "", "sandbox":
		c.PagBankURL = "https://sandbox.api.pagseguro.com"
	case "producao":
		c.PagBankURL = "https://api.pagseguro.com"
	default:
		return Config{}, fmt.Errorf("PAGBANK_AMBIENTE deve ser sandbox ou producao: %q", env("PAGBANK_AMBIENTE"))
	}
	if v := strings.TrimRight(env("URL_PUBLICA"), "/"); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return Config{}, fmt.Errorf("URL_PUBLICA precisa ser https://dominio: %q", v)
		}
		c.URLPublica = v
	}
	return c, nil
}
