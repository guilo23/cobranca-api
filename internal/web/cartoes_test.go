package web

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestTabelasViramCartoes confere, nos templates, que toda tabela vira cartão
// no celular: cada célula traz o nome de uma coluna da própria tabela (ou
// vazio, nas ações) e os cabeçalhos seguem identificados para leitores de tela.
func TestTabelasViramCartoes(t *testing.T) {
	arquivos, err := filepath.Glob("*.templ")
	if err != nil {
		t.Fatal(err)
	}
	tabela := regexp.MustCompile(`(?s)<table[ >].*?</table>`)
	cabecalho := regexp.MustCompile(`(?s)<th scope="col" role="columnheader"[^>]*>(.*?)</th>`)
	celula := regexp.MustCompile(`<td\b[^>]*>`)
	celulaDeCabecalho := regexp.MustCompile(`<th[ >]`)
	rotulo := regexp.MustCompile(`data-rotulo="([^"]*)"`)
	tag := regexp.MustCompile(`<[^>]+>`)
	total := 0
	for _, f := range arquivos {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, tb := range tabela.FindAllString(string(b), -1) {
			total++
			if !strings.HasPrefix(tb, `<table class="cartoes" role="table">`) {
				t.Errorf("%s: tabela sem cartões: %.60s", f, tb)
				continue
			}
			if len(celulaDeCabecalho.FindAllString(tb, -1)) != len(cabecalho.FindAllString(tb, -1)) {
				t.Errorf("%s: cabeçalho sem scope ou role", f)
			}
			var colunas []string
			for _, m := range cabecalho.FindAllStringSubmatch(tb, -1) {
				nome := strings.TrimSpace(tag.ReplaceAllString(m[1], ""))
				if nome == "" {
					t.Errorf("%s: coluna sem nome, nem para leitores de tela", f)
				}
				colunas = append(colunas, nome)
			}
			for _, td := range celula.FindAllString(tb, -1) {
				r := rotulo.FindStringSubmatch(td)
				switch {
				case r == nil || !strings.Contains(td, `role="cell"`):
					t.Errorf("%s: célula sem rótulo ou role: %s", f, td)
				case r[1] != "" && !slices.Contains(colunas, r[1]):
					t.Errorf("%s: rótulo %q não é coluna da tabela %v", f, r[1], colunas)
				}
			}
		}
	}
	if total < 9 {
		t.Errorf("só %d tabelas encontradas", total)
	}
}
