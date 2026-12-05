package evento

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/venda"
)

var ErrNaoEncontrado = errors.New("evento não encontrado")

// Servico aplica as regras de criação, edição e publicação.
type Servico struct {
	pool  *pgxpool.Pool
	agora func() time.Time
}

// Novo recebe o relógio para os testes poderem controlar o tempo.
func Novo(pool *pgxpool.Pool, agora func() time.Time) *Servico {
	return &Servico{pool, agora}
}

const colunas = `id, nome, descricao, data, local, preco_centavos, capacidade,
	limite_por_comprador, vendas_inicio, vendas_fim, coalesce(planilha_id, ''), status`

func ler(linha pgx.Row) (Evento, error) {
	var e Evento
	err := linha.Scan(&e.ID, &e.Nome, &e.Descricao, &e.Data, &e.Local, &e.PrecoCentavos,
		&e.Capacidade, &e.LimitePorComprador, &e.VendasInicio, &e.VendasFim, &e.PlanilhaID, &e.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Evento{}, ErrNaoEncontrado
	}
	return e, err
}

func traduzir(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "eventos_planilha_id_key" {
		return Erros{"planilha": "Essa planilha já está em uso por outro evento."}
	}
	return err
}

// Criar salva um novo evento como rascunho.
func (s *Servico) Criar(ctx context.Context, f Formulario) (int64, error) {
	e, erros := Interpretar(f)
	if len(erros) > 0 {
		return 0, erros
	}
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO eventos
		(nome, descricao, data, local, preco_centavos, capacidade, limite_por_comprador,
		 vendas_inicio, vendas_fim, planilha_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, nullif($10, '')) RETURNING id`,
		e.Nome, e.Descricao, e.Data, e.Local, e.PrecoCentavos, e.Capacidade, e.LimitePorComprador,
		e.VendasInicio, e.VendasFim, e.PlanilhaID).Scan(&id)
	if err != nil {
		return 0, traduzir(err)
	}
	return id, nil
}

// Obter devolve um evento pelo id.
func (s *Servico) Obter(ctx context.Context, id int64) (Evento, error) {
	return ler(s.pool.QueryRow(ctx, "SELECT "+colunas+" FROM eventos WHERE id = $1", id))
}

// Bloquear lê o evento travando a linha até o fim da transação. Edição e
// sincronização usam essa trava para não passarem uma por cima da outra.
func Bloquear(ctx context.Context, tx pgx.Tx, id int64) (Evento, error) {
	return ler(tx.QueryRow(ctx, "SELECT "+colunas+" FROM eventos WHERE id = $1 FOR UPDATE", id))
}

// Listar devolve todos os eventos, dos mais recentes para os mais antigos.
func (s *Servico) Listar(ctx context.Context) ([]Evento, error) {
	linhas, err := s.pool.Query(ctx, "SELECT "+colunas+" FROM eventos ORDER BY id DESC")
	if err != nil {
		return nil, fmt.Errorf("listar eventos: %w", err)
	}
	return pgx.CollectRows(linhas, func(l pgx.CollectableRow) (Evento, error) { return ler(l) })
}

// Atualizar grava a edição. Um evento publicado continua precisando estar completo.
func (s *Servico) Atualizar(ctx context.Context, id int64, f Formulario) error {
	novo, erros := Interpretar(f)
	return s.alterar(ctx, id, func(tx pgx.Tx, e *Evento) error {
		if err := travasDeVendas(ctx, tx, *e, novo, erros); err != nil {
			return err
		}
		if e.Status == Publicado {
			for campo, msg := range novo.Pendencias() {
				erros.adicionar(campo, msg)
			}
			// Evento que já aconteceu pode ser corrigido, mas a data não pode
			// ser movida para outro momento no passado.
			if novo.Data != nil && !novo.Data.Equal(*e.Data) && !novo.Data.After(s.agora()) {
				erros.adicionar("data", msgDataPassada)
			}
		}
		if len(erros) > 0 {
			return erros
		}
		novo.ID, novo.Status = e.ID, e.Status
		*e = novo
		return nil
	})
}

// Publicar muda o evento para publicado se estiver completo e no futuro.
func (s *Servico) Publicar(ctx context.Context, id int64) error {
	return s.alterar(ctx, id, func(_ pgx.Tx, e *Evento) error {
		if e.Status == Publicado {
			return nil
		}
		erros := e.Pendencias()
		if e.Data != nil && !e.Data.After(s.agora()) {
			erros.adicionar("data", msgDataPassada)
		}
		if len(erros) > 0 {
			return erros
		}
		e.Status = Publicado
		return nil
	})
}

// VoltarParaRascunho tira o evento de publicação.
func (s *Servico) VoltarParaRascunho(ctx context.Context, id int64) error {
	return s.alterar(ctx, id, func(_ pgx.Tx, e *Evento) error {
		e.Status = Rascunho
		return nil
	})
}

// travasDeVendas impede edições que deixariam as vendas existentes inconsistentes.
func travasDeVendas(ctx context.Context, tx pgx.Tx, atual, novo Evento, erros Erros) error {
	tem, err := venda.Existe(ctx, tx, atual.ID)
	if err != nil || !tem {
		return err
	}
	if novo.PlanilhaID != atual.PlanilhaID {
		erros.adicionar("planilha", "A planilha não pode ser trocada: o evento já tem vendas.")
	}
	ocupadas, err := venda.Ocupadas(ctx, tx, atual.ID)
	if err != nil {
		return err
	}
	if ocupadas > 0 && (novo.Capacidade == nil || *novo.Capacidade < ocupadas) {
		erros.adicionar("capacidade", fmt.Sprintf("Já há %d ingressos vendidos.", ocupadas))
	}
	return nil
}

// alterar bloqueia a linha, aplica a mudança e grava, na mesma transação.
func (s *Servico) alterar(ctx context.Context, id int64, mudar func(pgx.Tx, *Evento) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		e, err := Bloquear(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := mudar(tx, &e); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE eventos SET nome = $2, descricao = $3, data = $4, local = $5,
			preco_centavos = $6, capacidade = $7, limite_por_comprador = $8, vendas_inicio = $9,
			vendas_fim = $10, planilha_id = nullif($11, ''), status = $12, atualizado_em = now()
			WHERE id = $1`,
			e.ID, e.Nome, e.Descricao, e.Data, e.Local, e.PrecoCentavos, e.Capacidade,
			e.LimitePorComprador, e.VendasInicio, e.VendasFim, e.PlanilhaID, e.Status)
		return traduzir(err)
	})
}
