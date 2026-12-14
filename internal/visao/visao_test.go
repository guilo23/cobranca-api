package visao_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/testebanco"
	"github.com/guilo23/cobranca-api/internal/visao"
)

var agora = time.Date(2030, 5, 20, 10, 0, 0, 0, evento.Fuso)

type ambiente struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *visao.Servico
	n    int
}

func montar(t *testing.T) *ambiente {
	t.Helper()
	pool := testebanco.Migrado(t)
	return &ambiente{t: t, pool: pool, svc: visao.Novo(pool)}
}

func (a *ambiente) id(sql string, args ...any) (id int64) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), sql+" RETURNING id", args...).Scan(&id); err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *ambiente) exec(sql string, args ...any) {
	a.t.Helper()
	if _, err := a.pool.Exec(context.Background(), sql, args...); err != nil {
		a.t.Fatal(err)
	}
}

func (a *ambiente) evento(nome string, data time.Time, status string) int64 {
	a.t.Helper()
	return a.id(`INSERT INTO eventos (nome, data, local, preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos,
		capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status)
		VALUES ($1, $2, 'Salão', 10000, 1, 10000, 50, 10, '2020-01-01', '2020-02-01', $3)`, nome, data, status)
}

// venda cria uma venda de n ingressos de R$ 100,00 em n parcelas iguais, que
// vencem nas datas dadas (vazia: sem vencimento).
func (a *ambiente) venda(eventoID int64, status string, vencimentos ...string) (id int64, parcelas []int64) {
	a.t.Helper()
	a.n++
	n := max(len(vencimentos), 1)
	cliente := a.id("INSERT INTO clientes (cpf, nome, email, telefone) VALUES ($1, $2, 'ana@exemplo.com', '1199')",
		fmt.Sprintf("%011d", a.n), fmt.Sprintf("Ana %d", a.n))
	var dia *int
	if n > 1 {
		d := 10
		dia = &d
	}
	id = a.id(`INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo, preco_pacote_centavos,
		ingressos_no_pacote, preco_extra_centavos, quantidade_extras, valor_total_centavos, metodo, parcelas, dia_pagamento,
		status, motivo_rejeicao, cancelada_em, motivo_cancelamento)
		VALUES ($1, $2, $3, 'ana@exemplo.com', '1199', $4, 'pacote', 10000, 1, 10000, $4 - 1, $4 * 10000, 'pix', $4, $5, $6,
		CASE WHEN $6 = 'rejeitada' THEN 'x' END, CASE WHEN $6 = 'cancelada' THEN now() END,
		CASE WHEN $6 = 'cancelada' THEN 'x' END)`, eventoID, cliente, fmt.Sprintf("Ana %d", a.n), n, dia, status)
	if len(vencimentos) == 0 {
		return id, nil
	}
	cobranca := a.id("INSERT INTO cobrancas (venda_id, multa_bp, juros_mes_bp, dias_no_mes) VALUES ($1, 200, 100, 30)", id)
	for i, v := range vencimentos {
		parcelas = append(parcelas, a.id(`INSERT INTO parcelas (cobranca_id, numero, valor_centavos, vencimento)
			VALUES ($1, $2, 10000, nullif($3, '')::date)`, cobranca, i+1, v))
	}
	return id, parcelas
}

// pagar registra um pagamento que quita a parcela.
func (a *ambiente) pagar(parcela, valor, juros, devolvido int64) {
	a.t.Helper()
	a.n++
	ref := fmt.Sprintf("ref-%d", a.n)
	pedido := a.id(`INSERT INTO pedidos_pagbank (parcela_id, tipo, reference_id, valor_centavos, valido_ate)
		VALUES ($1, 'pix', $2, 10000, $3)`, parcela, ref, agora)
	a.id(`INSERT INTO pagamentos (parcela_id, pedido_id, transacao_id, valor_centavos, juros_centavos, devolvido_centavos,
		pago_em, quitou) VALUES ($1, $2, $3, $4, $5, $6, $7, true)`, parcela, pedido, ref, valor, juros, devolvido, agora)
	a.exec("UPDATE parcelas SET quitada_em = $2 WHERE id = $1", parcela, agora)
}

