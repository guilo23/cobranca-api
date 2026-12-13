// Package cpf normaliza e valida CPFs.
package cpf

import "strings"

// Limpar remove a pontuação usual.
func Limpar(s string) string {
	return strings.NewReplacer(".", "", "-", "", " ", "").Replace(strings.TrimSpace(s))
}

// Valido confere o tamanho e os dígitos verificadores de um CPF já limpo.
func Valido(s string) bool {
	if len(s) != 11 || strings.Count(s, s[:1]) == 11 {
		return false
	}
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return false
		}
	}
	for _, n := range []int{9, 10} {
		soma := 0
		for i := range n {
			soma += int(s[i]-'0') * (n + 1 - i)
		}
		if (soma*10)%11%10 != int(s[n]-'0') {
			return false
		}
	}
	return true
}

// Mascarar mostra só os dígitos do meio de um CPF já limpo: ***.456.789-**.
func Mascarar(s string) string {
	if len(s) != 11 {
		return "***.***.***-**"
	}
	return "***." + s[3:6] + "." + s[6:9] + "-**"
}
