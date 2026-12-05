// Package sincronizacao registra as vendas a partir da planilha de cada evento.
package sincronizacao

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/planilha"
	"github.com/guilo23/cobranca-api/internal/venda"
)

type Origem string

const (
	Gatilho  Origem = "gatilho"
	Agendada Origem = "agendada"
	Manual   Origem = "manual"
)

var ErrNaoSincroniza = errors.New("não há evento publicado para essa planilha")

const (
	apagada = "apagada"
	trava   = 7_301_001 // chave do advisory lock de sincronização
)

// Resumo conta o que uma execução fez.
type Resumo struct {
	Novas       int `json:"novas"`
	Atualizadas int `json:"atualizadas"`
	Canceladas  int `json:"canceladas"`
	Erros       int `json:"erros"`
	Alertas     int `json:"alertas"`
}

type Servico struct {
	pool   *pgxpool.Pool
	leitor planilha.Leitor
	agora  func() time.Time
	// Só uma execução por vez neste processo espera o lock do banco, para
	// uma rajada do gatilho não ocupar o pool inteiro.
	mu sync.Mutex
}

func Novo(pool *pgxpool.Pool, leitor planilha.Leitor, agora func() time.Time) *Servico {
	return &Servico{pool: pool, leitor: leitor, agora: agora}
}

// SincronizarPlanilha atende o gatilho, que só informa o ID da planilha.
func (s *Servico) SincronizarPlanilha(ctx context.Context, planilhaID string) (Resumo, error) {
	var id int64
	err := s.pool.QueryRow(ctx,
		"SELECT id FROM eventos WHERE planilha_id = $1 AND status = 'publicado'", planilhaID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Resumo{}, ErrNaoSincroniza
	}
	if err != nil {
		return Resumo{}, err
	}
	return s.SincronizarEvento(ctx, id, Gatilho)
}

// SincronizarTodos faz a reconciliação de todos os eventos publicados.
func (s *Servico) SincronizarTodos(ctx context.Context) error {
	linhas, err := s.pool.Query(ctx, "SELECT id FROM eventos WHERE status = 'publicado' ORDER BY id")
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(linhas, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	var erros []error
	for _, id := range ids {
		if _, err := s.SincronizarEvento(ctx, id, Agendada); err != nil && !errors.Is(err, ErrNaoSincroniza) {
			erros = append(erros, fmt.Errorf("evento %d: %w", id, err))
		}
	}
	return errors.Join(erros...)
}

// Agendar reconcilia ao iniciar e a cada intervalo, até o contexto acabar.
func (s *Servico) Agendar(ctx context.Context, intervalo time.Duration) {
	relogio := time.NewTicker(intervalo)
	defer relogio.Stop()
	for {
		if err := s.SincronizarTodos(ctx); err != nil && ctx.Err() == nil {
			slog.Error("reconciliação", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-relogio.C:
		}
	}
}

// SincronizarEvento lê a planilha e aplica tudo numa única transação. Se
// falhar, nenhuma venda muda e o motivo fica registrado.
func (s *Servico) SincronizarEvento(ctx context.Context, eventoID int64, origem Origem) (Resumo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var resumo Resumo
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// A trava vem antes da leitura: uma leitura antiga aplicada depois de
		// uma nova cancelaria vendas que acabaram de entrar.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", trava); err != nil {
			return err
		}
		var planilhaID string
		err := tx.QueryRow(ctx,
			"SELECT planilha_id FROM eventos WHERE id = $1 AND status = 'publicado'", eventoID).Scan(&planilhaID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNaoSincroniza
		}
		if err != nil {
			return err
		}
		celulas, err := s.leitor.Ler(ctx, planilhaID)
		if err != nil {
			return err
		}
		linhas, err := lerLinhas(celulas)
		if err != nil {
			return err
		}
		// A linha do evento só é travada depois da leitura, para a rede lenta
		// não segurar a edição. Por isso é preciso conferir de novo.
		e, err := evento.Bloquear(ctx, tx, eventoID)
		if err != nil {
			return err
		}
		if e.Status != evento.Publicado || e.PlanilhaID != planilhaID {
			return ErrNaoSincroniza
		}
		a := aplicacao{ctx: ctx, tx: tx, evento: e, agora: s.agora()}
		if err := a.aplicar(linhas); err != nil {
			return err
		}
		err = a.registrar(origem)
		resumo = a.resumo
		return err
	})
	if err != nil && !errors.Is(err, ErrNaoSincroniza) {
		s.registrarFalha(context.WithoutCancel(ctx), eventoID, origem, err)
		return Resumo{}, err
	}
	return resumo, err
}

