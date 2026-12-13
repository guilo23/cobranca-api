package pdf

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var exemplo = Dados{
	Evento: "Formatura do 3º ano — Colégio São João", Data: time.Date(2030, 6, 10, 23, 0, 0, 0, time.UTC),
	Local: "Salão Nobre, Rua das Acácias, 120", Titular: "Conceição D'Ávila Magalhães", CPF: "52998224725",
	Token: "K7QF3ZP9WXAB2CDE4GHJ5LMNRS",
}

// rodar chama uma ferramenta do poppler ou do zbar; sem ela, pula (no CI, falha).
func rodar(t *testing.T, nome string, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath(nome); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s não instalado no CI", nome)
		}
		t.Skipf("%s não instalado", nome)
	}
	saida, err := exec.Command(nome, args...).Output()
	if err != nil {
		t.Fatalf("%s: %v", nome, err)
	}
	return string(saida)
}

func TestMontar(t *testing.T) {
	b, err := Montar(exemplo)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte("%PDF-")) || len(b) > 100<<10 {
		t.Fatalf("PDF de %d bytes: %.8q", len(b), b)
	}
	for _, proibido := range []string{"52998224725", "529.982.247-25"} {
		if bytes.Contains(b, []byte(proibido)) {
			t.Fatal("CPF completo no PDF")
		}
	}
	arquivo := filepath.Join(t.TempDir(), "ingresso.pdf")
	if err := os.WriteFile(arquivo, b, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("texto", func(t *testing.T) {
		texto := strings.Join(strings.Fields(rodar(t, "pdftotext", "-layout", arquivo, "-")), " ")
		for _, quer := range []string{"Formatura do 3º ano — Colégio São João", "10/06/2030 às 20:00",
			"Salão Nobre, Rua das Acácias, 120", "Conceição D'Ávila Magalhães", "CPF ***.982.247-**"} {
			if !strings.Contains(texto, quer) {
				t.Errorf("falta %q em %q", quer, texto)
			}
		}
	})
	t.Run("QR só com o token", func(t *testing.T) {
		base := strings.TrimSuffix(arquivo, ".pdf")
		rodar(t, "pdftoppm", "-r", "110", "-png", "-singlefile", arquivo, base)
		if got := strings.TrimSpace(rodar(t, "zbarimg", "-q", "--raw", base+".png")); got != exemplo.Token {
			t.Fatalf("QR = %q", got)
		}
	})
}

func TestMontarComTextosLongos(t *testing.T) {
	d := exemplo
	d.Evento = strings.Repeat("Encerramento ", 40)
	d.Local = strings.Repeat("Avenida ", 60)
	d.Titular = strings.Repeat("M", 200)
	b, err := Montar(d)
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(b, []byte("/Type /Page\n")); n != 1 {
		t.Fatalf("%d páginas", n)
	}
}
