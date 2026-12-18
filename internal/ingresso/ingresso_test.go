package ingresso_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/email"
	emailfalso "github.com/guilo23/cobranca-api/internal/email/falso"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/pagbank/falso"
	"github.com/guilo23/cobranca-api/internal/testebanco"
	"github.com/guilo23/cobranca-api/internal/venda"
)

var ctx = context.Background()

type ambiente struct {
	t         *testing.T
	pool      *pgxpool.Pool
	pb        *falso.PagBank
	cobranca  *cobranca.Servico
	ingressos *ingresso.Servico
	eventos   *evento.Servico
	caixa     *emailfalso.Enviador
	fila      *email.Fila
	agora     time.Time
	n         int // CPFs distintos
}

func montar(t *testing.T) *ambiente {
	t.Helper()
	a := &ambiente{t: t, pool: testebanco.Migrado(t), pb: falso.Novo(), caixa: &emailfalso.Enviador{},
		agora: time.Date(2030, 1, 15, 10, 0, 0, 0, evento.Fuso)}
	relogio := func() time.Time { return a.agora }
	a.cobranca = cobranca.Novo(a.pool, a.pb, relogio, "https://ingressos.exemplo")
	a.ingressos = ingresso.Novo(a.pool, relogio)
	a.eventos = evento.Novo(a.pool, relogio)
	a.fila = email.NovaFila(a.pool, a.caixa, "https://ingressos.exemplo", relogio)
	a.exec(`INSERT INTO eventos (nome, data, local, preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos,
		capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status)
		VALUES ('Festa', '2030-06-10 20:00-03', 'Salão', 10000, 1, 10000, 100, 10, '2030-01-01', '2030-06-01', 'publicado')`)
	return a
}

func (a *ambiente) exec(sql string, args ...any) {
	a.t.Helper()
	if _, err := a.pool.Exec(ctx, sql, args...); err != nil {
		a.t.Fatal(err)
	}
}

func (a *ambiente) texto(sql string, args ...any) (s string) {
	a.t.Helper()
	if err := a.pool.QueryRow(ctx, sql, args...).Scan(&s); err != nil {
		a.t.Fatal(err)
	}
	return s
}

// usar marca um ingresso como usado, direto no banco.
func (a *ambiente) usar(ingressoID int64) {
	a.t.Helper()
	a.exec(`INSERT INTO usuarios (email, nome, senha_hash, papel) VALUES ('p@x.com', 'Porteiro', 'x', 'portaria')
		ON CONFLICT DO NOTHING`)
	a.exec("UPDATE ingressos SET usado_em = now(), usado_por = 1, usado_via = 'qr' WHERE id = $1", ingressoID)
}

// cpf gera um CPF válido diferente a cada chamada.
func (a *ambiente) cpf() string {
	a.n++
	d := []byte(fmt.Sprintf("%09d", 100000000+a.n))
	for _, tam := range []int{9, 10} {
		soma := 0
		for i := range tam {
			soma += int(d[i]-'0') * (tam + 1 - i)
		}
		d = append(d, byte('0'+soma*10%11%10))
	}
	return string(d)
}

