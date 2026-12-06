// Package falso é um enviador de e-mail para os testes.
package falso

import (
	"context"
	"sync"

	"github.com/guilo23/cobranca-api/internal/email"
)

// Enviador guarda as mensagens que "saíram". Erros, se houver, são devolvidos
// em ordem, um por envio, antes de voltar a aceitar.
type Enviador struct {
	mu       sync.Mutex
	enviadas []email.Mensagem
	erros    []error
	// Antes, se definido, roda no início de cada envio (para testar envios
	// simultâneos).
	Antes func()
}

func (f *Enviador) Enviar(_ context.Context, m email.Mensagem) error {
	if f.Antes != nil {
		f.Antes()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.erros) > 0 {
		err := f.erros[0]
		f.erros = f.erros[1:]
		if err != nil {
			return err
		}
	}
	f.enviadas = append(f.enviadas, m)
	return nil
}

// Falhar faz os próximos envios devolverem esses erros (nil aceita).
func (f *Enviador) Falhar(erros ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.erros = append(f.erros, erros...)
}

// Enviadas devolve uma cópia das mensagens aceitas.
func (f *Enviador) Enviadas() []email.Mensagem {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]email.Mensagem(nil), f.enviadas...)
}
