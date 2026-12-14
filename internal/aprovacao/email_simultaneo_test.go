package aprovacao_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
)

const emailAntigo = "p@exemplo.com"

// paraOAntigo conta as mensagens que saíram para o endereço errado.
func (a *ambiente) paraOAntigo() (n int) {
	for _, m := range a.caixa.Enviadas() {
		if m.Para == emailAntigo {
			n++
		}
	}
	return n
}

// envio são os desfechos do e-mail que já saía quando o admin corrigiu o endereço.
var envio = map[string]struct {
	erro     error
	enviados int // quantos chegam ao endereço antigo
}{
	"chega":                 {nil, 1},
	"falha temporariamente": {errors.New("tempo esgotado"), 0},
}

// O formulário antigo está saindo quando o e-mail é corrigido: o envio dele
// não dá prazo ao formulário novo e, se falhar, não é tentado de novo.
func TestCorrigirEmailComFormularioEmEnvio(t *testing.T) {
	ctx := context.Background()
	for nome, c := range envio {
		t.Run(nome, func(t *testing.T) {
			a := montar(t)
			v := a.venda(a.evento("A", [3]string{"1", cpfA, "1"}), "1")
			var novo string
			envios := 0
			a.caixa.Falhar(c.erro)
			a.caixa.Antes = func() {
				switch envios++; envios {
				case 1:
					a.corrigir(v)
				case 2:
					if got := a.texto("SELECT coalesce(formulario_valido_ate::text, '-') FROM vendas"); got != "-" {
						t.Errorf("o formulário novo ganhou prazo antes de sair: %s", got)
					}
					novo = a.texto("SELECT token FROM emails WHERE status = 'enviando'")
					a.agora = a.agora.Add(time.Hour)
				}
			}
			antigo := a.aprovar(v)
			if _, err := a.svc.AbrirFormulario(ctx, antigo); !errors.Is(err, aprovacao.ErrLinkInvalido) {
				t.Errorf("link antigo: %v", err)
			}
			f, err := a.svc.AbrirFormulario(ctx, novo)
			if err != nil || !f.ValidoAte.Equal(inicio.Add(25*time.Hour)) {
				t.Fatalf("formulário novo: válido até %v, %v", f.ValidoAte, err)
			}
			a.agora = a.agora.Add(10 * time.Minute) // passa a espera da nova tentativa
			a.entregar()
			if n := a.paraOAntigo(); n != c.enviados {
				t.Errorf("%d e-mails para o endereço antigo; quer %d", n, c.enviados)
			}
			if got := a.texto("SELECT count(*)::text FROM emails WHERE status IN ('pendente', 'enviando')"); got != "0" {
				t.Errorf("%s e-mails presos na fila", got)
			}
		})
	}
}

// O mesmo com o link de pagamento e com o PDF do ingresso.
func TestCorrigirEmailComLinkOuIngressoEmEnvio(t *testing.T) {
	ctx := context.Background()
	for _, tipo := range []string{"pagamento", "ingresso"} {
		for nome, c := range envio {
			t.Run(tipo+" "+nome, func(t *testing.T) {
				a := montar(t)
				ev := a.evento("A", [3]string{"1", cpfA, "1"})
				v := a.venda(ev, "1")
				pb := falso.Novo()
				cobrancas := cobranca.Novo(a.pool, pb, func() time.Time { return a.agora }, "")
				link, err := a.svc.EnviarTitulares(ctx, a.aprovar(v), nil)
				if err != nil {
					t.Fatal(err)
				}
				antigos := a.paraOAntigo() // o formulário
				qrAntigo := ""
				if tipo == "ingresso" {
					a.entregar()
					antigos = a.paraOAntigo()
					if _, err := cobrancas.Pagar(ctx, link); err != nil {
						t.Fatal(err)
					}
					if err := cobrancas.Conciliar(ctx, pb.Pagar(pb.Pedidos()[0].ID, a.agora)); err != nil {
						t.Fatal(err)
					}
					qrAntigo = a.texto("SELECT token FROM ingressos")
				}
				a.caixa.Falhar(c.erro)
				var uma sync.Once
				a.caixa.Antes = func() { uma.Do(func() { a.corrigir(v) }) }
				a.entregar()
				a.agora = a.agora.Add(10 * time.Minute)
				a.entregar()

				if n := a.paraOAntigo() - antigos; n != c.enviados {
					t.Errorf("%d e-mails para o endereço antigo; quer %d", n, c.enviados)
				}
				enviadas := a.caixa.Enviadas()
				if m := enviadas[len(enviadas)-1]; m.Para != novoEmail {
					t.Errorf("o último e-mail foi para %s", m.Para)
				}
				if tipo == "pagamento" {
					if _, err := cobrancas.Pagar(ctx, link); !errors.Is(err, cobranca.ErrLinkInvalido) {
						t.Errorf("link antigo: %v", err)
					}
					return
				}
				portaria := ingresso.Novo(a.pool, func() time.Time { return a.agora })
				qrNovo := a.texto("SELECT token FROM ingressos WHERE invalidado_em IS NULL")
				for qr, quer := range map[string]ingresso.Situacao{qrAntigo: ingresso.Invalido, qrNovo: ingresso.Liberado} {
					if e, err := portaria.ConsultarQR(ctx, ev, qr); err != nil || e.Situacao != quer {
						t.Errorf("portaria = %s, %v; quer %s", e.Situacao, err, quer)
					}
				}
			})
		}
	}
}