func (s *Servico) registrarFalha(ctx context.Context, eventoID int64, origem Origem, falha error) {
	motivo := "Erro interno ao sincronizar. Veja o log do servidor."
	var amigavel planilha.Erro
	if errors.As(falha, &amigavel) {
		motivo = amigavel.Error()
	}
	slog.Warn("sincronização falhou", "evento", eventoID, "erro", falha)
	// Os erros de linha da última execução bem-sucedida são mantidos.
	if _, err := s.pool.Exec(ctx, `INSERT INTO sincronizacoes (evento_id, executada_em, origem, falha)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (evento_id) DO UPDATE SET executada_em = excluded.executada_em,
			origem = excluded.origem, falha = excluded.falha, novas = 0, atualizadas = 0, canceladas = 0`,
		eventoID, s.agora(), origem, motivo); err != nil {
		slog.Error("registrar falha de sincronização", "evento", eventoID, "erro", err)
	}
}

// aplicacao é o estado de uma execução dentro da transação.
type aplicacao struct {
	ctx    context.Context
	tx     pgx.Tx
	evento evento.Evento
	agora  time.Time
	resumo Resumo
	erros  []erroDeLinha
}

type erroDeLinha struct {
	linha      int
	id, motivo string
}

type existente struct {
	ID            int64
	LinhaID, CPF  string
	Quantidade    int
	PrecoUnitario int64
	Status        venda.Status
	LinhaVista    string
}

func (a *aplicacao) falhaNaLinha(l linha, motivos ...string) {
	a.erros = append(a.erros, erroDeLinha{l.numero, l.id(), strings.Join(motivos, "; ")})
}

func (a *aplicacao) aplicar(linhas []linha) error {
	consulta, err := a.tx.Query(a.ctx, `SELECT v.id, v.linha_id, c.cpf, v.quantidade,
		v.preco_unitario_centavos, v.status, v.linha_vista
		FROM vendas v JOIN clientes c ON c.id = v.cliente_id
		WHERE v.evento_id = $1 ORDER BY v.id`, a.evento.ID)
	if err != nil {
		return err
	}
	vendas, err := pgx.CollectRows(consulta, pgx.RowToStructByPos[existente])
	if err != nil {
		return err
	}

	vezes := map[string]int{}
	for _, l := range linhas {
		if l.id() != "" {
			vezes[l.id()]++
		}
	}
	// Planilha sem nenhum id, mas com vendas na base, é mais provável ser
	// engano (aba errada, coluna limpa) do que apagar tudo de propósito.
	if len(vezes) == 0 {
		for _, v := range vendas {
			if v.LinhaVista != apagada {
				return planilha.Erro("A planilha veio sem nenhuma linha com id. Nada foi alterado.")
			}
		}
	}

	porLinha := map[string]existente{}
	// Primeiro as apagadas, para liberar vagas às demais.
	for _, v := range vendas {
		porLinha[v.LinhaID] = v
		if vezes[v.LinhaID] == 0 && v.LinhaVista != apagada {
			if err := a.apagar(v); err != nil {
				return err
			}
		}
	}
	// Depois as alterações e, por último, as novas, na ordem da planilha.
	var novas []linha
	for _, l := range linhas {
		v, jaExiste := porLinha[l.id()]
		switch {
		case l.id() != "" && vezes[l.id()] > 1:
			a.falhaNaLinha(l, "id repetido na planilha")
		case !jaExiste:
			novas = append(novas, l)
		case l.assinatura() == v.LinhaVista:
		case v.Status == venda.Pendente:
			if err := a.atualizar(v, l); err != nil {
				return err
			}
		default:
			oQue := "foi alterada"
			if v.LinhaVista == apagada {
				oQue = "reapareceu"
			}
			if err := a.alertar(v, l.assinatura(), fmt.Sprintf(
				"A linha %d %s, mas a venda está %s. Nada foi mudado.", l.numero, oQue, v.Status)); err != nil {
				return err
			}
		}
	}
	for _, l := range novas {
		if err := a.criar(l); err != nil {
			return err
		}
	}
	return nil
}

func (a *aplicacao) apagar(v existente) error {
	if v.Status != venda.Pendente {
		return a.alertar(v, apagada, fmt.Sprintf(
			"A linha foi apagada, mas a venda está %s. Nada foi mudado.", v.Status))
	}
	a.resumo.Canceladas++
	_, err := a.tx.Exec(a.ctx,
		"UPDATE vendas SET status = 'cancelada', linha_vista = $2, atualizado_em = now() WHERE id = $1",
		v.ID, apagada)
	return err
}

func (a *aplicacao) alertar(v existente, vista, mensagem string) error {
	a.resumo.Alertas++
	if _, err := a.tx.Exec(a.ctx, "INSERT INTO alertas (venda_id, mensagem) VALUES ($1, $2)", v.ID, mensagem); err != nil {
		return err
	}
	_, err := a.tx.Exec(a.ctx, "UPDATE vendas SET linha_vista = $2 WHERE id = $1", v.ID, vista)
	return err
}

