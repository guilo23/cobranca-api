package pdf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/evento"
)

func TestMontarLista(t *testing.T) {
	data := time.Date(2030, 6, 10, 20, 0, 0, 0, evento.Fuso)
	l := Lista{Evento: "Formatura São João", Local: "Salão Nobre", Data: &data, GeradaEm: data.Add(-5 * time.Hour)}
	for i := range 80 {
		l.Linhas = append(l.Linhas, LinhaDaLista{Nome: fmt.Sprintf("Titular %02d", i+1), CPF: "***.982.247-**"})
	}
	l.Linhas[0].Obs = "Entrada bloqueada"
	l.Linhas[1].Nome = strings.Repeat("Conceição ", 20)
	arquivo, err := MontarLista(l)
	if err != nil {
		t.Fatal(err)
	}
	caminho := filepath.Join(t.TempDir(), "lista.pdf")
	if err := os.WriteFile(caminho, arquivo, 0o600); err != nil {
		t.Fatal(err)
	}
	texto := rodar(t, "pdftotext", "-layout", caminho, "-")
	for _, quer := range []string{"Lista da portaria: Formatura São João", "10/06/2030 às 20:00 · Salão Nobre",
		"80 ingressos. Gerada em 10/06/2030 às 15:00", "Entrada bloqueada", "Titular 80", "Página 3 de 3"} {
		if !strings.Contains(texto, quer) {
			t.Errorf("sem %q", quer)
		}
	}
	if !strings.Contains(texto, "...") || strings.Count(texto, "Titular ") < 79 {
		t.Error("nome longo sem corte ou titulares faltando")
	}
	// Evento em rascunho e sem ingressos também gera.
	if _, err := MontarLista(Lista{Evento: "Vazio"}); err != nil {
		t.Fatal(err)
	}
}
