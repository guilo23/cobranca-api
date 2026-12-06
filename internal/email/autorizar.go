package email

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const urlConsentimento = "https://accounts.google.com/o/oauth2/v2/auth"

// Autorizacao é o consentimento da conta Gmail, feito uma vez pelo comando
// autorizar-gmail para obter o refresh token (fluxo de app instalado, PKCE).
type Autorizacao struct {
	ClientID, ClientSecret string
	Redirect               string // http://127.0.0.1:porta
	estado, verificador    string
	urlToken               string
}

func NovaAutorizacao(clientID, clientSecret, redirect string) Autorizacao {
	return Autorizacao{clientID, clientSecret, redirect, rand.Text(), rand.Text() + rand.Text(), urlToken}
}

// URL é o endereço que o dono da conta abre no navegador.
func (a Autorizacao) URL() string {
	desafio := sha256.Sum256([]byte(a.verificador))
	return urlConsentimento + "?" + url.Values{
		"client_id":             {a.ClientID},
		"redirect_uri":          {a.Redirect},
		"response_type":         {"code"},
		"scope":                 {EscopoEnvio},
		"access_type":           {"offline"},
		"prompt":                {"consent"}, // garante um refresh token novo
		"state":                 {a.estado},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(desafio[:])},
		"code_challenge_method": {"S256"},
	}.Encode()
}

// Codigo tira o código do endereço para onde o Google redirecionou.
func (a Autorizacao) Codigo(consulta url.Values) (string, error) {
	if e := consulta.Get("error"); e != "" {
		return "", fmt.Errorf("o Google recusou: %s", e)
	}
	if consulta.Get("state") != a.estado {
		return "", errors.New("o endereço não é desta autorização (state diferente)")
	}
	codigo := consulta.Get("code")
	if codigo == "" {
		return "", errors.New("o endereço não tem o código")
	}
	return codigo, nil
}

// Trocar troca o código pelo refresh token.
func (a Autorizacao) Trocar(ctx context.Context, codigo string) (string, error) {
	var r struct {
		RefreshToken string `json:"refresh_token"`
	}
	err := postarToken(ctx, &http.Client{Timeout: 30 * time.Second}, a.urlToken, url.Values{
		"client_id":     {a.ClientID},
		"client_secret": {a.ClientSecret},
		"code":          {codigo},
		"code_verifier": {a.verificador},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {a.Redirect},
	}, &r)
	if err == nil && r.RefreshToken == "" {
		err = errors.New("o Google não devolveu refresh token")
	}
	return r.RefreshToken, err
}
