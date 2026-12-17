package web

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
)

// conferirErroLigado confere, na página recusada, que o campo aponta para a sua
// mensagem e que o resumo, com o foco, leva a ele. Só esses campos ficam
// marcados como inválidos.
func conferirErroLigado(t *testing.T, corpo string, campos ...string) {
	t.Helper()
	if !regexp.MustCompile(`<div class="alerta resumo" id="erros" role="alert" tabindex="-1" autofocus>`).MatchString(corpo) {
		t.Error("resumo de erros sem o foco")
	}
	if got := strings.Count(corpo, `aria-invalid="true"`); got != len(campos) {
		t.Errorf("%d campos marcados como inválidos; esperados %d", got, len(campos))
	}
	for _, c := range campos {
		tag := regexp.MustCompile(`<(?:input|select|textarea)[^>]*\bid="` + regexp.QuoteMeta(idDoCampo(c)) + `"[^>]*>`).FindString(corpo)
		if tag == "" {
			t.Errorf("%s: campo sem id", c)
			continue
		}
		descricao := regexp.MustCompile(`aria-describedby="([^"]*)"`).FindStringSubmatch(tag)
		if !strings.Contains(tag, `aria-invalid="true"`) || descricao == nil || !strings.Contains(" "+descricao[1]+" ", " "+idDoErro(c)+" ") {
			t.Errorf("%s: campo não aponta para a mensagem: %s", c, tag)
		}
		if !strings.Contains(corpo, `<span class="erro" id="`+idDoErro(c)+`">`) {
			t.Errorf("%s: mensagem sem o id", c)
		}
		if !strings.Contains(corpo, `href="#`+idDoCampo(c)+`"`) {
			t.Errorf("%s: resumo não leva ao campo", c)
		}
	}
}

func TestErrosEmOrdem(t *testing.T) {
	compra := telaDeCompra{Erros: map[string]string{
		"geral": "Sem vagas.", "forma": "Escolha a forma de pagamento.", "cpf": "CPF inválido.", "outro": "Erro novo.",
	}}
	want := []itemDeErro{{"cpf", "CPF inválido."}, {"forma", "Escolha a forma de pagamento."}, {"outro", "Erro novo."}}
	if got := compra.errosEmOrdem(); !reflect.DeepEqual(got, want) {
		t.Errorf("compra: %v", got)
	}

	// Pacote de 3 com o 1º titular já conhecido: os campos digitados são os
	// ingressos 2 e 3.
	titulares := telaTitulares{
		Form:  aprovacao.Formulario{Quantidade: 3, PrimeiroTitular: &aprovacao.Titular{Nome: "Ana", CPF: "52998224725"}},
		Erros: aprovacao.Erros{"cpf.1": "CPF repetido neste formulário.", "nome.0": "Informe o nome."},
	}
	want = []itemDeErro{{"nome.0", "Ingresso 2: Informe o nome."}, {"cpf.1", "Ingresso 3: CPF repetido neste formulário."}}
	if got := titulares.errosEmOrdem(); !reflect.DeepEqual(got, want) {
		t.Errorf("titulares: %v", got)
	}
}

func TestLigar(t *testing.T) {
	erros := map[string]string{"email": "E-mail inválido."}
	if got := ligar("email", "ajuda-email", erros); got["aria-describedby"] != "ajuda-email erro-email" || got["aria-invalid"] != "true" || got["id"] != "campo-email" {
		t.Errorf("com erro: %v", got)
	}
	if got := ligar("nome.2", "", erros); len(got) != 1 || got["id"] != "campo-nome-2" {
		t.Errorf("sem erro: %v", got)
	}
}
