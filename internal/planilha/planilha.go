// Package planilha lê planilhas. A implementação real usa a Sheets API.
package planilha

import "context"

// Celula é o valor sem formatação. Numero indica que a célula é numérica.
type Celula struct {
	Texto  string
	Numero bool
}

// Leitor devolve as linhas da primeira aba, incluindo o cabeçalho.
// Linhas podem ter menos colunas que o cabeçalho.
type Leitor interface {
	Ler(ctx context.Context, planilhaID string) ([][]Celula, error)
}

// Erro tem uma mensagem que pode ser mostrada no painel.
type Erro string

func (e Erro) Error() string { return string(e) }