// venda cria uma venda de Pix em 2x aguardando pagamento, com os titulares
// Titular 1..n (o 1º é o comprador). Com pacote > 0, é de extras desse pacote.
func (a *ambiente) venda(titulares int, pacote int64) (id int64, link string) {
	a.t.Helper()
	tipo, precoPacote, noPacote, extras := "pacote", 10000, 1, titulares-1
	var doPacote *int64
	if pacote > 0 {
		tipo, precoPacote, noPacote, extras, doPacote = "extras", 0, 0, titulares, &pacote
	}
	err := pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		comprador := a.cpf()
		if err := tx.QueryRow(ctx, `WITH c AS (INSERT INTO clientes (cpf, nome, email, telefone)
				VALUES ($1, 'Ana', 'ana@exemplo.com', '1199') RETURNING id)
			INSERT INTO vendas (evento_id, cliente_id, nome, email, telefone, quantidade, tipo, venda_pacote_id,
				preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos, quantidade_extras,
				valor_total_centavos, metodo, parcelas, dia_pagamento, status)
			SELECT 1, c.id, 'Ana', 'ana@exemplo.com', '1199', $2, $3, $4, $5, $6, 10000, $7, $2 * 10000,
				'pix', 2, 10, 'aguardando_pagamento' FROM c RETURNING id`,
			comprador, titulares, tipo, doPacote, precoPacote, noPacote, extras).Scan(&id); err != nil {
			return err
		}
		for i := range titulares {
			doc := comprador
			if i > 0 || pacote > 0 {
				doc = a.cpf()
			}
			if _, err := tx.Exec(ctx, "INSERT INTO titulares (venda_id, nome, cpf) VALUES ($1, $2, $3)",
				id, fmt.Sprintf("Titular %d", i+1), doc); err != nil {
				return err
			}
		}
		var err error
		link, err = cobranca.Criar(ctx, tx, id)
		return err
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return id, link
}

func (a *ambiente) pagar(link string) {
	a.t.Helper()
	if _, err := a.cobranca.Pagar(ctx, link); err != nil {
		a.t.Fatal(err)
	}
	pedidos := a.pb.Pedidos()
	p := a.pb.Pagar(pedidos[len(pedidos)-1].ID, a.agora)
	for range 2 { // aviso repetido
		if err := a.cobranca.Conciliar(ctx, p); err != nil {
			a.t.Fatal(err)
		}
	}
}

// paga cria uma venda com o 1º pagamento feito e os e-mails já entregues.
func (a *ambiente) paga(titulares int) int64 {
	a.t.Helper()
	id, link := a.venda(titulares, 0)
	a.pagar(link)
	a.entregar()
	return id
}

func (a *ambiente) entregar() {
	a.t.Helper()
	if err := a.fila.Processar(ctx); err != nil {
		a.t.Fatal(err)
	}
}

func (a *ambiente) linhas(vendaID int64) []ingresso.Linha {
	a.t.Helper()
	l, err := a.ingressos.Listar(ctx, vendaID)
	if err != nil {
		a.t.Fatal(err)
	}
	return l
}

func (a *ambiente) token(ingressoID int64) string {
	return a.texto("SELECT token FROM ingressos WHERE id = $1", ingressoID)
}

// validos resume os ingressos válidos como "venda:titular", em ordem.
func (a *ambiente) validos() string {
	return a.texto(`SELECT coalesce(string_agg(i.venda_id || ':' || t.nome, ' ' ORDER BY i.venda_id, t.id), '')
		FROM ingressos i JOIN titulares t ON t.id = i.titular_id WHERE i.invalidado_em IS NULL`)
}

func (a *ambiente) alertas() string {
	return a.texto("SELECT coalesce(string_agg(mensagem, ' | ' ORDER BY id), '') FROM alertas")
}

func recusou(t *testing.T, err error, trecho string) {
	t.Helper()
	if r, ok := errors.AsType[venda.Recusa](err); !ok || !strings.Contains(string(r), trecho) {
		t.Fatalf("erro = %v; queria recusa com %q", err, trecho)
	}
}

