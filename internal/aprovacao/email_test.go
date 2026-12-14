package aprovacao_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
)

const novoEmail = "certo@exemplo.com"

func (a *ambiente) texto(sql string, args ...any) (s string) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), sql, args...).Scan(&s); err != nil {
		a.t.Fatal(err)
	}
	return s
}

// corrigir troca o e-mail e devolve quantos e-mails entraram na fila.
func (a *ambiente) corrigir(vendaID int64) int {
	a.t.Helper()
	n, err := a.svc.CorrigirEmail(context.Background(), vendaID, " "+novoEmail+" ")
	if err != nil {
		a.t.Fatal(err)
	}
	return n
}

func TestCorrigirEmailTrocaOFormulario(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "2"})
	v := a.venda(ev, "1")
	antigo := a.aprovar(v)
	a.corrigir(v)
	if _, err := a.svc.AbrirFormulario(ctx, antigo); !errors.Is(err, aprovacao.ErrLinkInvalido) {
		t.Fatalf("link antigo: %v", err)
	}
	a.entregar()
	if got := a.texto("SELECT string_agg(para || ':' || status, ' ' ORDER BY id) FROM emails"); got != "p@exemplo.com:enviado "+novoEmail+":enviado" {
		t.Fatalf("e-mails = %s", got)
	}
	if got := a.texto("SELECT v.email || ' ' || c.email FROM vendas v JOIN clientes c ON c.id = v.cliente_id"); got != novoEmail+" "+novoEmail {
		t.Fatalf("gravado = %s", got)
	}
}

