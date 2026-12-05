// Package config lê a configuração das variáveis de ambiente.
package config

import (
	"errors"
	"fmt"
	"strconv"
)

type Config struct {
	DatabaseURL  string
	HTTPAddr     string
	CookieSecure bool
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
	return c, nil
}
