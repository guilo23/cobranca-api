package email_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/aprovacao"
	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/email/falso"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/testebanco"
)

var inicio = time.Date(2030, 1, 15, 12, 0, 0, 0, evento.Fuso)

type ambiente struct {
	t       *testing.T
	pool    *pgxpool.Pool
	vendas  *aprovacao.Servico
	caixa   *falso.Enviador
	fila    *email.Fila
	agora   time.Time
	evento  int64
	criadas int // CPFs distintos: um pacote ativo por CPF no evento
}

func montar(t *testing.T) *ambiente {
	t.Helper()
	a := &ambiente{t: t, pool: testebanco.Migrado(t), agora: inicio, caixa: &falso.Enviador{}}
	relogio := func() time.Time { return a.agora }
	a.vendas = aprovacao.Novo(a.pool, relogio)
	a.fila = email.NovaFila(a.pool, a.caixa, "https://ingressos.exemplo", relogio)
	ev := evento.Novo(a.pool, relogio)
	ctx := context.Background()
	id, err := ev.Criar(ctx, evento.Formulario{
		Nome: "Formatura <2030>", Data: "2030-06-10T20:00", Local: "Salão",
		PrecoPacote: "100,00", IngressosNoPacote: "1", PrecoExtra: "100,00",
		Capacidade: "500", LimitePorComprador: "499",
		VendasInicio: "2030-01-01T00:00", VendasFim: "2030-06-01T00:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ev.Publicar(ctx, id); err != nil {
		t.Fatal(err)
	}
	a.evento = id
	return a
}

// cpfDoComprador gera um CPF válido diferente para cada venda (o comprador é
// titular); a base 900000000 não colide com os titulares dos testes.
func cpfDoComprador(n int) string {
	d := []byte(fmt.Sprintf("%09d", 900000000+n))
	for _, tam := range []int{9, 10} {
		soma := 0
		for i := range tam {
			soma += int(d[i]-'0') * (tam + 1 - i)
		}
		dv := soma * 10 % 11 % 10
		d = append(d, byte('0'+dv))
	}
	return string(d)
}

// venda cria uma venda pendente de um pacote de 1 ingresso + 1 extra, Pix em
// 2x de R$ 100,00. O comprador é o 1º titular.
func (a *ambiente) venda(nome, endereco string) int64 {
	a.t.Helper()
	a.criadas++
	var id int64
	err := a.pool.QueryRow(context.Background(), `WITH c AS (
			INSERT INTO clientes (cpf, nome, email, telefone) VALUES ($4, $2, $3, '11999990000')
			ON CONFLICT (cpf) DO UPDATE SET nome = excluded.nome RETURNING id)
		INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo,
			preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos, quantidade_extras,
			valor_total_centavos, metodo, parcelas, dia_pagamento)
		SELECT $1, c.id, $2, $3, '11999990000', 2, 'pacote', 10000, 1, 10000, 1, 20000, 'pix', 2, 10 FROM c
		RETURNING id`, a.evento, nome, endereco, cpfDoComprador(a.criadas)).Scan(&id)
	if err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *ambiente) aprovar(vendaID int64) string {
	a.t.Helper()
	token, err := a.vendas.Aprovar(context.Background(), vendaID)
	if err != nil {
		a.t.Fatal(err)
	}
	return token
}

func (a *ambiente) processar() {
	a.t.Helper()
	if err := a.fila.Processar(context.Background()); err != nil {
		a.t.Fatal(err)
	}
}

// emails conta os e-mails por status.
func (a *ambiente) emails(status string) (n int) {
	a.t.Helper()
	if err := a.pool.QueryRow(context.Background(), "SELECT count(*) FROM emails WHERE status = $1",
		status).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

func (a *ambiente) alertas() []string {
	a.t.Helper()
	linhas, err := a.pool.Query(context.Background(), "SELECT mensagem FROM alertas ORDER BY id")
	if err != nil {
		a.t.Fatal(err)
	}
	defer linhas.Close()
	var ms []string
	for linhas.Next() {
		var m string
		if err := linhas.Scan(&m); err != nil {
			a.t.Fatal(err)
		}
		ms = append(ms, m)
	}
	return ms
}

func TestFormularioValeVinteEQuatroHorasDoEnvio(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	token := a.aprovar(a.venda("Ana <Souza>", "ana@exemplo.com"))

	// Antes do envio, o link não abre.
	if _, err := a.vendas.AbrirFormulario(ctx, token); !errors.Is(err, aprovacao.ErrLinkInvalido) {
		t.Fatalf("antes do envio: %v", err)
	}
	a.agora = inicio.Add(3 * time.Hour)
	a.processar()

	enviadas := a.caixa.Enviadas()
	if len(enviadas) != 1 {
		t.Fatalf("%d e-mails; quer 1", len(enviadas))
	}
	m := enviadas[0]
	link := "https://ingressos.exemplo/formulario/" + token
	if m.Para != "ana@exemplo.com" || m.NomePara != "Ana <Souza>" ||
		m.Assunto != "Informe os titulares dos ingressos: Formatura <2030>" ||
		!strings.Contains(m.Texto, link) || !strings.Contains(m.Texto, "2 ingressos") ||
		!strings.Contains(m.HTML, `href="`+link+`"`) || !strings.Contains(m.HTML, "Ana &lt;Souza&gt;") {
		t.Fatalf("mensagem: %+v", m)
	}

	f, err := a.vendas.AbrirFormulario(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if !f.ValidoAte.Equal(a.agora.Add(24 * time.Hour)) {
		t.Fatalf("válido até %v; quer 24h depois do envio", f.ValidoAte)
	}
	// O token não fica guardado depois do envio.
	var guardados int
	if err := a.pool.QueryRow(ctx, "SELECT count(*) FROM emails WHERE token IS NOT NULL").Scan(&guardados); err != nil {
		t.Fatal(err)
	}
	if guardados != 0 {
		t.Fatalf("%d tokens guardados", guardados)
	}
}

func TestReenvioCancelaOEmailAnteriorNaFila(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	id := a.venda("Ana", "ana@exemplo.com")
	velho := a.aprovar(id)
	novo, err := a.vendas.ReenviarFormulario(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	a.processar()
	enviadas := a.caixa.Enviadas()
	if len(enviadas) != 1 || !strings.Contains(enviadas[0].Texto, novo) || strings.Contains(enviadas[0].Texto, velho) {
		t.Fatalf("enviadas: %+v", enviadas)
	}
	if a.emails("cancelado") != 1 {
		t.Fatal("o e-mail do link velho não foi cancelado")
	}
}

func TestExpirarCancelaOsEmailsDaFila(t *testing.T) {
	a := montar(t)
	id := a.venda("Ana", "ana@exemplo.com")
	a.aprovar(id)
	if err := a.vendas.Expirar(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	a.processar()
	if n := len(a.caixa.Enviadas()); n != 0 {
		t.Fatalf("%d e-mails de venda expirada", n)
	}
}

func TestLinkDePagamentoDepoisDosTitulares(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	id := a.venda("Ana", "ana@exemplo.com")
	formulario := a.aprovar(id)
	a.processar()
	pagar, err := a.vendas.EnviarTitulares(ctx, formulario, []aprovacao.Titular{
		{Nome: "Bia", CPF: "11144477735"}})
	if err != nil {
		t.Fatal(err)
	}
	a.processar()
	enviadas := a.caixa.Enviadas()
	if len(enviadas) != 2 {
		t.Fatalf("%d e-mails; quer 2", len(enviadas))
	}
	m := enviadas[1]
	if m.Assunto != "Parcela 1 de 2: Formatura <2030>" ||
		!strings.Contains(m.Texto, "https://ingressos.exemplo/pagar/"+pagar) ||
		!strings.Contains(m.Texto, "pague a 1ª parcela (de 2), de R$ 100,00, por Pix") {
		t.Fatalf("mensagem: %+v", m)
	}
}

func TestPrioridadeEOrdemDeChegada(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	vA, vB, vC, vD := a.venda("A", "a@exemplo.com"), a.venda("B", "b@exemplo.com"),
		a.venda("C", "c@exemplo.com"), a.venda("D", "d@exemplo.com")
	a.aprovar(vB)
	tokenD := a.aprovar(vD)
	a.processar()
	antes := len(a.caixa.Enviadas())

	// Chegam: formulário de A, reenvio de B, formulário de C, link de pagamento de D.
	a.aprovar(vA)
	if _, err := a.vendas.ReenviarFormulario(ctx, vB); err != nil {
		t.Fatal(err)
	}
	a.aprovar(vC)
	if _, err := a.vendas.EnviarTitulares(ctx, tokenD, []aprovacao.Titular{
		{Nome: "D2", CPF: "11144477735"}}); err != nil {
		t.Fatal(err)
	}
	a.processar()

	var ordem []string
	for _, m := range a.caixa.Enviadas()[antes:] {
		ordem = append(ordem, m.Para[:1])
	}
	if got := strings.Join(ordem, ""); got != "dacb" {
		t.Fatalf("ordem = %s; quer dacb (parcela, formulários por chegada, reenvio)", got)
	}
}

func TestAgendadorRepetidoNaoDuplica(t *testing.T) {
	a := montar(t)
	const n = 30
	for i := range n {
		a.aprovar(a.venda("V", string(rune('a'+i%26))+"@exemplo.com"))
	}
	// Alarga a janela entre pegar e registrar.
	a.caixa.Antes = func() { time.Sleep(time.Millisecond) }
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if err := a.fila.Processar(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := len(a.caixa.Enviadas()); got != n || a.emails("enviado") != n {
		t.Fatalf("%d enviados (%d no banco); quer %d", got, a.emails("enviado"), n)
	}
}

func TestFalhaConfirmadaTentaDeNovoSemDuplicar(t *testing.T) {
	a := montar(t)
	token := a.aprovar(a.venda("Ana", "ana@exemplo.com"))
	a.caixa.Falhar(errors.New("Gmail 503: tente mais tarde"))
	a.processar()
	if len(a.caixa.Enviadas()) != 0 || a.emails("pendente") != 1 {
		t.Fatal("o e-mail não voltou para a fila")
	}
	// Ainda no intervalo de espera: não sai.
	a.processar()
	if len(a.caixa.Enviadas()) != 0 {
		t.Fatal("saiu antes da espera")
	}
	a.agora = a.agora.Add(time.Minute)
	a.processar()
	a.processar()
	enviadas := a.caixa.Enviadas()
	if len(enviadas) != 1 || !strings.Contains(enviadas[0].Texto, token) {
		t.Fatalf("enviadas: %+v", enviadas)
	}
}

func TestEnvioInterrompidoSaiDeNovoComOMesmoLink(t *testing.T) {
	a := montar(t)
	ctx := context.Background()
	token := a.aprovar(a.venda("Ana", "ana@exemplo.com"))
	// O processo caiu durante o envio: o e-mail ficou "enviando".
	if _, err := a.pool.Exec(ctx, `UPDATE emails SET status = 'enviando', enviando_desde = $1,
		tentativas = 1`, a.agora); err != nil {
		t.Fatal(err)
	}
	a.processar()
	if len(a.caixa.Enviadas()) != 0 {
		t.Fatal("pegou um e-mail ainda em envio")
	}
	a.agora = a.agora.Add(6 * time.Minute)
	a.processar()
	enviadas := a.caixa.Enviadas()
	if len(enviadas) != 1 || !strings.Contains(enviadas[0].Texto, token) {
		t.Fatalf("enviadas: %+v", enviadas)
	}
}

func TestCotaMantemNaFilaEPausa(t *testing.T) {
	a := montar(t)
	a.aprovar(a.venda("Ana", "ana@exemplo.com"))
	a.aprovar(a.venda("Bia", "bia@exemplo.com"))
	ate := inicio.Add(2 * time.Hour)
	a.caixa.Falhar(email.ErroDeCota{Ate: ate})
	a.processar()
	if a.emails("pendente") != 2 || len(a.caixa.Enviadas()) != 0 {
		t.Fatal("e-mails fora da fila depois do 429")
	}
	s, err := email.ConsultarSituacao(context.Background(), a.pool)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Pausada(a.agora) || !s.PausadaAte.Equal(ate) || s.Motivo != "cota" || s.NaFila != 2 {
		t.Fatalf("situação: %+v", s)
	}
	if al := a.alertas(); len(al) != 1 || !strings.Contains(al[0], "15/01 14:00") {
		t.Fatalf("alertas: %v", al)
	}

	// Pausada: nada sai.
	a.agora = ate.Add(-time.Second)
	a.processar()
	if len(a.caixa.Enviadas()) != 0 {
		t.Fatal("enviou com a fila pausada")
	}
	// Cota de novo: pausa outra vez, sem repetir o alerta; e sem gastar
	// tentativas.
	a.agora = ate
	a.caixa.Falhar(email.ErroDeCota{})
	a.processar()
	if len(a.alertas()) != 1 {
		t.Fatal("alerta repetido")
	}
	a.agora = ate.Add(time.Hour)
	a.processar()
	if len(a.caixa.Enviadas()) != 2 {
		t.Fatalf("%d enviados depois da pausa; quer 2", len(a.caixa.Enviadas()))
	}
	var tentativas int
	if err := a.pool.QueryRow(context.Background(), "SELECT max(tentativas) FROM emails").Scan(&tentativas); err != nil {
		t.Fatal(err)
	}
	if tentativas != 1 {
		t.Fatalf("tentativas = %d; a cota não conta", tentativas)
	}
}

func TestFalhaDeAutorizacaoAlertaETentaACadaHora(t *testing.T) {
	a := montar(t)
	a.aprovar(a.venda("Ana", "ana@exemplo.com"))
	a.caixa.Falhar(email.ErrAutorizacao, email.ErrAutorizacao)
	a.processar()
	al := a.alertas()
	if len(al) != 1 || !strings.Contains(al[0], "renovar a permissão do Gmail") {
		t.Fatalf("alertas: %v", al)
	}
	a.agora = a.agora.Add(59 * time.Minute)
	a.processar()
	if a.emails("pendente") != 1 {
		t.Fatal("o e-mail saiu da fila")
	}
	// Uma hora depois, tenta sozinho; falha de novo sem repetir o alerta.
	a.agora = inicio.Add(time.Hour)
	a.processar()
	if len(a.alertas()) != 1 {
		t.Fatal("alerta repetido")
	}
	// Reautorizado: sai na tentativa seguinte e a pausa acaba.
	a.agora = inicio.Add(2 * time.Hour)
	a.processar()
	if len(a.caixa.Enviadas()) != 1 {
		t.Fatal("não saiu depois de reautorizar")
	}
	s, err := email.ConsultarSituacao(context.Background(), a.pool)
	if err != nil {
		t.Fatal(err)
	}
	if s.Motivo != "" || s.PausadaAte != nil || s.NaFila != 0 {
		t.Fatalf("situação: %+v", s)
	}
	// Uma falha nova volta a alertar.
	a.aprovar(a.venda("Bia", "bia@exemplo.com"))
	a.caixa.Falhar(email.ErrAutorizacao)
	a.processar()
	if len(a.alertas()) != 2 {
		t.Fatal("falha nova sem alerta")
	}
}

func TestRecusadoFalhaEAlertaNaVenda(t *testing.T) {
	a := montar(t)
	id := a.venda("Ana", "ana@exemplo.com")
	a.aprovar(id)
	a.caixa.Falhar(errors.Join(email.ErrRecusado, errors.New("Gmail 400: Invalid To header")))
	a.processar()
	if a.emails("falhou") != 1 {
		t.Fatal("e-mail recusado continua na fila")
	}
	var vendaID int64
	var msg string
	if err := a.pool.QueryRow(context.Background(), "SELECT venda_id, mensagem FROM alertas").Scan(&vendaID, &msg); err != nil {
		t.Fatal(err)
	}
	if vendaID != id || !strings.Contains(msg, "ana@exemplo.com") {
		t.Fatalf("alerta: %d %q", vendaID, msg)
	}
}

func TestDesisteDepoisDeMuitasFalhas(t *testing.T) {
	a := montar(t)
	a.aprovar(a.venda("Ana", "ana@exemplo.com"))
	for range 10 {
		a.caixa.Falhar(errors.New("conexão caiu"))
		a.processar()
		a.agora = a.agora.Add(time.Hour)
	}
	if a.emails("falhou") != 1 || len(a.alertas()) != 1 {
		t.Fatalf("falhou = %d, alertas = %v", a.emails("falhou"), a.alertas())
	}
}

// Trocar o GMAIL_REFRESH_TOKEN exige reiniciar a aplicação: na subida, a
// pausa por autorização acaba, sem esperar a hora. A de cota continua.
func TestReiniciarRetomaAposFalhaDeAutorizacao(t *testing.T) {
	a := montar(t)
	a.aprovar(a.venda("Ana", "ana@exemplo.com"))
	a.caixa.Falhar(email.ErrAutorizacao)
	a.processar()
	if a.emails("pendente") != 1 {
		t.Fatal("o e-mail saiu da fila")
	}
	a.agora = a.agora.Add(time.Minute)
	if err := a.fila.RetomarAutorizacao(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.processar()
	if len(a.caixa.Enviadas()) != 1 || len(a.alertas()) != 1 {
		t.Fatalf("enviadas = %d, alertas = %v", len(a.caixa.Enviadas()), a.alertas())
	}

	// Cota: reiniciar não muda nada.
	a.aprovar(a.venda("Bia", "bia@exemplo.com"))
	a.caixa.Falhar(email.ErroDeCota{Ate: a.agora.Add(time.Hour)})
	a.processar()
	if err := a.fila.RetomarAutorizacao(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.processar()
	if len(a.caixa.Enviadas()) != 1 || a.emails("pendente") != 1 {
		t.Fatalf("enviadas = %d, pendentes = %d", len(a.caixa.Enviadas()), a.emails("pendente"))
	}
}