// O pagamento é conciliado enquanto o admin corrige o e-mail e a fila envia:
// sem deadlock, e nenhum ingresso válido fica com o endereço antigo.
func TestCorrigirEmailDuranteAConciliacao(t *testing.T) {
	ctx, cancelar := context.WithTimeout(context.Background(), time.Minute)
	defer cancelar()
	a := montar(t)
	pb := falso.Novo()
	cobrancas := cobranca.Novo(a.pool, pb, func() time.Time { return a.agora }, "")
	type rodada struct {
		venda int64
		pago  pagbank.Pedido
	}
	var rodadas []rodada
	for i := range 10 {
		v := a.venda(a.evento(strconv.Itoa(i), [3]string{"1", cpfA, "2"}), "1")
		link, err := a.svc.EnviarTitulares(ctx, a.aprovar(v), titulares("Bruno", cpfB))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cobrancas.Pagar(ctx, link); err != nil {
			t.Fatal(err)
		}
		ps := pb.Pedidos()
		rodadas = append(rodadas, rodada{v, pb.Pagar(ps[len(ps)-1].ID, a.agora)})
	}
	for _, r := range rodadas {
		largada := make(chan struct{})
		var wg sync.WaitGroup
		for nome, f := range map[string]func() error{
			"corrigir":  func() error { _, err := a.svc.CorrigirEmail(ctx, r.venda, novoEmail); return err },
			"conciliar": func() error { return cobrancas.Conciliar(ctx, r.pago) },
			"fila":      func() error { return a.fila.Processar(ctx) },
		} {
			wg.Go(func() {
				<-largada
				if err := f(); err != nil {
					t.Errorf("%s: %v", nome, err)
				}
			})
		}
		close(largada)
		wg.Wait()
	}
	a.entregar()
	for _, r := range rodadas {
		got := a.texto(`SELECT v.status || ' ' || v.email || ' ' ||
				(SELECT count(*) FROM ingressos WHERE venda_id = v.id AND invalidado_em IS NULL) || ' ' ||
				(SELECT count(*) FROM ingressos i JOIN emails m ON m.ingresso_id = i.id
					WHERE i.venda_id = v.id AND i.invalidado_em IS NULL AND m.para <> v.email) || ' ' ||
				(SELECT count(*) FROM ingressos i JOIN emails m ON m.ingresso_id = i.id
					WHERE i.venda_id = v.id AND i.invalidado_em IS NULL AND m.para = v.email AND m.status = 'enviado')
			FROM vendas v WHERE v.id = $1`, r.venda)
		if quer := fmt.Sprintf("paga %s 2 0 2", novoEmail); got != quer {
			t.Errorf("venda %d = %q; quer %q", r.venda, got, quer)
		}
	}
}

// A venda é cancelada com o link de pagamento saindo: se o envio falha, ele
// não é tentado de novo; só sai o aviso de cancelamento.
func TestCancelarComLinkEmEnvio(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	v := a.venda(a.evento("A", [3]string{"1", cpfA, "1"}), "1")
	if _, err := a.svc.EnviarTitulares(ctx, a.aprovar(v), nil); err != nil {
		t.Fatal(err)
	}
	cobrancas := cobranca.Novo(a.pool, falso.Novo(), func() time.Time { return a.agora }, "")
	a.caixa.Falhar(errors.New("tempo esgotado"))
	var uma sync.Once
	a.caixa.Antes = func() {
		uma.Do(func() {
			if err := cobrancas.Cancelar(ctx, v, "Desistiu"); err != nil {
				t.Error(err)
			}
		})
	}
	a.entregar()
	a.agora = a.agora.Add(10 * time.Minute)
	a.entregar()
	if got := a.texto("SELECT string_agg(tipo || ':' || status, ' ' ORDER BY id) FROM emails"); got !=
		"formulario:enviado pagamento:cancelado cancelamento:enviado" {
		t.Fatalf("e-mails = %s", got)
	}
}
