package sincronizacao

import (
	"fmt"
	"math"
	"math/big"
	"net/mail"
	"slices"
	"strconv"
	"strings"

	"github.com/guilo23/cobranca-api/internal/cpf"
	"github.com/guilo23/cobranca-api/internal/dinheiro"
	"github.com/guilo23/cobranca-api/internal/planilha"
)

var colunasObrigatorias = []string{"id", "nome", "cpf", "email", "telefone",
	"quantidade", "valor_total", "metodo", "parcelas", "dia_pagamento"}

const minimoPorParcela = 100 // centavos; confirmar no sandbox na Fase 4

// linha é uma linha da planilha com os textos já normalizados.
type linha struct {
	numero int // número na planilha, começando em 1
	campos map[string]string
}

func (l linha) id() string { return l.campos["id"] }

// assinatura representa o conteúdo; muda somente se algo relevante mudar.
func (l linha) assinatura() string {
	partes := make([]string, len(colunasObrigatorias))
	for i, c := range colunasObrigatorias {
		partes[i] = strconv.Quote(l.campos[c])
	}
	return strings.Join(partes, "|")
}

// lerLinhas localiza as colunas pelo cabeçalho e descarta linhas vazias.
func lerLinhas(celulas [][]planilha.Celula) ([]linha, error) {
	if len(celulas) == 0 {
		return nil, planilha.Erro("A planilha está vazia, sem cabeçalho.")
	}
	posicao := map[string]int{}
	for i, c := range celulas[0] {
		nome := strings.ToLower(strings.TrimSpace(c.Texto))
		if _, ja := posicao[nome]; ja && slices.Contains(colunasObrigatorias, nome) {
			return nil, planilha.Erro("Coluna repetida no cabeçalho: " + nome + ".")
		}
		posicao[nome] = i
	}
	var faltando []string
	for _, c := range colunasObrigatorias {
		if _, ok := posicao[c]; !ok {
			faltando = append(faltando, c)
		}
	}
	if len(faltando) > 0 {
		return nil, planilha.Erro("Colunas ausentes no cabeçalho: " + strings.Join(faltando, ", ") + ".")
	}

	var linhas []linha
	for i, celulasDaLinha := range celulas[1:] {
		l := linha{numero: i + 2, campos: map[string]string{}}
		vazia := true
		for _, coluna := range colunasObrigatorias {
			var c planilha.Celula
			if p := posicao[coluna]; p < len(celulasDaLinha) {
				c = celulasDaLinha[p]
			}
			c.Texto = strings.TrimSpace(c.Texto)
			if c.Texto != "" {
				vazia = false
			}
			l.campos[coluna] = normalizar(coluna, c)
		}
		if vazia {
			continue
		}
		// Campos ignorados não podem contar como alteração.
		switch {
		case l.campos["metodo"] == "cartao":
			l.campos["parcelas"], l.campos["dia_pagamento"] = "", ""
		case l.campos["metodo"] == "pix":
			if l.campos["parcelas"] == "" {
				l.campos["parcelas"] = "1"
			}
			if l.campos["parcelas"] == "1" {
				l.campos["dia_pagamento"] = ""
			}
		}
		linhas = append(linhas, l)
	}
	return linhas, nil
}

func normalizar(coluna string, c planilha.Celula) string {
	s := c.Texto
	switch coluna {
	case "cpf":
		s = cpf.Limpar(s)
		// Uma célula numérica perde os zeros à esquerda.
		if c.Numero && len(s) < 11 {
			s = strings.Repeat("0", 11-len(s)) + s
		}
	case "metodo":
		s = strings.ToLower(s)
		if s == "cartão" {
			s = "cartao"
		}
	case "valor_total":
		if centavos, ok := centavosDaCelula(c); ok {
			return dinheiro.Texto(centavos)
		}
	}
	return s
}

// centavosDaCelula converte o valor sem usar float. Células numéricas podem
// trazer ruído de fórmula (99.99000000000001), arredondado ao centavo.
func centavosDaCelula(c planilha.Celula) (int64, bool) {
	if !c.Numero {
		n, err := dinheiro.Interpretar(c.Texto)
		return n, err == nil
	}
	r, ok := new(big.Rat).SetString(c.Texto)
	if !ok || r.Sign() < 0 {
		return 0, false
	}
	r.Mul(r, big.NewRat(100, 1))
	arredondado := new(big.Int).Div(
		new(big.Int).Add(new(big.Int).Lsh(r.Num(), 1), r.Denom()),
		new(big.Int).Lsh(r.Denom(), 1))
	diferenca := new(big.Rat).Sub(r, new(big.Rat).SetInt(arredondado))
	if !arredondado.IsInt64() || diferenca.Abs(diferenca).Cmp(big.NewRat(1, 10000)) > 0 {
		return 0, false
	}
	return arredondado.Int64(), true
}

// dados é uma linha válida em si mesma; as regras do evento vêm depois.
type dados struct {
	nome, cpf, email, telefone, metodo string
	quantidade                         int
	valorTotal                         int64
	parcelas, diaPagamento             *int
}

func (l linha) interpretar() (dados, []string) {
	var erros []string
	d := dados{
		nome: l.campos["nome"], cpf: l.campos["cpf"], email: l.campos["email"],
		telefone: l.campos["telefone"], metodo: l.campos["metodo"],
	}
	erro := func(msg string) { erros = append(erros, msg) }

	if l.id() == "" {
		erro("id vazio")
	}
	if d.nome == "" {
		erro("nome vazio")
	}
	if !cpf.Valido(d.cpf) {
		erro("CPF inválido")
	}
	if a, err := mail.ParseAddress(d.email); err != nil || a.Address != d.email {
		erro("e-mail inválido ou vazio")
	}
	if d.telefone == "" {
		erro("telefone vazio")
	}

	inteiro := func(campo string, minimo, maximo int) *int {
		n, err := strconv.Atoi(l.campos[campo])
		if err != nil || n < minimo || n > maximo {
			erro(fmt.Sprintf("%s deve ser um número de %d a %d", campo, minimo, maximo))
			return nil
		}
		return &n
	}
	if q, err := strconv.ParseInt(l.campos["quantidade"], 10, 32); err != nil || q < 1 {
		erro("quantidade deve ser um número a partir de 1")
	} else {
		d.quantidade = int(q)
	}
	if v, err := dinheiro.Interpretar(l.campos["valor_total"]); err != nil {
		erro("valor_total inválido")
	} else {
		d.valorTotal = v
	}
	switch d.metodo {
	case "pix":
		d.parcelas = inteiro("parcelas", 1, 12)
		if d.parcelas != nil && *d.parcelas >= 2 {
			d.diaPagamento = inteiro("dia_pagamento", 1, 31)
		}
	case "cartao":
	default:
		erro("metodo deve ser pix ou cartao")
	}
	return d, erros
}

// conferirValor valida o total contra o preço e o mínimo por parcela do Pix.
func (d dados) conferirValor(preco int64) []string {
	if int64(d.quantidade) > math.MaxInt64/preco {
		return []string{"quantidade grande demais"}
	}
	total := preco * int64(d.quantidade)
	if d.valorTotal != total {
		return []string{fmt.Sprintf("valor_total deveria ser %s (%d × %s)",
			dinheiro.Reais(total), d.quantidade, dinheiro.Reais(preco))}
	}
	if d.parcelas != nil && total/int64(*d.parcelas) < minimoPorParcela {
		return []string{"parcela abaixo do mínimo de R$ 1,00"}
	}
	return nil
}