func TestUmIngressoPorTitularNoPrimeiroPagamento(t *testing.T) {
	a := montar(t)
	id, link := a.venda(3, 0)
	if err := a.cobranca.ProcessarParcelas(ctx); err != nil {
		t.Fatal(err)
	}
	if a.validos() != "" {
		t.Fatalf("emitido antes do pagamento: %s", a.validos())
	}
	a.pagar(link)
	if got := a.validos(); got != "1:Titular 1 1:Titular 2 1:Titular 3" {
		t.Fatalf("ingressos = %s", got)
	}
	a.entregar()

	var pdfs []email.Mensagem
	for _, m := range a.caixa.Enviadas() {
		if strings.HasPrefix(m.Assunto, "Ingresso de") {
			pdfs = append(pdfs, m)
		}
	}
	if len(pdfs) != 3 {
		t.Fatalf("e-mails com ingresso = %d", len(pdfs))
	}
	for i, m := range pdfs {
		if m.Para != "ana@exemplo.com" || m.Assunto != fmt.Sprintf("Ingresso de Titular %d: Festa", i+1) ||
			!strings.Contains(m.Texto, "Data: 10/06/2030 às 20:00") || !strings.Contains(m.Texto, "parcela em atraso") {
			t.Fatalf("mensagem: %+v", m)
		}
		if len(m.Anexos) != 1 || m.Anexos[0].Tipo != "application/pdf" || !bytes.HasPrefix(m.Anexos[0].Conteudo, []byte("%PDF-")) {
			t.Fatalf("anexos = %d", len(m.Anexos))
		}
		if token := a.token(*a.linhas(id)[i].IngressoID); strings.Contains(m.Texto+m.HTML, token) {
			t.Fatal("token do QR no texto do e-mail")
		}
	}

	// A 2ª parcela paga não emite de novo.
	a.agora = a.agora.AddDate(0, 0, 20)
	if err := a.cobranca.ProcessarParcelas(ctx); err != nil {
		t.Fatal(err)
	}
	a.pagar(a.texto("SELECT token FROM emails WHERE parcela = 2 AND status = 'pendente'"))
	if got := a.texto("SELECT count(*) || ' ' || (SELECT status FROM vendas) FROM ingressos"); got != "3 paga" {
		t.Fatalf("depois da 2ª parcela: %s", got)
	}
}

