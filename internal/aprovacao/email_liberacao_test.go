package aprovacao_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/compra"
)

// Corrigir o e-mail troca também o link da liberação dos extras ainda não
// usado, mas não o que o admin gerou e enviou à mão, nem ressuscita o usado.
func TestCorrigirEmailTrocaOLinkDaLiberacao(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "1"}, [3]string{"2", cpfB, "1"})
	pacote, usou := a.venda(ev, "1"), a.venda(ev, "2")
	if _, err := a.pool.Exec(ctx, "UPDATE vendas SET status = 'paga'"); err != nil {
		t.Fatal(err)
	}
	compras := compra.Novo(a.pool, func() time.Time { return a.agora })
	manual, err := compras.GerarLinkDeExtras(ctx, pacote, false)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := compras.LiberarExtras(ctx, ev); err != nil || n != 2 {
		t.Fatalf("liberar = %d, %v", n, err)
	}
	link := func(vendaID int64) string {
		return a.texto(`SELECT token::text FROM links_de_compra WHERE venda_pacote_id = $1 AND ate_fim_das_vendas
			ORDER BY id DESC LIMIT 1`, vendaID)
	}
	antigo := link(pacote)
	if _, err := compras.Comprar(ctx, link(usou), compra.Formulario{Extras: "1", Forma: compra.PixAVista}); err != nil {
		t.Fatal(err)
	}
	a.entregar()
	if n := a.corrigir(pacote); n != 1 {
		t.Fatalf("na fila = %d", n)
	}
	if n := a.corrigir(usou); n != 0 {
		t.Fatalf("na fila de quem já usou = %d", n)
	}
	if _, err := compras.Abrir(ctx, antigo); !errors.Is(err, compra.ErrLinkInvalido) {
		t.Fatalf("link antigo: %v", err)
	}
	for _, tk := range []string{link(pacote), manual.Token} {
		if _, err := compras.Abrir(ctx, tk); err != nil {
			t.Fatalf("link que deveria valer: %v", err)
		}
	}
	a.entregar()
	ms := a.caixa.Enviadas()
	if m := ms[len(ms)-1]; m.Para != novoEmail || !strings.Contains(m.Texto, "/comprar/"+link(pacote)) {
		t.Fatalf("mensagem = %+v", m)
	}
}