// Com o 1º pagamento feito: troca o link das parcelas abertas e os QRs não
// usados, também nas vendas de extras do pacote, e não mexe no resto.
func TestCorrigirEmailTrocaLinksEIngressos(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "2"}, [3]string{"outro", cpfD, "1"})
	outroEvento := a.evento("B", [3]string{"1", cpfA, "1"})
	pacote, alheia := a.venda(ev, "1"), a.venda(ev, "outro")
	if _, err := a.pool.Exec(ctx, "UPDATE vendas SET parcelas = 2, dia_pagamento = 10 WHERE id = $1", pacote); err != nil {
		t.Fatal(err)
	}
	pb := falso.Novo()
	cobrancas := cobranca.Novo(a.pool, pb, func() time.Time { return a.agora }, "")
	pagar := func(vendaID int64, ts []aprovacao.Titular) string {
		t.Helper()
		link, err := a.svc.EnviarTitulares(ctx, a.aprovar(vendaID), ts)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cobrancas.Pagar(ctx, link); err != nil {
			t.Fatal(err)
		}
		ps := pb.Pedidos()
		if err := cobrancas.Conciliar(ctx, pb.Pagar(ps[len(ps)-1].ID, a.agora)); err != nil {
			t.Fatal(err)
		}
		return link
	}
	pagar(pacote, titulares("Bruno", cpfB))
	pagar(alheia, nil)
	// Extras do pacote, à espera de pagamento; e outra venda de extras encerrada.
	extras := func(status string) (id int64) {
		t.Helper()
		if err := a.pool.QueryRow(ctx, `INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo,
			venda_pacote_id, preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos, quantidade_extras,
			valor_total_centavos, metodo, parcelas, status, motivo_rejeicao)
			SELECT evento_id, cliente_id, nome, email, telefone, 1, 'extras', id, 0, 0, 10000, 1, 10000, 'pix', 1, $2,
				CASE WHEN $2 = 'rejeitada' THEN 'x' END
			FROM vendas WHERE id = $1 RETURNING id`, pacote, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	dosExtras, rejeitada := extras("pendente"), extras("rejeitada")
	linkDosExtras, err := a.svc.EnviarTitulares(ctx, a.aprovar(dosExtras), titulares("Caio", cpfC))
	if err != nil {
		t.Fatal(err)
	}
	// Chega perto do vencimento da 2ª parcela, que ganha link. Um já entrou.
	a.agora = time.Date(2030, 2, 5, 12, 0, 0, 0, a.agora.Location())
	if err := cobrancas.ProcessarParcelas(ctx); err != nil {
		t.Fatal(err)
	}
	a.entregar()
	if _, err := a.pool.Exec(ctx, `WITH u AS (INSERT INTO usuarios (email, nome, senha_hash, papel)
			VALUES ('p@x.com', 'P', 'x', 'portaria') RETURNING id)
		UPDATE ingressos SET usado_em = now(), usado_via = 'qr', usado_por = u.id FROM u
		WHERE ingressos.id = (SELECT min(id) FROM ingressos WHERE venda_id = $1)`, pacote); err != nil {
		t.Fatal(err)
	}
	ingressos := func(id int64) string {
		return a.texto(`SELECT count(*) FILTER (WHERE invalidado_em IS NULL) || ':' ||
			count(*) FILTER (WHERE invalidado_em IS NOT NULL) FROM ingressos WHERE venda_id = $1`, id)
	}
	linkDa2a := a.texto(`SELECT encode(p.link_token_hash, 'hex') FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE c.venda_id = $1 AND p.numero = 2`, pacote)
	antes := a.texto("SELECT max(id)::text FROM emails")

	if n := a.corrigir(dosExtras); n != 3 { // a partir dos extras, alcança o pacote
		t.Errorf("e-mails na fila = %d", n)
	}

	if ingressos(pacote) != "2:1" || ingressos(alheia) != "1:0" {
		t.Errorf("ingressos válidos:trocados = %s, da outra venda %s", ingressos(pacote), ingressos(alheia))
	}
	if got := a.texto(`SELECT encode(p.link_token_hash, 'hex') FROM parcelas p JOIN cobrancas c ON c.id = p.cobranca_id
		WHERE c.venda_id = $1 AND p.numero = 2`, pacote); got == linkDa2a {
		t.Error("o link da 2ª parcela não mudou")
	}
	if _, err := cobrancas.Pagar(ctx, linkDosExtras); !errors.Is(err, cobranca.ErrLinkInvalido) {
		t.Errorf("link antigo dos extras: %v", err)
	}
	if got := a.texto(`SELECT string_agg(venda_id || ':' || tipo, ' ' ORDER BY venda_id, tipo) FROM emails
		WHERE id > $1::bigint AND para = $2 AND status = 'pendente'`, antes, novoEmail); got !=
		fmt.Sprintf("%d:ingresso %d:pagamento %d:pagamento", pacote, pacote, dosExtras) {
		t.Errorf("e-mails novos = %s", got)
	}
	for id, quer := range map[int64]string{pacote: novoEmail, dosExtras: novoEmail, rejeitada: "p@exemplo.com",
		alheia: "p@exemplo.com", a.venda(outroEvento, "1"): "p@exemplo.com"} {
		if got := a.texto("SELECT email FROM vendas WHERE id = $1", id); got != quer {
			t.Errorf("e-mail da venda %d = %s; quer %s", id, got, quer)
		}
	}
}

func TestCorrigirEmailRecusado(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	ev := a.evento("A", [3]string{"1", cpfA, "1"})
	v := a.venda(ev, "1")
	for _, invalido := range []string{"", "sem-arroba", "Ana <a@x.com>", "p@exemplo.com"} {
		_, err := a.svc.CorrigirEmail(ctx, v, invalido)
		recusa(t, err)
	}
	if _, err := a.svc.CorrigirEmail(ctx, 999, novoEmail); !errors.Is(err, aprovacao.ErrNaoEncontrada) {
		t.Fatalf("inexistente: %v", err)
	}
	// Pendente: só corrige; nada a reenviar.
	if n := a.corrigir(v); n != 0 {
		t.Fatalf("e-mails na fila = %d", n)
	}
	if got := a.texto("SELECT count(*)::text FROM emails"); got != "0" || a.status(v) != "pendente" {
		t.Fatalf("e-mails = %s, status = %s", got, a.status(v))
	}
	if err := a.svc.Rejeitar(ctx, v, "x"); err != nil {
		t.Fatal(err)
	}
	_, err := a.svc.CorrigirEmail(ctx, v, "outro@exemplo.com")
	recusa(t, err)
}

// Venda paga com o ingresso já usado: o endereço muda, e nada é enviado.
func TestCorrigirEmailSemNadaAReenviar(t *testing.T) {
	ctx := context.Background()
	a := montar(t)
	v := a.venda(a.evento("A", [3]string{"1", cpfA, "1"}), "1")
	link, err := a.svc.EnviarTitulares(ctx, a.aprovar(v), nil)
	if err != nil {
		t.Fatal(err)
	}
	pb := falso.Novo()
	cobrancas := cobranca.Novo(a.pool, pb, func() time.Time { return a.agora }, "")
	if _, err := cobrancas.Pagar(ctx, link); err != nil {
		t.Fatal(err)
	}
	if err := cobrancas.Conciliar(ctx, pb.Pagar(pb.Pedidos()[0].ID, a.agora)); err != nil {
		t.Fatal(err)
	}
	a.entregar()
	if _, err := a.pool.Exec(ctx, `WITH u AS (INSERT INTO usuarios (email, nome, senha_hash, papel)
			VALUES ('p@x.com', 'P', 'x', 'portaria') RETURNING id)
		UPDATE ingressos SET usado_em = now(), usado_via = 'qr', usado_por = u.id FROM u`); err != nil {
		t.Fatal(err)
	}
	if n := a.corrigir(v); n != 0 {
		t.Errorf("e-mails na fila = %d", n)
	}
	if got := a.texto(`SELECT v.email || ' ' || (i.invalidado_em IS NULL) FROM vendas v
		JOIN ingressos i ON i.venda_id = v.id`); got != novoEmail+" true" {
		t.Errorf("venda = %s", got)
	}
}
