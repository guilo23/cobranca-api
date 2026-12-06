// Package config lê a configuração das variáveis de ambiente.
package config

import (
	"encoding/base64"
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
	// Opcionais: sem eles o gatilho e a sincronização ficam desligados.
	SyncToken         string
	GoogleCredenciais string // JSON da conta de serviço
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
	if v := env("MOSTRAR_LINKS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("MOSTRAR_LINKS inválida: %q", v)
		}
		c.MostrarLinks = b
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
	if c.SyncToken = env("SYNC_TOKEN"); c.SyncToken != "" && len(c.SyncToken) < 32 {
		return Config{}, errors.New("SYNC_TOKEN precisa ter pelo menos 32 caracteres")
	}
	if v := env("GOOGLE_CREDENTIALS_BASE64"); v != "" {
		b, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return Config{}, errors.New("GOOGLE_CREDENTIALS_BASE64 não é base64 válido")
		}
		c.GoogleCredenciais = string(b)
	}
	return c, nil
}
