package web

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/planilha"
	"github.com/guilo23/cobranca-api/internal/sincronizacao"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

const (
	tokenDeTeste = "token-de-teste-com-32-caracteres!"
	idDeTeste    = "planilha-aaaaaaaaaaaaaaaa"
)

type folhaFixa struct{ erro error }

func (f *folhaFixa) Ler(context.Context, string) ([][]planilha.Celula, error) {
	linha := func(v ...string) (l []planilha.Celula) {
		for _, s := range v {
			l = append(l, planilha.Celula{Texto: s})
		}
		return l
	}
	return [][]planilha.Celula{
		linha("id", "nome", "cpf", "email", "telefone", "quantidade", "valor_total", "metodo", "parcelas", "dia_pagamento"),
		linha("1", "Ana", "52998224725", "ana@exemplo.com", "11999990000", "1", "100", "pix"),
		linha("2", "<b>x</b>", "000", "b@exemplo.com", "1", "1", "100", "pix"),
	}, f.erro
}

func montarSincronizacao(t *testing.T) (ambiente, *folhaFixa) {
	t.Helper()
	pool := testebanco.Migrado(t)
	folha := &folhaFixa{}
	a := montarCom(t, pool, Opcoes{
		SyncToken:     tokenDeTeste,
		Sincronizador: sincronizacao.Novo(pool, folha, func() time.Time { return time.Date(2098, 1, 1, 0, 0, 0, 0, time.UTC) }),
	})
	if _, err := pool.Exec(context.Background(), `INSERT INTO eventos (nome, data, local, preco_centavos, capacidade,
		limite_por_comprador, vendas_inicio, vendas_fim, planilha_id, status)
		VALUES ('Festa', '2099-01-01', 'x', 10000, 10, 2, '2097-01-01', '2098-12-01', $1, 'publicado')`, idDeTeste); err != nil {
		t.Fatal(err)
	}
	return a, folha
}

func (a ambiente) gatilho(t *testing.T, autorizacao, corpo string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", a.url+"/api/sincronizar", strings.NewReader(corpo))
	if autorizacao != "" {
		req.Header.Set("Authorization", autorizacao)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := new(strings.Builder)
	if _, err := io.Copy(buf, resp.Body); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, buf.String()
}

func TestGatilho(t *testing.T) {
	a, folha := montarSincronizacao(t)
	corpo := `{"planilha_id":"` + idDeTeste + `"}`

	for _, aut := range []string{"", "Bearer errado", tokenDeTeste, "Bearer "} {
		if status, _ := a.gatilho(t, aut, corpo); status != http.StatusUnauthorized {
			t.Errorf("%q: %d", aut, status)
		}
	}
	bearer := "Bearer " + tokenDeTeste
	if status, _ := a.gatilho(t, bearer, "{"); status != http.StatusBadRequest {
		t.Errorf("corpo ruim: %d", status)
	}
	if status, _ := a.gatilho(t, bearer, `{"planilha_id":"outra"}`); status != http.StatusNotFound {
		t.Errorf("desconhecida: %d", status)
	}
	status, resposta := a.gatilho(t, bearer, corpo)
	if status != http.StatusOK || !strings.Contains(resposta, `"novas":1`) || !strings.Contains(resposta, `"erros":1`) {
		t.Fatalf("sincronizar: %d %s", status, resposta)
	}
	folha.erro = planilha.Erro("Sem acesso.")
	if status, _ := a.gatilho(t, bearer, corpo); status != http.StatusBadGateway {
		t.Errorf("falha: %d", status)
	}
}

func TestGatilhoSemTokenConfigurado(t *testing.T) {
	a := montar(t)
	for _, aut := range []string{"", "Bearer ", "Bearer qualquer"} {
		if status, _ := a.gatilho(t, aut, `{"planilha_id":"x"}`); status != http.StatusUnauthorized {
			t.Errorf("%q: %d", aut, status)
		}
	}
}

func TestTelaSincronizacao(t *testing.T) {
	a, _ := montarSincronizacao(t)
	a.entrar(t)

	resp, _ := a.pedir(t, "POST", "/sincronizacao/1", url.Values{})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("sincronizar: %d", resp.StatusCode)
	}
	_, corpo := a.pedir(t, "GET", "/sincronizacao", nil)
	for _, quer := range []string{"Festa", "Sincronização concluída.", "CPF inválido", "Vendas importadas no total: 1"} {
		if !strings.Contains(corpo, quer) {
			t.Errorf("tela sem %q", quer)
		}
	}
	if resp, _ = a.pedir(t, "POST", "/sincronizacao/999", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("inexistente: %d", resp.StatusCode)
	}
}