// vagas confere o limite do comprador e a capacidade.
func (a *aplicacao) vagas(d dados, fora int64, jaDaVenda int, confereLimite bool) ([]string, error) {
	var erros []string
	if confereLimite {
		doCPF, err := venda.OcupadasPorCPF(a.ctx, a.tx, a.evento.ID, d.cpf, fora)
		if err != nil {
			return nil, err
		}
		if limite := *a.evento.LimitePorComprador; d.quantidade > limite-doCPF {
			erros = append(erros, fmt.Sprintf("acima do limite de %d por comprador (CPF já tem %d)", limite, doCPF))
		}
	}
	// Reduzir ou manter a quantidade nunca depende de vaga.
	if d.quantidade > jaDaVenda {
		ocupadas, err := venda.Ocupadas(a.ctx, a.tx, a.evento.ID)
		if err != nil {
			return nil, err
		}
		if livres := *a.evento.Capacidade - ocupadas; d.quantidade-jaDaVenda > livres {
			erros = append(erros, fmt.Sprintf("sem vagas suficientes (restam %d)", max(livres, 0)))
		}
	}
	return erros, nil
}

func (a *aplicacao) cliente(d dados) (id int64, err error) {
	err = a.tx.QueryRow(a.ctx, `INSERT INTO clientes (cpf, nome, email, telefone) VALUES ($1, $2, $3, $4)
		ON CONFLICT (cpf) DO UPDATE SET nome = excluded.nome, email = excluded.email,
			telefone = excluded.telefone, atualizado_em = now()
		RETURNING id`, d.cpf, d.nome, d.email, d.telefone).Scan(&id)
	return id, err
}

func (a *aplicacao) criar(l linha) error {
	d, erros := l.interpretar()
	if len(erros) == 0 {
		erros = d.conferirValor(*a.evento.PrecoCentavos)
	}
	if len(erros) == 0 && (a.agora.Before(*a.evento.VendasInicio) || a.agora.After(*a.evento.VendasFim)) {
		erros = []string{"fora do período de vendas"}
	}
	if len(erros) == 0 {
		var err error
		if erros, err = a.vagas(d, 0, 0, true); err != nil {
			return err
		}
	}
	if len(erros) > 0 {
		a.falhaNaLinha(l, erros...)
		return nil
	}
	cliente, err := a.cliente(d)
	if err != nil {
		return err
	}
	a.resumo.Novas++
	_, err = a.tx.Exec(a.ctx, `INSERT INTO vendas (evento_id, linha_id, cliente_id, nome, email, telefone,
		quantidade, preco_unitario_centavos, valor_total_centavos, metodo, parcelas, dia_pagamento, linha_vista)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		a.evento.ID, l.id(), cliente, d.nome, d.email, d.telefone, d.quantidade,
		*a.evento.PrecoCentavos, d.valorTotal, d.metodo, d.parcelas, d.diaPagamento, l.assinatura())
	return err
}

// atualizar aplica a mudança numa venda pendente. Linha inválida mantém a
// versão anterior, e o erro se repete até ser corrigido.
func (a *aplicacao) atualizar(v existente, l linha) error {
	d, erros := l.interpretar()
	if len(erros) == 0 {
		erros = d.conferirValor(v.PrecoUnitario) // preço da época da importação
	}
	if len(erros) == 0 {
		jaDaVenda := v.Quantidade
		// Um limite reduzido depois não impede corrigir telefone ou e-mail.
		confereLimite := d.cpf != v.CPF || d.quantidade > v.Quantidade
		var err error
		if erros, err = a.vagas(d, v.ID, jaDaVenda, confereLimite); err != nil {
			return err
		}
	}
	if len(erros) > 0 {
		a.falhaNaLinha(l, erros...)
		return nil
	}
	cliente, err := a.cliente(d)
	if err != nil {
		return err
	}
	a.resumo.Atualizadas++
	_, err = a.tx.Exec(a.ctx, `UPDATE vendas SET cliente_id = $2, nome = $3, email = $4, telefone = $5,
		quantidade = $6, valor_total_centavos = $7, metodo = $8, parcelas = $9, dia_pagamento = $10,
		linha_vista = $11, atualizado_em = now() WHERE id = $1`,
		v.ID, cliente, d.nome, d.email, d.telefone, d.quantidade, d.valorTotal, d.metodo,
		d.parcelas, d.diaPagamento, l.assinatura())
	return err
}

func (a *aplicacao) registrar(origem Origem) error {
	a.resumo.Erros = len(a.erros)
	if _, err := a.tx.Exec(a.ctx, "DELETE FROM erros_de_linha WHERE evento_id = $1", a.evento.ID); err != nil {
		return err
	}
	for _, e := range a.erros {
		if _, err := a.tx.Exec(a.ctx,
			"INSERT INTO erros_de_linha (evento_id, linha, linha_id, motivo) VALUES ($1, $2, $3, $4)",
			a.evento.ID, e.linha, e.id, e.motivo); err != nil {
			return err
		}
	}
	_, err := a.tx.Exec(a.ctx, `INSERT INTO sincronizacoes (evento_id, executada_em, origem, novas, atualizadas, canceladas)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (evento_id) DO UPDATE SET executada_em = excluded.executada_em, origem = excluded.origem,
			falha = '', novas = excluded.novas, atualizadas = excluded.atualizadas, canceladas = excluded.canceladas`,
		a.evento.ID, a.agora, origem, a.resumo.Novas, a.resumo.Atualizadas, a.resumo.Canceladas)
	return err
}
