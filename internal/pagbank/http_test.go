package pagbank

import "testing"

func TestMotivoDaRecusa(t *testing.T) {
	for corpo, want := range map[string]string{
		`{"error_messages":[{"code":"40002","description":"buyer email must not be equals to merchant email","parameter_name":"customer.email"}]}`:           ": " + MotivoEmailDaConta,
		`{"error_messages":[{"code":"40002","description":"invalid tax_id.","parameter_name":"customer.tax_id"},{"code":"40001","description":"required"}]}`: ": o PagBank não explicou em português (detalhe para o suporte: customer.tax_id: invalid tax_id); o PagBank não explicou em português (detalhe para o suporte: required)",
		`{"error_messages":[{"code":"40002"}]}`: "",
		`<html>erro</html>`:                     "",
	} {
		if got := motivoDaRecusa([]byte(corpo)); got != want {
			t.Errorf("%s: %q", corpo, got)
		}
	}
}
