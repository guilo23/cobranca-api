package planilha

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestGoogleLer(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v4/spreadsheets/abc/values/A:ZZ" || r.URL.Query().Get("valueRenderOption") != "UNFORMATTED_VALUE" {
			t.Errorf("chamada inesperada: %s", r.URL)
		}
		w.WriteHeader(status)
		w.Write([]byte(`{"values":[["id","cpf"],[1,"012",true],[]]}`))
	}))
	defer srv.Close()
	g := &Google{srv.Client(), srv.URL}

	got, err := g.Ler(context.Background(), "abc")
	quer := [][]Celula{{{Texto: "id"}, {Texto: "cpf"}}, {{"1", true}, {Texto: "012"}, {Texto: "true"}}, nil}
	if err != nil || !reflect.DeepEqual(got, quer) {
		t.Fatalf("got %#v, %v", got, err)
	}

	for _, status = range []int{403, 404, 429, 500} {
		var amigavel Erro
		if _, err := g.Ler(context.Background(), "abc"); !errors.As(err, &amigavel) {
			t.Errorf("status %d: %v", status, err)
		}
	}
}

func TestCredencialInvalida(t *testing.T) {
	if _, err := NovoGoogle([]byte("não é json")); err == nil {
		t.Fatal("queria erro")
	}
}

func TestAutenticaComContaDeServico(t *testing.T) {
	var autorizacao string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/token" {
			w.Write([]byte(`{"access_token":"token-falso","token_type":"Bearer","expires_in":3600}`))
			return
		}
		autorizacao = r.Header.Get("Authorization")
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	chave, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(chave)
	if err != nil {
		t.Fatal(err)
	}
	credencial, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "teste@exemplo.com", "token_uri": srv.URL + "/token",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	})
	if err != nil {
		t.Fatal(err)
	}
	g, err := NovoGoogle(credencial)
	if err != nil {
		t.Fatal(err)
	}
	g.base = srv.URL
	if _, err := g.Ler(context.Background(), "abc"); err != nil || autorizacao != "Bearer token-falso" {
		t.Fatalf("autorização = %q, %v", autorizacao, err)
	}
}
