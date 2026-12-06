// Package venda define o status das vendas e a contagem de vagas ocupadas.
package venda

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

type Status string

const (
	Pendente            Status = "pendente"
	AguardandoTitulares Status = "aguardando_titulares"
	AguardandoPagamento Status = "aguardando_pagamento"
	Parcelando          Status = "parcelando"
	Paga                Status = "paga"
	Rejeitada           Status = "rejeitada"
	Expirada            Status = "expirada"
	Inadimplente        Status = "inadimplente"
	Cancelada           Status = "cancelada"
)

// Recusa explica por que uma ação sobre a venda não foi feita. Pode ser
// mostrada no painel.
type Recusa string

func (r Recusa) Error() string { return string(r) }

// Cobravel diz se a venda ainda recebe pagamentos.
func (s Status) Cobravel() bool {
	return s == AguardandoPagamento || s == Parcelando || s == Inadimplente
}

// Ativa diz se a venda ocupa vaga.
func (s Status) Ativa() bool { return s != Rejeitada && s != Expirada && s != Cancelada }

// Texto é o status para mostrar na tela.
func (s Status) Texto() string { return strings.ReplaceAll(string(s), "_", " ") }

// Só vendas ativas ocupam vaga e reservam o CPF dos titulares.
const ativas = "status NOT IN ('rejeitada', 'expirada', 'cancelada')"

// Consulta é satisfeita por pgx.Tx e pelo pool.
type Consulta interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Ocupadas soma os ingressos das vendas ativas do evento.
//
// Para decidir se cabe mais uma, chame dentro de uma transação que já tenha
// bloqueado a linha do evento.
func Ocupadas(ctx context.Context, q Consulta, eventoID int64) (n int, err error) {
	err = q.QueryRow(ctx,
		"SELECT coalesce(sum(quantidade), 0) FROM vendas WHERE evento_id = $1 AND "+ativas, eventoID).Scan(&n)
	return n, err
}

// OcupadasPorCPF faz a mesma soma só para um comprador, ignorando a venda `fora`.
func OcupadasPorCPF(ctx context.Context, q Consulta, eventoID int64, cpf string, fora int64) (n int, err error) {
	err = q.QueryRow(ctx, `SELECT coalesce(sum(v.quantidade), 0) FROM vendas v
		JOIN clientes c ON c.id = v.cliente_id
		WHERE v.evento_id = $1 AND c.cpf = $2 AND v.id <> $3 AND v.`+ativas, eventoID, cpf, fora).Scan(&n)
	return n, err
}

// TitularesEmUso devolve, dentre os CPFs, os que já são titulares de outra
// venda ativa do mesmo evento. Chame com a linha do evento bloqueada.
func TitularesEmUso(ctx context.Context, q Consulta, eventoID int64, cpfs []string, fora int64) (usados []string, err error) {
	err = q.QueryRow(ctx, `SELECT coalesce(array_agg(DISTINCT t.cpf), '{}') FROM titulares t
		JOIN vendas v ON v.id = t.venda_id
		WHERE v.evento_id = $1 AND t.cpf = ANY($2) AND v.id <> $3 AND v.`+ativas, eventoID, cpfs, fora).Scan(&usados)
	return usados, err
}

// Existe diz se o evento tem alguma venda, ativa ou não.
func Existe(ctx context.Context, q Consulta, eventoID int64) (tem bool, err error) {
	err = q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM vendas WHERE evento_id = $1)", eventoID).Scan(&tem)
	return tem, err
}
