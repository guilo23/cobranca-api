// Package falso é um PagBank em memória para os testes.
package falso

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/guilo23/cobranca-api/internal/pagbank"
)

type PagBank struct {
	mu        sync.Mutex
	pedidos   map[string]*pedido // por id
	checkouts map[string]*checkout
	n         int

	// Se verdadeiro, o próximo pedido Pix é criado, mas a resposta se perde.
	PerderResposta bool
	// Chamada no início de cada criação (Pix ou Checkout), antes de olhar o
	// contexto: um teste pode cancelar o contexto do comprador aqui.
	AntesDeCriar func()
	// Juros do parcelamento que o comprador paga no próximo Checkout.
	JurosCartao int64
	// Se preenchido, a criação de pedidos (Pix e Checkout) é recusada com ele.
	Recusar pagbank.Erro
	// Se verdadeiro, as consultas de pedido ficam sem resposta.
	ForaDoAr bool
	// Chamadas de criação de pedido Pix e de Checkout.
	PedidosPix, Checkouts int
	Inativados            []string
}

type pedido struct {
	id, ref, qr string
	transacao   pagbank.Transacao
}

type checkout struct {
	id, ref string
	valor   int64
}

func Novo() *PagBank {
	return &PagBank{pedidos: map[string]*pedido{}, checkouts: map[string]*checkout{}}
}

// comecar imita o cliente HTTP: com o contexto cancelado, nada é enviado.
func (f *PagBank) comecar(ctx context.Context) error {
	if f.AntesDeCriar != nil {
		f.AntesDeCriar()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %v", pagbank.ErrSemResposta, err)
	}
	if f.Recusar != "" {
		return f.Recusar
	}
	return nil
}

func (f *PagBank) novoID(prefixo string) string {
	f.n++
	return fmt.Sprintf("%s_%04d", prefixo, f.n)
}

func (f *PagBank) CriarPedidoPix(ctx context.Context, p pagbank.NovoPix) (pagbank.Pedido, error) {
	if err := f.comecar(ctx); err != nil {
		return pagbank.Pedido{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.PedidosPix++
	ped := &pedido{id: f.novoID("ORDE"), ref: p.ReferenceID, qr: "00020126PIX-" + p.ReferenceID}
	ped.transacao = pagbank.Transacao{ID: f.novoID("CHAR"), ReferenceID: p.ReferenceID, Status: "WAITING", ValorCentavos: p.ValorCentavos}
	f.pedidos[ped.id] = ped
	if f.PerderResposta {
		f.PerderResposta = false
		return pagbank.Pedido{}, fmt.Errorf("%w: timeout", pagbank.ErrSemResposta)
	}
	return ped.publico(), nil
}

func (p *pedido) publico() pagbank.Pedido {
	return pagbank.Pedido{ID: p.id, ReferenceID: p.ref, QRTexto: p.qr, Transacoes: []pagbank.Transacao{p.transacao}}
}

func (f *PagBank) ConsultarPedido(_ context.Context, id string) (pagbank.Pedido, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ForaDoAr {
		return pagbank.Pedido{}, fmt.Errorf("%w: timeout", pagbank.ErrSemResposta)
	}
	p, ok := f.pedidos[id]
	if !ok {
		return pagbank.Pedido{}, pagbank.Erro("pedido não encontrado")
	}
	return p.publico(), nil
}

func (f *PagBank) CriarCheckout(ctx context.Context, c pagbank.NovoCheckout) (pagbank.Checkout, error) {
	if err := f.comecar(ctx); err != nil {
		return pagbank.Checkout{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Checkouts++
	ch := &checkout{id: f.novoID("CHEC"), ref: c.ReferenceID, valor: c.ValorCentavos}
	f.checkouts[ch.id] = ch
	return pagbank.Checkout{ID: ch.id, LinkPagamento: "https://pagamento.exemplo/" + ch.id}, nil
}

func (f *PagBank) InativarCheckout(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Inativados = append(f.Inativados, id)
	return nil
}

// Pedidos devolve todos os pedidos Pix criados, inclusive os sem resposta.
func (f *PagBank) Pedidos() []pagbank.Pedido {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []pagbank.Pedido
	for i := 1; i <= f.n; i++ {
		if p, ok := f.pedidos[fmt.Sprintf("ORDE_%04d", i)]; ok {
			out = append(out, p.publico())
		}
	}
	return out
}

// Pagar marca a transação do pedido como paga em `quando`.
func (f *PagBank) Pagar(id string, quando time.Time) pagbank.Pedido {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.pedidos[id]
	p.transacao.Status = "PAID"
	p.transacao.PagoEm = &quando
	p.transacao.Pago = p.transacao.ValorCentavos
	return p.publico()
}

// PagarCheckout simula o comprador pagando no Checkout: cria o pedido, com o
// reference_id do Checkout, já pago.
func (f *PagBank) PagarCheckout(id string, quando time.Time) pagbank.Pedido {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := f.checkouts[id]
	p := &pedido{id: f.novoID("ORDE"), ref: ch.ref}
	valor := ch.valor + f.JurosCartao
	p.transacao = pagbank.Transacao{ID: f.novoID("CHAR"), ReferenceID: ch.ref, Status: "PAID",
		PagoEm: &quando, ValorCentavos: valor, Pago: valor, JurosComprador: f.JurosCartao}
	f.JurosCartao = 0
	f.pedidos[p.id] = p
	return p.publico()
}

// Desfazer volta a transação do pedido a aguardando pagamento.
func (f *PagBank) Desfazer(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.pedidos[id]
	p.transacao.Status, p.transacao.PagoEm, p.transacao.Pago = "WAITING", nil, 0
}

// Devolver registra uma devolução (estorno ou chargeback); total cancela.
func (f *PagBank) Devolver(id string, valor int64) pagbank.Pedido {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.pedidos[id]
	p.transacao.Devolvido = valor
	if valor >= p.transacao.ValorCentavos {
		p.transacao.Status = "CANCELED"
	}
	return p.publico()
}

// Webhook monta o corpo como o PagBank enviaria (sem assinatura).
func (f *PagBank) Webhook(p pagbank.Pedido) []byte {
	type resumo struct {
		Paid     int64 `json:"paid"`
		Refunded int64 `json:"refunded"`
	}
	type juros struct {
		Buyer struct {
			Interest struct {
				Total int64 `json:"total"`
			} `json:"interest"`
		} `json:"buyer"`
	}
	type valor struct {
		Value   int64  `json:"value"`
		Summary resumo `json:"summary"`
		Fees    juros  `json:"fees"`
	}
	type charge struct {
		ID          string     `json:"id"`
		ReferenceID string     `json:"reference_id"`
		Status      string     `json:"status"`
		PaidAt      *time.Time `json:"paid_at,omitempty"`
		Amount      valor      `json:"amount"`
	}
	j := struct {
		ID          string   `json:"id"`
		ReferenceID string   `json:"reference_id"`
		Charges     []charge `json:"charges"`
	}{ID: p.ID, ReferenceID: p.ReferenceID}
	for _, t := range p.Transacoes {
		v := valor{Value: t.ValorCentavos, Summary: resumo{t.Pago, t.Devolvido}}
		v.Fees.Buyer.Interest.Total = t.JurosComprador
		j.Charges = append(j.Charges, charge{t.ID, t.ReferenceID, t.Status, t.PagoEm, v})
	}
	corpo, err := json.Marshal(j)
	if err != nil {
		panic(err)
	}
	return corpo
}
