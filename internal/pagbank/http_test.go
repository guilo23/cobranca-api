package pagbank

import "testing"

func TestMotivoDaRecusa(t *testing.T) {
	for corpo, want := range map[string]string{
		`{"error_messages":[{"code":"40002","description":"buyer email must not be equals to merchant email","parameter_name":"customer.email"}]}`: ": o e-mail do comprador não pode ser o mesmo da conta PagBank",
		`{"error_messages":[{"code":"40002","description":"invalid tax_id.","parameter_name":"customer.tax_id"},{"code":"40001","description":"required"}]}`: ": customer.tax_id: invalid tax_id; required",
		`{"error_messages":[{"code":"40002"}]}`: "",
		`<html>erro</html>`: "",
	} {
		if got := motivoDaRecusa([]byte(corpo)); got != want {
			t.Errorf("%s: %q", corpo, got)
		}
	}
}
