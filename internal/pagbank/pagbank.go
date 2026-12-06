// Package pagbank fala com a API do PagBank: pedidos com QR Pix, Checkout
// para cartão, consulta de pedidos e validação dos webhooks.
//
// O resto do sistema depende só da interface Cliente; nos testes há um falso.
// Os nomes de campo seguem a documentação lida em 05/12/2026; o que ela não
// afirma está marcado como "confirmar no sandbox" no roadmap.
package pagbank

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Cliente é o que o sistema usa do PagBank.
type Cliente interface {
	CriarPedidoPix(ctx context.Context, p NovoPix) (Pedido, error)
	ConsultarPedido(ctx context.Context, id string) (Pedido, error)
	CriarCheckout(ctx context.Context, c NovoCheckout) (Checkout, error)
	InativarCheckout(ctx context.Context, id string) error
	// ChaveWebhook devolve a chave pública que assina os webhooks. Com
	// renovar, ignora a guardada (o PagBank pode trocar a chave).
	ChaveWebhook(ctx context.Context, renovar bool) (*ecdsa.PublicKey, error)
}

type Comprador struct {
	Nome, Email, CPF string
}

// NovoPix é um pedido com uma única transação Pix.
type NovoPix struct {
	ReferenceID    string
	Descricao      string
	ValorCentavos  int64
	ValidoAte      time.Time
	Comprador      Comprador
	NotificacaoURL string // vazio: sem webhook
}

// NovoCheckout é uma página de pagamento só com cartão de crédito.
type NovoCheckout struct {
	ReferenceID    string
	Descricao      string
	ValorCentavos  int64
	ValidoAte      time.Time
	Comprador      Comprador
	NotificacaoURL string // vazio: sem webhook
	RetornoURL     string // para onde o comprador volta; vazio: nenhum
}

type Checkout struct {
	ID            string
	LinkPagamento string
}

// Pedido é a parte do pedido que o sistema usa, venha da criação, da
// consulta ou do webhook.
type Pedido struct {
	ID          string
	ReferenceID string
	QRTexto     string // Pix copia e cola
	Transacoes  []Transacao
}

// Transacao é uma "charge" do PagBank. Não confundir com a Cobrança do glossário.
type Transacao struct {
	ID            string
	ReferenceID   string
	Status        string // WAITING, PAID, CANCELED, DECLINED, AUTHORIZED, IN_ANALYSIS
	PagoEm        *time.Time
	ValorCentavos int64
	Pago          int64
	Devolvido     int64
}

// Paga diz se houve dinheiro recebido, mesmo que depois devolvido.
func (t Transacao) Paga() bool { return t.PagoEm != nil || t.Pago > 0 }

// Erro tem uma mensagem que pode aparecer no painel.
type Erro string

func (e Erro) Error() string { return string(e) }

// ErrSemResposta indica que não se sabe se o PagBank criou o pedido
// (timeout ou conexão caída depois do envio).
var ErrSemResposta = errors.New("o PagBank não respondeu")

// pedidoJSON segue o objeto Order da documentação.
type pedidoJSON struct {
	ID          string `json:"id"`
	ReferenceID string `json:"reference_id"`
	Charges     []struct {
		ID          string     `json:"id"`
		ReferenceID string     `json:"reference_id"`
		Status      string     `json:"status"`
		PaidAt      *time.Time `json:"paid_at"`
		Amount      struct {
			Value   int64 `json:"value"`
			Summary struct {
				Paid     int64 `json:"paid"`
				Refunded int64 `json:"refunded"`
			} `json:"summary"`
		} `json:"amount"`
		QRCode *struct {
			Text string `json:"text"`
		} `json:"qr_code"`
	} `json:"charges"`
	// Forma antiga, ainda aceita na leitura.
	QRCodes []struct {
		Text string `json:"text"`
	} `json:"qr_codes"`
}

// LerPedido interpreta o JSON de um pedido (resposta da API ou webhook).
func LerPedido(corpo []byte) (Pedido, error) {
	var j pedidoJSON
	if err := json.Unmarshal(corpo, &j); err != nil {
		return Pedido{}, err
	}
	if j.ID == "" {
		return Pedido{}, errors.New("pedido sem id")
	}
	p := Pedido{ID: j.ID, ReferenceID: j.ReferenceID}
	for _, c := range j.Charges {
		p.Transacoes = append(p.Transacoes, Transacao{
			ID: c.ID, ReferenceID: c.ReferenceID, Status: c.Status, PagoEm: c.PaidAt,
			ValorCentavos: c.Amount.Value, Pago: c.Amount.Summary.Paid, Devolvido: c.Amount.Summary.Refunded,
		})
		if c.QRCode != nil && p.QRTexto == "" {
			p.QRTexto = c.QRCode.Text
		}
	}
	if p.QRTexto == "" && len(j.QRCodes) > 0 {
		p.QRTexto = j.QRCodes[0].Text
	}
	return p, nil
}

// AssinaturaValida confere o cabeçalho x-payload-signature: uma ou mais
// assinaturas ECDSA (SHA-256, DER em base64) separadas por vírgula, sobre o
// corpo cru. Basta uma valer.
func AssinaturaValida(chave *ecdsa.PublicKey, corpo []byte, cabecalho string) bool {
	if chave == nil {
		return false
	}
	resumo := sha256.Sum256(corpo)
	for a := range strings.SplitSeq(cabecalho, ",") {
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(a))
		if err == nil && ecdsa.VerifyASN1(chave, resumo[:], sig) {
			return true
		}
	}
	return false
}
