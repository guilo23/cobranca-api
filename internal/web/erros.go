package web

import (
	"slices"
	"strconv"
	"strings"

	"github.com/a-h/templ"
)

// Erros dos formulários do comprador, ligados aos campos para leitores de
// tela: o campo aponta para a sua mensagem (aria-describedby e aria-invalid) e
// o resumo no topo leva a cada campo com erro.

func idDoCampo(campo string) string { return "campo-" + strings.ReplaceAll(campo, ".", "-") }
func idDoErro(campo string) string  { return "erro-" + strings.ReplaceAll(campo, ".", "-") }

// ligar devolve os atributos do campo: o id e, se houver, o texto de ajuda
// (id de outro elemento) e a mensagem de erro.
func ligar(campo, ajuda string, erros map[string]string) templ.Attributes {
	a := templ.Attributes{"id": idDoCampo(campo)}
	var descricao []string
	if ajuda != "" {
		descricao = append(descricao, ajuda)
	}
	if erros[campo] != "" {
		a["aria-invalid"] = "true"
		descricao = append(descricao, idDoErro(campo))
	}
	if len(descricao) > 0 {
		a["aria-describedby"] = strings.Join(descricao, " ")
	}
	return a
}

// descrito liga um grupo (fieldset) à mensagem de erro, se houver.
func descrito(campo string, erros map[string]string) templ.Attributes {
	if erros[campo] == "" {
		return nil
	}
	return templ.Attributes{"aria-describedby": idDoErro(campo)}
}

type itemDeErro struct{ Campo, Texto string }

// emOrdem lista os erros na ordem dos campos na tela; os que não estiverem na
// lista vêm no fim, para nenhum ficar de fora. "geral" fica de fora: ele não
// é de um campo.
func emOrdem(erros map[string]string, campos []string, rotulo func(campo string) string) []itemDeErro {
	var itens []itemDeErro
	vistos := map[string]bool{"geral": true}
	add := func(c string) {
		if vistos[c] || erros[c] == "" {
			return
		}
		vistos[c] = true
		itens = append(itens, itemDeErro{c, rotulo(c) + erros[c]})
	}
	for _, c := range campos {
		add(c)
	}
	resto := make([]string, 0, len(erros))
	for c := range erros {
		resto = append(resto, c)
	}
	slices.Sort(resto)
	for _, c := range resto {
		add(c)
	}
	return itens
}

var camposDaCompra = []string{"nome", "cpf", "email", "telefone", "extras", "forma", "parcelas", "dia_pagamento"}

func (t telaDeCompra) errosEmOrdem() []itemDeErro {
	return emOrdem(t.Erros, camposDaCompra, func(string) string { return "" })
}

// errosEmOrdem dos titulares diz de qual ingresso é cada erro.
func (t telaTitulares) errosEmOrdem() []itemDeErro {
	n := t.Form.ADigitar()
	primeiro := t.Form.Quantidade - n + 1
	campos := make([]string, 0, 2*n)
	for i := range n {
		campos = append(campos, "nome."+strconv.Itoa(i), "cpf."+strconv.Itoa(i))
	}
	return emOrdem(t.Erros, campos, func(c string) string {
		_, i, _ := strings.Cut(c, ".")
		k, err := strconv.Atoi(i)
		if err != nil {
			return ""
		}
		return "Ingresso " + strconv.Itoa(primeiro+k) + ": "
	})
}

// rotulado é um campo com o nome que aparece na tela, para o resumo dizer
// de qual campo é cada erro.
type rotulado struct{ Campo, Rotulo string }

// errosRotulados lista os erros na ordem dos campos, cada um com o rótulo.
func errosRotulados(erros map[string]string, campos ...rotulado) []itemDeErro {
	nomes := make([]string, len(campos))
	rotulos := map[string]string{}
	for i, c := range campos {
		nomes[i], rotulos[c.Campo] = c.Campo, c.Rotulo
	}
	return emOrdem(erros, nomes, func(c string) string {
		if r := rotulos[c]; r != "" {
			return r + ": "
		}
		return ""
	})
}

var camposDoEvento = []rotulado{{"nome", "Nome"}, {"data", "Data e hora do evento"}, {"local", "Local"},
	{"preco_pacote", "Preço do pacote"}, {"ingressos_no_pacote", "Ingressos no pacote"}, {"preco_extra", "Preço do ingresso extra"},
	{"limite_por_comprador", "Limite de extras por comprador"}, {"capacidade", "Capacidade"},
	{"vendas_inicio", "Início das vendas"}, {"vendas_fim", "Fim das vendas"}}
