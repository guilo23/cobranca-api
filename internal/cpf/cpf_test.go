package cpf

import "testing"

func TestValido(t *testing.T) {
	for _, s := range []string{"52998224725", "11144477735", "01234567890"} {
		if !Valido(s) {
			t.Errorf("%s deveria ser válido", s)
		}
	}
	for _, s := range []string{"", "52998224724", "52998224735", "11111111111", "00000000000", "5299822472", "529982247250", "5299822472a"} {
		if Valido(s) {
			t.Errorf("%s deveria ser inválido", s)
		}
	}
	if got := Limpar(" 529.982.247-25 "); got != "52998224725" {
		t.Errorf("Limpar = %q", got)
	}
}

func TestMascarar(t *testing.T) {
	for s, quer := range map[string]string{"52998224725": "***.982.247-**", "": "***.***.***-**", "123": "***.***.***-**"} {
		if got := Mascarar(s); got != quer {
			t.Errorf("Mascarar(%q) = %q", s, got)
		}
	}
}
