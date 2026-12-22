package web

import (
	"bytes"
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/auth"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
)

// comoPortaria devolve outro navegador, logado como portaria.
func (a ambiente) comoPortaria(t *testing.T) ambiente {
	t.Helper()
	if err := a.srv.usuarios.Criar(context.Background(), "porta@exemplo.com", "Porteiro", "senha-da-porta", auth.Portaria); err != nil {
		t.Fatal(err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a.cliente = &http.Client{Jar: jar, CheckRedirect: a.cliente.CheckRedirect}
	resp, _ := a.pedir(t, "POST", "/login", url.Values{"email": {"porta@exemplo.com"}, "senha": {"senha-da-porta"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/portaria" {
		t.Fatalf("login da portaria: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	return a
}

func TestPortariaSemAcessoAoPainel(t *testing.T) {
	a := montar(t)
	p := a.comoPortaria(t)
	var abertas []string
	for _, r := range a.srv.rotas() {
		if r.acesso == todos {
			continue
		}
		if r.acesso == logados {
			abertas = append(abertas, r.padrao)
			continue
		}
		metodo, caminho, _ := strings.Cut(r.padrao, " ")
		caminho = strings.NewReplacer("{id}", "1", "{titular}", "1").Replace(caminho)
		resp, corpo := p.pedir(t, metodo, caminho, url.Values{"nome": {"invasor"}})
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(corpo, "só acessa a portaria") {
			t.Errorf("%s: %d", r.padrao, resp.StatusCode)
		}
	}
	// Abrir uma rota para a portaria precisa ser uma decisão explícita.
	if quer := []string{"POST /logout", "GET /{$}", "GET /portaria", "GET /portaria/{id}",
		"POST /portaria/{id}/consultar", "POST /portaria/{id}/entrada"}; !slices.Equal(abertas, quer) {
		t.Errorf("rotas da portaria = %v", abertas)
	}
	if a.contarEventos(t) != 0 {
		t.Error("a portaria criou um evento")
	}
	if resp, _ := p.pedir(t, "GET", "/", nil); resp.Header.Get("Location") != "/portaria" {
		t.Errorf("início: %s", resp.Header.Get("Location"))
	}
	if resp, corpo := p.pedir(t, "GET", "/portaria", nil); resp.StatusCode != http.StatusOK ||
		!strings.Contains(corpo, "Nenhum evento com check-in") || strings.Contains(corpo, "Painel") {
		t.Error("portaria sem eventos")
	}
}

// Papel, senha e desativação valem nas sessões já abertas.
func TestMudancaDeUsuarioValeNaHora(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	p := a.comoPortaria(t)
	if _, err := a.pool.Exec(ctx, "UPDATE usuarios SET papel = 'admin' WHERE email = 'porta@exemplo.com'"); err != nil {
		t.Fatal(err)
	}
	if resp, _ := p.pedir(t, "GET", "/eventos", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("virou admin: %d", resp.StatusCode)
	}
	if err := a.srv.usuarios.TrocarSenha(ctx, "porta@exemplo.com", "outra-senha"); err != nil {
		t.Fatal(err)
	}
	resp, _ := p.pedir(t, "GET", "/portaria", nil)
	recusado(t, resp, "senha trocada")

	a.entrar(t)
	if err := a.srv.usuarios.Desativar(ctx, "admin@exemplo.com"); err != nil {
		t.Fatal(err)
	}
	resp, _ = a.pedir(t, "GET", "/eventos", nil)
	recusado(t, resp, "desativado")
	if resp, _ = a.pedir(t, "POST", "/login", url.Values{"email": {"admin@exemplo.com"}, "senha": {"senha-correta"}}); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("desativado entrou: %d", resp.StatusCode)
	}
}

var ingressoDaEntrada = regexp.MustCompile(`name="ingresso" value="(\d+)"`)

func TestCheckInPelasTelas(t *testing.T) {
	ctx := context.Background()
	pb := falso.Novo()
	a, venda := montarVenda(t, Opcoes{MostrarLinks: true, PagBank: pb})
	a.entrar(t)
	formulario := a.aprovar(t, venda)
	_, corpo := a.pedir(t, "POST", formulario, url.Values{"nome": {"Bia"}, "cpf": {"111.444.777-35"}})
	a.pedir(t, "GET", regexp.MustCompile(`/pagar/[A-Z0-9]+`).FindString(corpo), nil)
	if err := a.srv.cobranca.Conciliar(ctx, pb.Pagar(pb.Pedidos()[0].ID, time.Now())); err != nil {
		t.Fatal(err)
	}
	token := func(nome string) (s string) {
		t.Helper()
		if err := a.pool.QueryRow(ctx, "SELECT i.token FROM ingressos i JOIN titulares t ON t.id = i.titular_id WHERE t.nome = $1", nome).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	p := a.comoPortaria(t)
	if resp, _ := p.pedir(t, "GET", "/portaria", nil); resp.Header.Get("Location") != "/portaria/1" {
		t.Fatalf("um evento só: %s", resp.Header.Get("Location"))
	}
	if _, corpo = p.pedir(t, "GET", "/portaria/1", nil); !strings.Contains(corpo, "/static/leitor.js") || !strings.Contains(corpo, `name="cpf"`) {
		t.Fatal("leitor")
	}
	// A CSP bloqueia estilo e script inline; o cabeçalho é o do visual novo.
	conter(t, corpo, false, "style=", "<style", "onclick", "<script>")
	conter(t, corpo, true, `href="#conteudo"`, `id="conteudo"`, `class="marca"`, `aria-label="Portaria"`)

	// Fora do período, mostra o ingresso sem o botão de entrada.
	qr := url.Values{"token": {token("Ana Compradora")}}
	_, corpo = p.pedir(t, "POST", "/portaria/1/consultar", qr)
	if !strings.Contains(corpo, "Fora do horário de check-in") || ingressoDaEntrada.MatchString(corpo) {
		t.Fatal("entrada oferecida fora do período")
	}
	if _, err := a.pool.Exec(ctx, `UPDATE eventos SET data = now() + interval '1 hour',
		vendas_inicio = now() - interval '2 days', vendas_fim = now() - interval '1 day'`); err != nil {
		t.Fatal(err)
	}

	_, corpo = p.pedir(t, "POST", "/portaria/1/consultar", qr)
	for _, proibido := range []string{"529.982", "ana@exemplo.com", "11999990000", "R$", "Painel"} {
		if strings.Contains(corpo, proibido) {
			t.Errorf("a portaria viu %q", proibido)
		}
	}
	achado := ingressoDaEntrada.FindStringSubmatch(corpo)
	if achado == nil || !strings.Contains(corpo, "Liberado: falta confirmar") || !strings.Contains(corpo, "Ana Compradora") || !strings.Contains(corpo, "***.982.247-**") {
		t.Fatal("leitura do QR")
	}
	entrada := url.Values{"ingresso": {achado[1]}, "via": {"qr"}}
	if _, corpo = p.pedir(t, "POST", "/portaria/1/entrada", entrada); !strings.Contains(corpo, "Entrada registrada") {
		t.Fatal("entrada")
	}
	if _, corpo = p.pedir(t, "POST", "/portaria/1/entrada", entrada); !strings.Contains(corpo, "Ingresso já usado") || strings.Contains(corpo, "Pode entrar") {
		t.Fatal("segundo uso")
	}

	// Pelo CPF.
	resp, corpo := p.pedir(t, "POST", "/portaria/1/consultar", url.Values{"cpf": {"123"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "CPF inválido") {
		t.Fatalf("CPF inválido: %d", resp.StatusCode)
	}
	if _, corpo = p.pedir(t, "POST", "/portaria/1/consultar", url.Values{"cpf": {"123.456.789-09"}}); !strings.Contains(corpo, "Nenhum ingresso válido com este CPF") {
		t.Fatal("CPF sem ingresso")
	}
	porCPF := url.Values{"cpf": {"111.444.777-35"}}
	_, corpo = p.pedir(t, "POST", "/portaria/1/consultar", porCPF)
	achado = ingressoDaEntrada.FindStringSubmatch(corpo)
	if achado == nil || !strings.Contains(corpo, "documento na mão") {
		t.Fatal("busca por CPF")
	}
	// Bloqueio: sem dizer o motivo.
	if _, err := a.pool.Exec(ctx, "UPDATE vendas SET entrada_bloqueada_em = now(), bloqueio_motivo = 'Estorno de R$ 10'"); err != nil {
		t.Fatal(err)
	}
	if _, corpo = p.pedir(t, "POST", "/portaria/1/consultar", porCPF); !strings.Contains(corpo, "Entrada bloqueada") ||
		!strings.Contains(corpo, "Procure o responsável") || strings.Contains(corpo, "storno") || ingressoDaEntrada.MatchString(corpo) {
		t.Fatal("bloqueio")
	}
	if _, err := a.pool.Exec(ctx, "UPDATE vendas SET entrada_bloqueada_em = NULL, bloqueio_motivo = NULL"); err != nil {
		t.Fatal(err)
	}
	p.pedir(t, "POST", "/portaria/1/entrada", url.Values{"ingresso": {achado[1]}, "via": {"cpf"}})

	for _, c := range []struct {
		rota  string
		dados url.Values
		quer  int
	}{{"/portaria/9/consultar", qr, 404}, {"/portaria/x/entrada", entrada, 404},
		{"/portaria/1/entrada", url.Values{"ingresso": {"x"}, "via": {"qr"}}, 400},
		{"/portaria/1/entrada", url.Values{"ingresso": {"1"}, "via": {"outra"}}, 400}} {
		if resp, _ := p.pedir(t, "POST", c.rota, c.dados); resp.StatusCode != c.quer {
			t.Errorf("%s: %d", c.rota, resp.StatusCode)
		}
	}

	// No painel: quem registrou, lista impressa e desfazer.
	_, corpo = a.pedir(t, "GET", venda+"/ingressos", nil)
	if !strings.Contains(corpo, "por Porteiro (QR)") || !strings.Contains(corpo, "por Porteiro (busca por CPF)") {
		t.Fatal("painel sem quem registrou")
	}
	resp, corpo = a.pedir(t, "GET", "/eventos/1/lista-da-portaria", nil)
	if resp.Header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(corpo, "%PDF-") {
		t.Fatalf("lista: %d %v", resp.StatusCode, resp.Header)
	}
	desfazer := "/ingressos/" + achado[1] + "/desfazer"
	if _, corpo = a.pedir(t, "GET", desfazer, nil); !strings.Contains(corpo, "Bia entrou em") {
		t.Fatal("tela de desfazer")
	}
	if resp, corpo = a.pedir(t, "POST", desfazer, url.Values{"motivo": {" "}}); resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(corpo, "Informe o motivo") {
		t.Fatalf("sem motivo: %d", resp.StatusCode)
	}
	if corpo = a.postar(t, desfazer, url.Values{"motivo": {"Toque errado"}}); !strings.Contains(corpo, "Check-in desfeito") {
		t.Fatal("desfazer")
	}
	if resp, _ = a.pedir(t, "GET", desfazer, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("sem check-in: %d", resp.StatusCode)
	}
	if _, corpo = p.pedir(t, "POST", "/portaria/1/consultar", porCPF); !strings.Contains(corpo, "Liberado: falta confirmar") {
		t.Fatal("o ingresso não voltou a valer")
	}
	if _, corpo = a.pedir(t, "GET", "/portaria/1", nil); !strings.Contains(corpo, "Painel") {
		t.Fatal("admin sem o caminho de volta ao painel")
	}
}

// Cada resultado tem cor, ícone e som próprios, e o foco vai para o botão
// que segue: confirmar quando dá, senão ler o próximo.
func TestRespostaDaPortaria(t *testing.T) {
	agora := time.Now()
	liberado := ingresso.Entrada{Situacao: ingresso.Liberado, IngressoID: 7, Titular: "Bia", NoPeriodo: true}
	icones, err := os.ReadFile("static/lucide/icones.svg")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		nome              string
		r                 resposta
		cor, icone, sinal string
		titulo            string
		focoEmConfirmar   bool
	}{
		{"registrada", resposta{Entrada: liberado, Registrada: true}, "registrada", "circle-check", "bom", "Entrada registrada", false},
		{"falta confirmar", resposta{Entrada: liberado}, "confirmar", "id-card", "bom", "Liberado: falta confirmar", true},
		{"fora do horário", resposta{Entrada: ingresso.Entrada{Situacao: ingresso.Liberado}}, "atencao", "clock", "ruim", "Fora do horário", false},
		{"bloqueada", resposta{Entrada: ingresso.Entrada{Situacao: ingresso.Bloqueado}}, "atencao", "triangle-alert", "ruim", "Entrada bloqueada", false},
		{"CPF inválido", resposta{CPFErrado: true, Via: ingresso.PorCPF}, "atencao", "triangle-alert", "ruim", "CPF inválido", false},
		{"já usado", resposta{Entrada: ingresso.Entrada{Situacao: ingresso.Usado, UsadoEm: &agora}}, "recusado", "circle-x", "ruim", "Ingresso já usado", false},
		{"outro evento", resposta{Entrada: ingresso.Entrada{Situacao: ingresso.OutroEvento}}, "recusado", "circle-x", "ruim", "outro evento", false},
		{"inválido", resposta{Entrada: ingresso.Entrada{Situacao: ingresso.Invalido}}, "recusado", "circle-x", "ruim", "Ingresso inválido", false},
	} {
		t.Run(c.nome, func(t *testing.T) {
			var b bytes.Buffer
			if err := mostrarResposta(1, c.r).Render(context.Background(), &b); err != nil {
				t.Fatal(err)
			}
			html := b.String()
			conter(t, html, true, `class="cartao resposta `+c.cor+`"`, `data-sinal="`+c.sinal+`"`,
				`icones.svg#`+c.icone+`"`, c.titulo)
			conter(t, string(icones), true, `id="`+c.icone+`"`)
			if strings.Count(html, "autofocus") != 1 {
				t.Errorf("autofocus: %d", strings.Count(html, "autofocus"))
			}
			if emConfirmar := strings.Contains(html, "<button type=\"submit\" autofocus>Confirmar entrada"); emConfirmar != c.focoEmConfirmar {
				t.Errorf("foco em confirmar = %v", emConfirmar)
			}
		})
	}
}

// O resultado é lido ao sol: só as cores do tema (variáveis), nunca uma solta.
func TestCoresDaPortariaSoPorVariaveis(t *testing.T) {
	css, err := os.ReadFile("static/estilo.css")
	if err != nil {
		t.Fatal(err)
	}
	cor := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(`)
	var regras int
	for _, linha := range strings.Split(string(css), "\n") {
		if !regexp.MustCompile(`^\s*(\.resposta|\.cabecalho-portaria|\.leitor|\.portaria|\.escolha)`).MatchString(linha) {
			continue
		}
		regras++
		if cor.MatchString(linha) {
			t.Errorf("cor solta: %s", linha)
		}
	}
	if regras < 10 {
		t.Errorf("só %d regras da portaria", regras)
	}
}
