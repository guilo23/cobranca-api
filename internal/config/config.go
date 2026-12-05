// Package config lê a configuração das variáveis de ambiente.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
)

type Config struct {
	DatabaseURL  string
	HTTPAddr     string
	CookieSecure bool
	// Opcionais: sem eles o gatilho e a sincronização ficam desligados.
	SyncToken         string
	GoogleCredenciais string // JSON da conta de serviço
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
