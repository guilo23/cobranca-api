package web

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/testebanco"
)

// tentar faz um login do IP dado e devolve o status.
func (a ambiente) tentar(t *testing.T, ip, senha string) int {
	t.Helper()
	resp, corpo := a.pedir(t, "POST", "/login", url.Values{"email": {"admin@exemplo.com"}, "senha": {senha}},
		"X-Forwarded-For", ip)
	if resp.StatusCode == http.StatusTooManyRequests && !strings.Contains(corpo, "Muitas tentativas. Tente mais tarde.") {
		t.Fatal("429 sem a mensagem")
	}
	return resp.StatusCode
}

func TestLimiteDeLogin(t *testing.T) {
	a := montarCom(t, testebanco.Migrado(t), Opcoes{ProxyReverso: true})
	var adiantado atomic.Int64
	a.srv.logins.agora = func() time.Time { return time.Now().Add(time.Duration(adiantado.Load())) }
	const ip, outro = "203.0.113.1", "203.0.113.2"

	// Login certo não conta nem zera os erros.
	for range errosDeLogin + 1 {
		if st := a.tentar(t, ip, "senha-correta"); st != http.StatusSeeOther {
			t.Fatalf("login certo: %d", st)
		}
	}
	for i := range errosDeLogin {
		if st := a.tentar(t, ip, "errada"); st != http.StatusUnauthorized {
			t.Fatalf("erro %d: %d", i+1, st)
		}
		if i == errosDeLogin-2 {
			if st := a.tentar(t, ip, "senha-correta"); st != http.StatusSeeOther {
				t.Fatalf("login certo antes do limite: %d", st)
			}
		}
	}
	// No limite, nem a senha certa entra: senão o bloqueio revelaria o acerto.
	for _, senha := range []string{"errada", "senha-correta"} {
		if st := a.tentar(t, ip, senha); st != http.StatusTooManyRequests {
			t.Fatalf("acima do limite com %q: %d", senha, st)
		}
	}
	if st := a.tentar(t, outro, "senha-correta"); st != http.StatusSeeOther {
		t.Fatalf("outro IP: %d", st)
	}
	adiantado.Store(int64(janelaDoLogin + time.Second))
	if st := a.tentar(t, ip, "senha-correta"); st != http.StatusSeeOther {
		t.Fatalf("depois da janela: %d", st)
	}
}

func TestLoginsSimultaneosNaoPassamDoLimite(t *testing.T) {
	a := montar(t)
	var conferidas atomic.Int64
	var wg sync.WaitGroup
	for range 3 * errosDeLogin {
		wg.Go(func() {
			resp, err := http.PostForm(a.url+"/login", url.Values{"email": {"admin@exemplo.com"}, "senha": {"errada"}})
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
			if resp.StatusCode == http.StatusUnauthorized {
				conferidas.Add(1)
			}
		})
	}
	wg.Wait()
	if n := conferidas.Load(); n != errosDeLogin {
		t.Fatalf("senhas conferidas = %d; quer %d", n, errosDeLogin)
	}
}

func TestSaude(t *testing.T) {
	a := montar(t)
	if resp, corpo := a.pedir(t, "GET", "/saude", nil); resp.StatusCode != http.StatusOK || corpo != "ok\n" {
		t.Fatalf("banco no ar: %d %q", resp.StatusCode, corpo)
	}
	a.pool.Close()
	if resp, corpo := a.pedir(t, "GET", "/saude", nil); resp.StatusCode != http.StatusServiceUnavailable || corpo != "indisponível\n" {
		t.Fatalf("banco fora: %d %q", resp.StatusCode, corpo)
	}
}