func TestResumoDoEvento(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento("Festa", agora.AddDate(0, 1, 0), "publicado")
	vazio := a.evento("Vazio", agora.AddDate(0, 2, 0), "publicado")

	a.venda(ev, "pendente") // 1 ingresso, R$ 100 sem aprovação
	a.venda(ev, "aguardando_titulares")
	a.venda(ev, "aguardando_pagamento", "", "")
	_, p := a.venda(ev, "parcelando", "", "2030-06-10", "2030-07-10")
	a.pagar(p[0], 10000, 0, 0)
	_, p = a.venda(ev, "inadimplente", "", "2030-05-10")
	a.pagar(p[0], 10000, 0, 0)
	_, p = a.venda(ev, "paga", "")
	a.pagar(p[0], 10424, 424, 1000) // juros do cartão e devolução parcial
	_, p = a.venda(ev, "paga", "")
	a.pagar(p[0], 10424, 424, 10424) // devolução total, com os juros: zero, não negativo
	_, p = a.venda(ev, "cancelada", "", "2030-06-10")
	a.pagar(p[0], 10000, 0, 0) // ficou com o negócio
	a.venda(ev, "rejeitada")
	a.venda(ev, "expirada", "")

	r, err := a.svc.ResumirEvento(ctx, ev)
	if err != nil {
		t.Fatal(err)
	}
	if r.Pendentes != 1 || r.Aguardando != 3 || r.Parcelando != 3 || r.Inadimplentes != 2 || r.Pagos != 2 ||
		r.Ocupados() != 11 || r.Livres() != 39 {
		t.Errorf("ocupação = %+v", r)
	}
	// Recebido: 100 + 100 + 90 + 0 + 100. A receber: 100 + 200 + 200 + 100.
	if r.RecebidoCentavos != 39000 || r.AReceberCentavos != 60000 || r.PendenteCentavos != 10000 {
		t.Errorf("valores = %d, %d, %d", r.RecebidoCentavos, r.AReceberCentavos, r.PendenteCentavos)
	}
	if r, err = a.svc.ResumirEvento(ctx, vazio); err != nil || r.Ocupados() != 0 || r.Livres() != 50 || r.RecebidoCentavos != 0 {
		t.Errorf("vazio = %+v, %v", r, err)
	}
	if _, err = a.svc.ResumirEvento(ctx, 999); !errors.Is(err, evento.ErrNaoEncontrado) {
		t.Errorf("inexistente: %v", err)
	}
	// A lista de vendas usa a mesma conta do recebido.
	vendas, err := a.svc.Vendas(ctx, visao.Filtro{EventoID: ev})
	if err != nil {
		t.Fatal(err)
	}
	var pago int64
	for _, v := range vendas {
		pago += v.PagoCentavos
	}
	if pago != 39000 {
		t.Errorf("pago na lista = %d", pago)
	}
}

func TestProximosEventos(t *testing.T) {
	a := montar(t)
	a.evento("Longe", agora.AddDate(0, 3, 0), "publicado")
	a.evento("Ontem à noite", agora.Add(-13*time.Hour), "publicado")
	a.evento("Passado", agora.AddDate(0, 0, -2), "publicado")
	a.evento("Rascunho", agora.AddDate(0, 1, 0), "rascunho")
	a.evento("Perto", agora.AddDate(0, 1, 0), "publicado")
	eventos, err := a.svc.ProximosEventos(context.Background(), agora)
	if err != nil {
		t.Fatal(err)
	}
	var nomes []string
	for _, e := range eventos {
		nomes = append(nomes, e.Nome)
	}
	if got := fmt.Sprint(nomes); got != "[Ontem à noite Perto Longe]" {
		t.Errorf("próximos = %s", got)
	}
}

