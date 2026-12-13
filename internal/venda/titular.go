package venda

import (
	"context"
	"strings"

	"github.com/guilo23/cobranca-api/internal/cpf"
)

const maxNome = 200

// ConferirTitular normaliza e valida o nome e o CPF de um titular, no
// formulário do comprador e na correção pelo painel. Mensagem vazia: válido.
func ConferirTitular(nome, doc string) (nomeLimpo, cpfLimpo, erroNome, erroCPF string) {
	nomeLimpo, cpfLimpo = strings.Join(strings.Fields(nome), " "), cpf.Limpar(doc)
	switch {
	case nomeLimpo == "":
		erroNome = "Informe o nome."
	case len(nomeLimpo) > maxNome:
		erroNome = "Nome muito longo."
	}
	if !cpf.Valido(cpfLimpo) {
		erroCPF = "CPF inválido."
	}
	return nomeLimpo, cpfLimpo, erroNome, erroCPF
}

// PDFsDesatualizados conta os ingressos válidos do evento cujo último PDF
// enviado mostra outra data ou outro local, fora os que já esperam na fila:
// esses saem com os dados atuais.
func PDFsDesatualizados(ctx context.Context, q Consulta, eventoID int64) (n int, err error) {
	err = q.QueryRow(ctx, "SELECT count(*) FROM ingressos i JOIN vendas v ON v.id = i.venda_id "+
		"JOIN eventos e ON e.id = v.evento_id WHERE e.id = $1 AND "+PDFDesatualizado, eventoID).Scan(&n)
	return n, err
}

// PDFDesatualizado é a condição SQL de PDFsDesatualizados, para o ingresso i
// do evento e.
const PDFDesatualizado = `i.invalidado_em IS NULL AND i.usado_em IS NULL AND i.enviado_data IS NOT NULL
	AND (i.enviado_data, i.enviado_local) IS DISTINCT FROM (e.data, e.local)
	AND NOT EXISTS (SELECT 1 FROM emails m WHERE m.ingresso_id = i.id AND m.status = 'pendente')`
