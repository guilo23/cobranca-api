package email

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Mensagem é o e-mail pronto para sair.
type Mensagem struct {
	Para, NomePara string
	Assunto        string
	Texto, HTML    string
	Anexos         []Anexo
}

// Anexo é um arquivo enviado junto.
type Anexo struct {
	Nome, Tipo string // nome do arquivo e tipo MIME
	Conteudo   []byte
}

// Enviador entrega uma mensagem. A versão real é o Gmail; os testes usam um
// falso.
//
// O erro diz o que a fila faz:
//   - ErrAutorizacao: pausa a fila e alerta; o e-mail continua na fila.
//   - ErroDeCota: pausa a fila até a hora indicada e alerta.
//   - ErrRecusado: o Gmail não aceita a mensagem; o e-mail falha e alerta.
//   - qualquer outro: resultado desconhecido ou falha temporária; o mesmo
//     e-mail sai de novo mais tarde (ADR 0005).
type Enviador interface {
	Enviar(ctx context.Context, m Mensagem) error
}

var (
	ErrAutorizacao = errors.New("autorização do Gmail recusada")
	ErrRecusado    = errors.New("mensagem recusada pelo Gmail")
)

// ErroDeCota: limite de envio atingido (cota diária ou 429).
type ErroDeCota struct {
	Ate time.Time // zero: o Gmail não disse até quando
}

func (e ErroDeCota) Error() string {
	if e.Ate.IsZero() {
		return "limite de envio do Gmail atingido"
	}
	return fmt.Sprintf("limite de envio do Gmail atingido até %s", e.Ate.Format(time.RFC3339))
}

// Log só escreve a mensagem no log. Serve ao ambiente local sem Gmail
// (MOSTRAR_LINKS=true): o e-mail conta como enviado.
type Log struct{}

func (Log) Enviar(_ context.Context, m Mensagem) error {
	var anexos []string
	for _, a := range m.Anexos {
		anexos = append(anexos, a.Nome)
	}
	slog.Info("e-mail (só no log, sem Gmail)", "para", m.Para, "assunto", m.Assunto, "texto", m.Texto, "anexos", anexos)
	return nil
}