func TestInadimplentes(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento("Festa", agora.AddDate(0, 1, 0), "publicado")

	// O status ainda não mudou (o agendador roda de hora em hora): já conta.
	umDia, p := a.venda(ev, "parcelando", "", "2030-05-19", "2030-06-10")
	a.pagar(p[0], 10000, 0, 0)
	duas, p := a.venda(ev, "inadimplente", "", "2030-04-20", "2030-05-19")
	a.pagar(p[0], 10000, 0, 0)
	// Vence hoje: não está em atraso. Cancelada e paga com atraso: fora.
	a.venda(ev, "parcelando", "", "2030-05-20")
	a.venda(ev, "cancelada", "", "2030-01-10")
	_, p = a.venda(ev, "paga", "", "2030-04-10")
	a.pagar(p[1], 10300, 0, 0)

	lista, err := a.svc.Inadimplentes(ctx, agora)
	if err != nil {
		t.Fatal(err)
	}
	if len(lista) != 2 || lista[0].VendaID != duas || lista[1].VendaID != umDia {
		t.Fatalf("lista = %+v", lista)
	}
	// 30 dias = 103,00 e 1 dia = 102,04 (casos do roadmap).
	i := lista[0]
	if i.Dias != 30 || i.Parcelas != 2 || i.Numero != 2 || i.DevidoCentavos != 20504 || i.EncargosCentavos() != 504 ||
		i.CancelaEm.Format("2006-01-02") != "2030-07-20" {
		t.Errorf("duas em atraso = %+v", i)
	}
	if i = lista[1]; i.Dias != 1 || i.Parcelas != 1 || i.DevidoCentavos != 10204 || i.EncargosCentavos() != 204 {
		t.Errorf("uma em atraso = %+v", i)
	}

	a.venda(ev, "pendente")
	a.venda(ev, "aguardando_titulares")
	a.venda(ev, "aguardando_pagamento", "")
	a.exec("UPDATE vendas SET entrada_bloqueada_em = now(), bloqueio_motivo = 'x' WHERE status IN ('paga', 'cancelada')")
	pend, err := a.svc.ContarPendencias(ctx, agora)
	if quer := (visao.Pendencias{Aprovacoes: 1, AguardandoTitulares: 1, AguardandoPagamento: 1,
		Inadimplentes: 2, Bloqueadas: 1}); err != nil || pend != quer {
		t.Errorf("pendências = %+v, %v", pend, err)
	}
}

func TestDetalharVenda(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	ev := a.evento("Festa", agora.AddDate(0, 1, 0), "publicado")
	id, p := a.venda(ev, "inadimplente", "", "2030-04-20", "2030-06-10")
	a.pagar(p[0], 10000, 0, 0)
	outra, p2 := a.venda(ev, "paga", "")
	a.pagar(p2[0], 10000, 0, 0)
	a.exec("INSERT INTO alertas (venda_id, mensagem) VALUES ($1, 'desta'), ($2, 'da outra'), (NULL, 'geral')", id, outra)

	d, err := a.svc.Detalhar(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Parcelas) != 3 || len(d.Pagamentos) != 1 || len(d.Alertas) != 1 || d.Alertas[0].Mensagem != "desta" {
		t.Fatalf("detalhe = %+v", d)
	}
	for i, quer := range []struct {
		atraso int
		valor  int64
	}{{0, 10000}, {30, 10300}, {0, 10000}} {
		if got := d.Parcelas[i]; got.Atraso(agora) != quer.atraso || got.ValorDoDia(agora) != quer.valor {
			t.Errorf("parcela %d: %d dias, %d", i+1, got.Atraso(agora), got.ValorDoDia(agora))
		}
	}
	if _, err := a.svc.Detalhar(ctx, 999); !errors.Is(err, visao.ErrNaoEncontrada) {
		t.Errorf("inexistente: %v", err)
	}
}
