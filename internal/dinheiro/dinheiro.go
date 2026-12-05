// Package dinheiro converte entre texto em reais e centavos inteiros, sem float.
package dinheiro

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var ErrFormato = errors.New("valor em formato inválido")

// Aceita "1234", "1234,5", "1234,56" e "1.234,56". O ponto só vale como
// separador de milhar, para "10.50" não virar R$ 1.050,00 em silêncio.
var formato = regexp.MustCompile(`^(\d{1,3}(\.\d{3})+|\d+)(,\d{1,2})?$`)

// Interpretar converte um texto em reais para centavos. Não aceita negativos.
func Interpretar(s string) (int64, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "R$"))
	if !formato.MatchString(s) {
		return 0, ErrFormato
	}
	inteiro, fracao, _ := strings.Cut(s, ",")
	fracao = (fracao + "00")[:2]
	n, err := strconv.ParseInt(strings.ReplaceAll(inteiro, ".", "")+fracao, 10, 64)
	if err != nil {
		return 0, ErrFormato
	}
	return n, nil
}

// Texto formata centavos não negativos como "1234,56", para campos de formulário.
func Texto(centavos int64) string {
	return fmt.Sprintf("%d,%02d", centavos/100, centavos%100)
}

// Reais formata centavos não negativos como "R$ 1.234,56".
func Reais(centavos int64) string {
	inteiro := strconv.FormatInt(centavos/100, 10)
	for i := len(inteiro) - 3; i > 0; i -= 3 {
		inteiro = inteiro[:i] + "." + inteiro[i:]
	}
	return fmt.Sprintf("R$ %s,%02d", inteiro, centavos%100)
}
