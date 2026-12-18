package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/email"
	emailfalso "github.com/guilo23/cobranca-api/internal/email/falso"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

// montarVenda cria um evento publicado com uma venda pendente de 2 ingressos.
func montarVenda(t *testing.T, op Opcoes) (ambiente, string) {
	t.Helper()
	pool := testebanco.Migrado(t)
	a := montarCom(t, pool, op)
	var id int64
	err := pool.QueryRow(context.Background(), `WITH e AS (
			INSERT INTO eventos (nome, data, local, preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos,
				capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status)
			VALUES ('Festa', '2099-01-01', 'Salão', 10000, 1, 10000, 10, 2, '2097-01-01', '2098-12-01', 'publicado')
			RETURNING id),
		c AS (INSERT INTO clientes (cpf, nome, email, telefone)
			VALUES ('52998224725', 'Ana Compradora', 'ana@exemplo.com', '11999990000') RETURNING id)
		INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo,
			preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos, quantidade_extras,
			valor_total_centavos, metodo, parcelas)
		SELECT e.id, c.id, 'Ana Compradora', 'ana@exemplo.com', '11999990000', 2, 'pacote', 10000, 1, 10000, 1,
			20000, 'pix', 1
		FROM e, c RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return a, "/vendas/" + strconv.FormatInt(id, 10)
}

func (a ambiente) status(t *testing.T) (s string) {
	t.Helper()
	if err := a.pool.QueryRow(context.Background(), "SELECT status FROM vendas").Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// postar faz o POST e devolve a página para onde ele redirecionou.
func (a ambiente) postar(t *testing.T, rota string, dados url.Values) string {
	t.Helper()
	resp, _ := a.pedir(t, "POST", rota, dados)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("%s: %d", rota, resp.StatusCode)
	}
	_, corpo := a.pedir(t, "GET", resp.Header.Get("Location"), nil)
	return corpo
}

var linkDoFormulario = regexp.MustCompile(`href="(/formulario/[A-Z0-9]+)"`)

// entregar envia os e-mails da fila, como o agendador faria.
func (a ambiente) entregar(t *testing.T) {
	t.Helper()
	fila := email.NovaFila(a.pool, &emailfalso.Enviador{}, "https://ingressos.exemplo", time.Now)
	if err := fila.Processar(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// aprovar aprova a venda, entrega o e-mail e devolve o link do formulário.
func (a ambiente) aprovar(t *testing.T, venda string) string {
	t.Helper()
	m := linkDoFormulario.FindStringSubmatch(a.postar(t, venda+"/aprovar", nil))
	if m == nil {
		t.Fatal("aprovação sem link")
	}
	a.entregar(t)
	return m[1]
}

func TestFluxoDeAprovacaoEFormulario(t *testing.T) {
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true})
	a.entrar(t)

	if _, corpo := a.pedir(t, "GET", "/aprovacoes", nil); !strings.Contains(corpo, "Ana Compradora") {
		t.Fatal("venda pendente fora da lista")
	}
	if corpo := a.postar(t, venda+"/rejeitar", url.Values{"motivo": {" "}}); !strings.Contains(corpo, "Informe o motivo da rejeição.") {
		t.Fatal("rejeição sem motivo aceita")
	}
	corpo := a.postar(t, venda+"/aprovar", nil)
	m := linkDoFormulario.FindStringSubmatch(corpo)
	if m == nil || !strings.Contains(corpo, "Venda aprovada.") {
		t.Fatalf("aprovação sem link: %s", corpo)
	}
	link := m[1]
	// Até o e-mail sair, o link não abre: as 24h contam do envio.
	if resp, _ := a.pedir(t, "GET", link, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("link antes do envio: %d", resp.StatusCode)
	}
	if _, corpo := a.pedir(t, "GET", "/cobrancas", nil); !strings.Contains(corpo, "E-mail com o link na fila de envio.") {
		t.Fatal("cobranças sem o aviso da fila")
	}
	a.entregar(t)
	if corpo := a.postar(t, venda+"/aprovar", nil); !strings.Contains(corpo, "Nada foi feito: a venda está aguardando titulares.") {
		t.Fatal("segunda aprovação sem recusa")
	}

	// O comprador não tem sessão.
	comprador := ambiente{url: a.url, cliente: &http.Client{}}
	resp, corpo := comprador.pedir(t, "GET", link, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Ingresso 1: o seu") || !strings.Contains(corpo, "529.982.247-25") ||
		!strings.Contains(corpo, "Ingresso 2") || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("formulário: %d", resp.StatusCode)
	}
	resp, corpo = comprador.pedir(t, "POST", link, url.Values{"nome": {"Bruno"}, "cpf": {"123"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "CPF inválido.") || !strings.Contains(corpo, `value="Bruno"`) {
		t.Fatalf("CPF inválido: %d", resp.StatusCode)
	}
	conferirErroLigado(t, corpo, "cpf.0")
	if !strings.Contains(corpo, ">Ingresso 2: CPF inválido.</a>") {
		t.Error("resumo não diz de qual ingresso é o erro")
	}
	resp, corpo = comprador.pedir(t, "POST", link, url.Values{"nome": {"Bruno"}, "cpf": {"11144477735"}})
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, "Titulares recebidos") {
		t.Fatalf("envio: %d", resp.StatusCode)
	}
	for _, metodo := range []string{"GET", "POST"} {
		if resp, _ = comprador.pedir(t, metodo, link, url.Values{"nome": {"x"}}); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s de link usado: %d", metodo, resp.StatusCode)
		}
	}

	if _, corpo = a.pedir(t, "GET", "/cobrancas", nil); !strings.Contains(corpo, "Ana Compradora") {
		t.Fatal("venda fora de cobranças")
	}
	if resp, corpo = a.pedir(t, "GET", venda+"/expirar", nil); resp.StatusCode != http.StatusOK || !strings.Contains(corpo, ">Expirar</button>") {
		t.Fatalf("confirmação: %d", resp.StatusCode)
	}
	if a.status(t) != "aguardando_pagamento" {
		t.Fatal("a tela de confirmação já expirou a venda")
	}
	if corpo = a.postar(t, venda+"/expirar", nil); !strings.Contains(corpo, "Venda expirada.") || a.status(t) != "expirada" {
		t.Fatalf("expirar: %s", a.status(t))
	}
	if resp, _ = a.pedir(t, "GET", "/vendas/999/expirar", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("venda inexistente: %d", resp.StatusCode)
	}
}

func TestLinkSoApareceComAOpcao(t *testing.T) {
	a, venda := montarVenda(t, Opcoes{})
	a.entrar(t)
	corpo := a.postar(t, venda+"/aprovar", nil)
	if !strings.Contains(corpo, "Venda aprovada.") || strings.Contains(corpo, "/formulario/") {
		t.Fatal("link mostrado sem MOSTRAR_LINKS")
	}
	corpo = a.postar(t, venda+"/reenviar-formulario", nil)
	if !strings.Contains(corpo, "Link novo gerado") || strings.Contains(corpo, "/formulario/") {
		t.Fatal("link mostrado sem MOSTRAR_LINKS")
	}
}

func TestCancelarVenda(t *testing.T) {
	a, venda := montarVenda(t, Opcoes{})
	a.entrar(t)
	if _, corpo := a.pedir(t, "GET", "/vendas", nil); !strings.Contains(corpo, venda+"/cancelar") {
		t.Fatal("venda ativa sem o botão Cancelar")
	}
	resp, corpo := a.pedir(t, "GET", venda+"/cancelar", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(corpo, ">Cancelar venda</button>") || a.status(t) != "pendente" {
		t.Fatalf("confirmação: %d, %s", resp.StatusCode, a.status(t))
	}
	if corpo = a.postar(t, venda+"/cancelar", url.Values{"motivo": {" "}}); !strings.Contains(corpo, "Informe o motivo do cancelamento.") ||
		a.status(t) != "pendente" {
		t.Fatalf("sem motivo: %s", a.status(t))
	}
	corpo = a.postar(t, venda+"/cancelar", url.Values{"motivo": {"Não estuda na escola"}})
	if !strings.Contains(corpo, "Venda cancelada.") || a.status(t) != "cancelada" || strings.Contains(corpo, venda+"/cancelar") {
		t.Fatalf("cancelar: %s", a.status(t))
	}
	if resp, _ = a.pedir(t, "GET", "/vendas/999/cancelar", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("venda inexistente: %d", resp.StatusCode)
	}
}