// Venda paga antes da migration ganha os ingressos pelo agendador, e
// execuções simultâneas não duplicam.
func TestAgendadorEmiteOsQueFaltamSemDuplicar(t *testing.T) {
	a := montar(t)
	a.paga(3)
	a.exec("DELETE FROM emails WHERE tipo = 'ingresso'")
	a.exec("DELETE FROM ingressos")
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if err := a.cobranca.ProcessarParcelas(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := a.texto(`SELECT count(*) || ' ' || (SELECT count(*) FROM emails WHERE tipo = 'ingresso')
		FROM ingressos`); got != "3 3" {
		t.Fatalf("ingressos e e-mails = %s", got)
	}
}

func TestReenvioMantemOQR(t *testing.T) {
	a := montar(t)
	id := a.paga(3)
	antes := a.texto("SELECT string_agg(token, ' ' ORDER BY id) FROM ingressos")
	a.usar(*a.linhas(id)[2].IngressoID)
	enviadas := len(a.caixa.Enviadas())

	for range 2 { // dois cliques: o segundo troca o e-mail que ainda está na fila
		if n, err := a.ingressos.Reenviar(ctx, id); err != nil || n != 2 {
			t.Fatalf("reenviados = %d, %v", n, err)
		}
	}
	if got := a.texto("SELECT string_agg(DISTINCT prioridade::text, ' ') FROM emails WHERE status = 'pendente'"); got != "4" {
		t.Fatalf("prioridade = %s", got)
	}
	a.entregar()
	if n := len(a.caixa.Enviadas()) - enviadas; n != 2 {
		t.Fatalf("e-mails = %d", n)
	}
	if got := a.texto("SELECT string_agg(token, ' ' ORDER BY id) FROM ingressos"); got != antes {
		t.Fatal("o reenvio mudou os QRs")
	}

	semPagar, _ := a.venda(1, 0)
	_, err := a.ingressos.Reenviar(ctx, semPagar)
	recusou(t, err, "não tem ingressos")
	if _, err := a.ingressos.Reenviar(ctx, 999); !errors.Is(err, ingresso.ErrNaoEncontrado) {
		t.Fatalf("venda inexistente: %v", err)
	}
}

func TestCorrecaoInvalidaOQRAntigo(t *testing.T) {
	a := montar(t)
	id := a.paga(2)
	antes := a.linhas(id)[1]
	tokenAntigo, novoCPF := a.token(*antes.IngressoID), a.cpf()
	// Um reenvio ainda na fila levaria o QR antigo.
	if _, err := a.ingressos.Reenviar(ctx, id); err != nil {
		t.Fatal(err)
	}

	if err := a.ingressos.CorrigirTitular(ctx, id, antes.TitularID, "  Bia   Souza ", novoCPF); err != nil {
		t.Fatal(err)
	}
	depois := a.linhas(id)[1]
	if depois.Nome != "Bia Souza" || depois.CPF != novoCPF || *depois.IngressoID == *antes.IngressoID ||
		a.token(*depois.IngressoID) == tokenAntigo {
		t.Fatalf("depois: %+v", depois)
	}
	if got := a.texto("SELECT motivo_invalidacao FROM ingressos WHERE token = $1", tokenAntigo); got !=
		"Titular corrigido. Antes: Titular 2, CPF "+antes.CPF+"." {
		t.Fatalf("motivo = %s", got)
	}
	enviadas := len(a.caixa.Enviadas())
	a.entregar()
	var assuntos []string
	for _, m := range a.caixa.Enviadas()[enviadas:] {
		assuntos = append(assuntos, m.Assunto)
	}
	if got := strings.Join(assuntos, " | "); got != "Ingresso de Titular 1: Festa | Ingresso de Bia Souza: Festa" {
		t.Fatalf("e-mails = %s", got)
	}
	recusou(t, a.ingressos.CorrigirTitular(ctx, id, antes.TitularID, "Bia Souza", novoCPF), "os mesmos")
}

func TestCorrecaoRecusada(t *testing.T) {
	a := montar(t)
	id, outra := a.paga(3), a.paga(2)
	l := a.linhas(id)
	erroNoCampo := func(titular int64, nome, doc, campo, trecho string) {
		t.Helper()
		e, ok := errors.AsType[ingresso.Erros](a.ingressos.CorrigirTitular(ctx, id, titular, nome, doc))
		if !ok || !strings.Contains(e[campo], trecho) {
			t.Fatalf("%s: %v; queria %q", campo, e, trecho)
		}
	}
	erroNoCampo(l[1].TitularID, " ", l[1].CPF, "nome", "Informe")
	erroNoCampo(l[1].TitularID, "Bia", "123", "cpf", "inválido")
	erroNoCampo(l[1].TitularID, "Bia", l[2].CPF, "cpf", "já é titular")               // mesma venda
	erroNoCampo(l[1].TitularID, "Bia", a.linhas(outra)[1].CPF, "cpf", "já é titular") // outra venda
	erroNoCampo(l[0].TitularID, "Ana", a.cpf(), "cpf", "comprador")

	// Do comprador, o nome muda.
	if err := a.ingressos.CorrigirTitular(ctx, id, l[0].TitularID, "Ana Maria", l[0].CPF); err != nil {
		t.Fatal(err)
	}
	a.usar(*l[1].IngressoID)
	recusou(t, a.ingressos.CorrigirTitular(ctx, id, l[1].TitularID, "Bia", l[1].CPF), "já foi usado")
	if err := a.ingressos.CorrigirTitular(ctx, outra, l[1].TitularID, "Bia", l[1].CPF); !errors.Is(err, ingresso.ErrNaoEncontrado) {
		t.Fatalf("titular de outra venda: %v", err)
	}
	if err := a.cobranca.Cancelar(ctx, outra, "teste"); err != nil {
		t.Fatal(err)
	}
	o := a.linhas(outra)[1]
	recusou(t, a.ingressos.CorrigirTitular(ctx, outra, o.TitularID, "Bia", o.CPF), "cancelada")
	// O CPF da venda cancelada fica livre.
	if err := a.ingressos.CorrigirTitular(ctx, id, l[2].TitularID, "Bia", o.CPF); err != nil {
		t.Fatal(err)
	}
}

func TestCorrecaoAntesDoPagamentoNaoEmite(t *testing.T) {
	a := montar(t)
	id, link := a.venda(2, 0)
	if err := a.ingressos.CorrigirTitular(ctx, id, a.linhas(id)[1].TitularID, "Bia", a.cpf()); err != nil {
		t.Fatal(err)
	}
	if a.validos() != "" {
		t.Fatalf("emitido sem pagamento: %s", a.validos())
	}
	a.pagar(link)
	if got := a.validos(); got != "1:Titular 1 1:Bia" {
		t.Fatalf("ingressos = %s", got)
	}
}

// Duas correções simultâneas, em vendas diferentes, para o mesmo CPF: a
// segunda espera a trava do evento e vê o CPF da primeira.
func TestCorrecoesSimultaneasNaoRepetemOCPF(t *testing.T) {
	a := montar(t)
	primeira, segunda := a.paga(2), a.paga(2)
	doc := a.cpf()
	titular := a.linhas(segunda)[1].TitularID

	// A primeira correção, ainda sem commit.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := evento.Bloquear(ctx, tx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE titulares SET cpf = $1 WHERE id = $2", doc, a.linhas(primeira)[1].TitularID); err != nil {
		t.Fatal(err)
	}
	fim := make(chan error, 1)
	go func() { fim <- a.ingressos.CorrigirTitular(ctx, segunda, titular, "Bia", doc) }()
	for prazo := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-fim:
			t.Fatalf("a segunda correção não esperou a primeira: %v", err)
		default:
		}
		if a.texto(`SELECT count(*)::text FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) == "1" {
			break
		}
		if time.Now().After(prazo) {
			t.Fatal("a segunda correção não chegou à trava")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if e, ok := errors.AsType[ingresso.Erros](<-fim); !ok || !strings.Contains(e["cpf"], "já é titular") {
		t.Fatalf("a segunda correção repetiu o CPF: %v", e)
	}
}

func TestCancelarInvalidaTambemOsExtras(t *testing.T) {
	a := montar(t)
	pacote := a.paga(1)
	extras, link := a.venda(2, pacote)
	a.pagar(link) // e-mails ainda na fila
	outra := a.paga(1)
	if _, err := a.ingressos.Reenviar(ctx, extras); err != nil {
		t.Fatal(err)
	}
	if got := a.validos(); got != "1:Titular 1 2:Titular 1 2:Titular 2 3:Titular 1" {
		t.Fatalf("antes: %s", got)
	}
	if err := a.cobranca.Cancelar(ctx, pacote, "pediu"); err != nil {
		t.Fatal(err)
	}
	if got := a.validos(); got != fmt.Sprintf("%d:Titular 1", outra) {
		t.Fatalf("depois: %s", got)
	}
	if got := a.texto("SELECT count(*)::text FROM emails WHERE tipo = 'ingresso' AND status = 'pendente'"); got != "0" {
		t.Fatalf("e-mails de ingresso na fila = %s", got)
	}
	// O agendador não devolve ingresso a venda cancelada.
	if err := a.cobranca.ProcessarParcelas(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a.validos(); got != fmt.Sprintf("%d:Titular 1", outra) {
		t.Fatalf("depois do agendador: %s", got)
	}
}

// Ingresso corrigido durante um envio que falha: o e-mail voltou para a fila,
// mas o QR não vale mais. Não sai, e ninguém é alertado.
func TestIngressoInvalidadoDuranteOEnvioNaoSai(t *testing.T) {
	a := montar(t)
	id, link := a.venda(1, 0)
	a.pagar(link)
	a.exec("UPDATE emails SET status = 'cancelado', token = NULL WHERE tipo = 'pagamento'")
	l := a.linhas(id)[0]
	uma := sync.OnceFunc(func() {
		if err := a.ingressos.CorrigirTitular(ctx, id, l.TitularID, "Ana Maria", l.CPF); err != nil {
			t.Error(err)
		}
	})
	a.caixa.Antes = uma
	a.caixa.Falhar(errors.New("conexão caiu"))
	a.entregar()
	a.agora = a.agora.Add(time.Hour)
	a.entregar()
	var assuntos []string
	for _, m := range a.caixa.Enviadas() {
		assuntos = append(assuntos, m.Assunto)
	}
	if got := strings.Join(assuntos, " | "); got != "Ingresso de Ana Maria: Festa" {
		t.Fatalf("e-mails = %s", got)
	}
	if got := a.texto("SELECT string_agg(status, ' ' ORDER BY id) FROM emails WHERE tipo = 'ingresso'"); got != "cancelado enviado" {
		t.Fatalf("status = %s", got)
	}
	if a.alertas() != "" {
		t.Fatalf("alertas = %s", a.alertas())
	}
}

func TestMudarDataOuLocalAvisaEReenvia(t *testing.T) {
	a := montar(t)
	id := a.paga(2)
	_, linkSemEnvio := a.venda(1, 0)
	a.pagar(linkSemEnvio) // ainda na fila: vai sair com os dados novos
	antes := a.texto("SELECT string_agg(token, ' ' ORDER BY id) FROM ingressos")
	mudar := func(f func(*evento.Formulario)) {
		t.Helper()
		e, err := a.eventos.Obter(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		form := e.ParaFormulario()
		f(&form)
		if err := a.eventos.Atualizar(ctx, 1, form); err != nil {
			t.Fatal(err)
		}
	}
	antigos := func() int {
		t.Helper()
		n, err := venda.PDFsDesatualizados(ctx, a.pool, 1)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	mudar(func(f *evento.Formulario) { f.Descricao = "Traje social" })
	if a.alertas() != "" || antigos() != 0 {
		t.Fatalf("descrição gerou alerta: %s", a.alertas())
	}
	_, err := a.ingressos.ReenviarDesatualizados(ctx, 1)
	recusou(t, err, "nenhum PDF")

	mudar(func(f *evento.Formulario) { f.Local = "Ginásio" })
	if got := a.alertas(); !strings.Contains(got, "de Festa mudou: 2 ingressos já enviados") || antigos() != 2 {
		t.Fatalf("alertas = %s, antigos = %d", got, antigos())
	}
	if n, err := a.ingressos.ReenviarDesatualizados(ctx, 1); err != nil || n != 2 {
		t.Fatalf("reenviados = %d, %v", n, err)
	}
	if antigos() != 0 {
		t.Fatal("os que estão na fila ainda contam")
	}
	enviadas := len(a.caixa.Enviadas())
	a.entregar()
	for _, m := range a.caixa.Enviadas()[enviadas:] {
		if strings.HasPrefix(m.Assunto, "Ingresso") && !strings.Contains(m.Texto, "Local: Ginásio") {
			t.Fatalf("PDF com o local antigo: %s", m.Texto)
		}
	}
	if antigos() != 0 || a.texto("SELECT string_agg(token, ' ' ORDER BY id) FROM ingressos") != antes {
		t.Fatal("ainda há PDFs antigos ou os QRs mudaram")
	}

	// Outra mudança desatualiza de novo; ingresso usado não conta.
	a.usar(*a.linhas(id)[0].IngressoID)
	mudar(func(f *evento.Formulario) { f.Data = "2030-06-11T20:00" })
	if antigos() != 2 { // o outro da 1ª venda e o da 2ª
		t.Fatalf("antigos = %d", antigos())
	}
}

func TestEventoSemDataAlertaEmVezDeEnviar(t *testing.T) {
	a := montar(t)
	_, link := a.venda(1, 0)
	a.exec("UPDATE eventos SET status = 'rascunho', data = NULL")
	a.pagar(link)
	a.entregar()
	if got := a.alertas(); !strings.Contains(got, "sem data ou local") || !strings.Contains(got, `use "Reenviar ingressos" na venda`) {
		t.Fatalf("alertas = %s", got)
	}
}
