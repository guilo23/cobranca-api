package evento

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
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

const colunas = `id, nome, descricao, data, local, preco_pacote_centavos, ingressos_no_pacote,
	preco_extra_centavos, capacidade, limite_por_comprador, vendas_inicio, vendas_fim, status,
	extras_liberados_em, liberar_extras_dias`

func ler(linha pgx.Row) (Evento, error) {
	var e Evento
	err := linha.Scan(&e.ID, &e.Nome, &e.Descricao, &e.Data, &e.Local, &e.PrecoPacoteCentavos,
		&e.IngressosNoPacote, &e.PrecoExtraCentavos, &e.Capacidade, &e.LimitePorComprador, &e.VendasInicio, &e.VendasFim, &e.Status,
		&e.ExtrasLiberadosEm, &e.LiberarExtrasDias)
	if errors.Is(err, pgx.ErrNoRows) {
		return Evento{}, ErrNaoEncontrado
	}
	return e, err
}

// Criar salva um novo evento como rascunho.
func (s *Servico) Criar(ctx context.Context, f Formulario) (int64, error) {
	e, erros := Interpretar(f)
	if len(erros) > 0 {
		return 0, erros
	}
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO eventos
		(nome, descricao, data, local, preco_pacote_centavos, ingressos_no_pacote, preco_extra_centavos,
		 capacidade, limite_por_comprador, vendas_inicio, vendas_fim)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		e.Nome, e.Descricao, e.Data, e.Local, e.PrecoPacoteCentavos, e.IngressosNoPacote, e.PrecoExtraCentavos,
		e.Capacidade, e.LimitePorComprador, e.VendasInicio, e.VendasFim).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Obter devolve um evento pelo id.
func (s *Servico) Obter(ctx context.Context, id int64) (Evento, error) {
	return ler(s.pool.QueryRow(ctx, "SELECT "+colunas+" FROM eventos WHERE id = $1", id))
}

// Consultar lê o evento sem travar, dentro de uma transação ou no pool.
func Consultar(ctx context.Context, q venda.Consulta, id int64) (Evento, error) {
	return ler(q.QueryRow(ctx, "SELECT "+colunas+" FROM eventos WHERE id = $1", id))
}

// Bloquear lê o evento travando a linha até o fim da transação. Edição,
// compra e aprovação usam essa trava para não passarem uma por cima da outra.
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
		if e.ExtrasLiberadosEm != nil {
			// O limite não vale mais: fica o de antes, sem conferir o digitado.
			f.LimitePorComprador = ""
			novo, erros = Interpretar(f)
			novo.LimitePorComprador = e.LimitePorComprador
		}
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
		mudouData := (e.Data == nil) != (novo.Data == nil) || e.Data != nil && !e.Data.Equal(*novo.Data)
		novo.ID, novo.Status = e.ID, e.Status
		novo.ExtrasLiberadosEm, novo.LiberarExtrasDias = e.ExtrasLiberadosEm, e.LiberarExtrasDias
		if mudouData && novo.LiberarExtrasDias != nil {
			if err := conferirProgramacao(ctx, tx, &novo, s.agora()); err != nil {
				return err
			}
		}
		mudou := mudouData || e.Local != novo.Local
		*e = novo
		if !mudou {
			return nil
		}
		return alertarPDFs(ctx, tx, novo)
	})
}

// conferirProgramacao cancela, com alerta, a liberação dos extras cuja hora já
// passou com a data nova: mudar a data não pode disparar os e-mails, porque a
// liberação não volta (ADR 0018).
func conferirProgramacao(ctx context.Context, tx pgx.Tx, e *Evento, agora time.Time) error {
	if quando := e.LiberacaoProgramada(); quando != nil && quando.After(agora) {
		return nil
	}
	e.LiberarExtrasDias = nil
	_, err := tx.Exec(ctx, "INSERT INTO alertas (mensagem) VALUES ($1)", fmt.Sprintf(
		"A liberação programada dos extras de %s foi cancelada porque a data do evento mudou e a hora dela já teria "+
			"passado. O limite por comprador continua valendo e nenhum e-mail foi enviado. O que fazer: se ainda quiser "+
			"liberar, use \"Liberar extras\" na página do evento.", e.Nome))
	return err
}

// alertarPDFs avisa quantos ingressos já foram enviados com a data ou o local
// de antes. Grava o evento antes de contar.
func alertarPDFs(ctx context.Context, tx pgx.Tx, e Evento) error {
	// O período de vendas vai junto: o banco exige que ele acabe até a data.
	if _, err := tx.Exec(ctx, `UPDATE eventos SET data = $2, local = $3, vendas_inicio = $4, vendas_fim = $5
		WHERE id = $1`, e.ID, e.Data, e.Local, e.VendasInicio, e.VendasFim); err != nil {
		return err
	}
	n, err := venda.PDFsDesatualizados(ctx, tx, e.ID)
	if err != nil || n == 0 {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO alertas (mensagem) VALUES ($1)", fmt.Sprintf(
		"A data ou o local de %s mudou: %d ingressos já enviados mostram os dados antigos. "+
			"Use \"Reenviar ingressos\" na página do evento.", e.Nome, n))
	return err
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
			preco_pacote_centavos = $6, ingressos_no_pacote = $7, preco_extra_centavos = $8,
			capacidade = $9, limite_por_comprador = $10, vendas_inicio = $11,
			vendas_fim = $12, status = $13, liberar_extras_dias = $14, atualizado_em = now()
			WHERE id = $1`,
			e.ID, e.Nome, e.Descricao, e.Data, e.Local, e.PrecoPacoteCentavos, e.IngressosNoPacote,
			e.PrecoExtraCentavos, e.Capacidade, e.LimitePorComprador, e.VendasInicio, e.VendasFim, e.Status, e.LiberarExtrasDias)
		return err
	})
}
