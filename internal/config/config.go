// Package config lê a configuração das variáveis de ambiente.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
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
	// Só em ambiente local: mostra os links no painel e, sem Gmail, os
	// e-mails "saem" só no log.
	MostrarLinks bool
	// Sem token, o pagamento fica indisponível.
	PagBankToken string
	PagBankURL   string // sandbox ou produção
	// Endereço público (https) do sistema: webhook e retorno do Checkout.
	URLPublica string
	// Conta Gmail dedicada (OAuth). Sem refresh token, não há envio pelo Gmail.
	GmailClientID, GmailClientSecret string
	GmailRefreshToken                string
	GmailRemetente                   string // endereço da conta
	GmailNomeRemetente               string
}

// Gmail diz se o envio pelo Gmail está configurado.
func (c Config) Gmail() bool { return c.GmailRefreshToken != "" }

// BaseDosLinks é o início dos links dos e-mails: a URL pública ou, sem ela,
// o endereço local.
func (c Config) BaseDosLinks() string {
	if c.URLPublica != "" {
		return c.URLPublica
	}
	_, porta, err := net.SplitHostPort(c.HTTPAddr)
	if err != nil || porta == "" {
		porta = "8080"
	}
	return "http://localhost:" + porta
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
	c.GmailClientID = env("GMAIL_CLIENT_ID")
	c.GmailClientSecret = env("GMAIL_CLIENT_SECRET")
	c.GmailRefreshToken = env("GMAIL_REFRESH_TOKEN")
	c.GmailRemetente = env("GMAIL_REMETENTE")
	c.GmailNomeRemetente = strings.TrimSpace(env("GMAIL_NOME_REMETENTE"))
	if c.GmailRemetente != "" {
		if a, err := mail.ParseAddress(c.GmailRemetente); err != nil || a.Address != c.GmailRemetente {
			return Config{}, fmt.Errorf("GMAIL_REMETENTE precisa ser só o endereço: %q", c.GmailRemetente)
		}
	}
	if c.Gmail() && (c.GmailClientID == "" || c.GmailClientSecret == "" || c.GmailRemetente == "") {
		return Config{}, errors.New("com GMAIL_REFRESH_TOKEN, defina também GMAIL_CLIENT_ID, GMAIL_CLIENT_SECRET e GMAIL_REMETENTE")
	}
	return c, nil
}
