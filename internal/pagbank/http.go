package pagbank

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/guilo23/cobranca-api/internal/evento"
)

const (
	Sandbox  = "https://sandbox.api.pagseguro.com"
	Producao = "https://api.pagseguro.com"
)

// HTTP é o Cliente real.
type HTTP struct {
	base  string
	token string
	http  *http.Client
}

// NovoHTTP recebe a URL base (Sandbox ou Producao) e o token da conta.
func NovoHTTP(base, token string) *HTTP {
	return &HTTP{base: base, token: token, http: &http.Client{Timeout: 15 * time.Second}}
}

// prazo formata a validade no fuso do sistema, como nos exemplos da doc.
func prazo(t time.Time) string { return t.In(evento.Fuso).Format(time.RFC3339) }

func (c *HTTP) chamar(ctx context.Context, metodo, caminho string, corpo, resposta any) error {
	var leitor io.Reader
	if corpo != nil {
		b, err := json.Marshal(corpo)
		if err != nil {
			return err
		}
		leitor = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, metodo, c.base+caminho, leitor)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if corpo != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// Depois de enviada, a requisição pode ter sido processada.
		if metodo == http.MethodPost {
			return fmt.Errorf("%w: %v", ErrSemResposta, err)
		}
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSemResposta, err)
	}
	if resp.StatusCode >= 500 && metodo == http.MethodPost {
		return fmt.Errorf("%w: HTTP %d", ErrSemResposta, resp.StatusCode)
	}
	if resp.StatusCode >= 300 {
		slog.Warn("PagBank recusou", "caminho", caminho, "status", resp.StatusCode, "corpo", string(b))
		return Erro("O PagBank não aceitou o pedido" + motivoDaRecusa(b) + ".")
	}
	if r, ok := resposta.(*[]byte); ok {
		*r = b
		return nil
	}
	if resposta != nil {
		return json.Unmarshal(b, resposta)
	}
	return nil
}

type valor struct {
	Value    int64  `json:"value"`
	Currency string `json:"currency,omitempty"`
}

type cliente struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	TaxID string `json:"tax_id"`
}

type item struct {
	ReferenceID string `json:"reference_id,omitempty"`
	Name        string `json:"name"`
	Quantity    int    `json:"quantity"`
	UnitAmount  int64  `json:"unit_amount"`
}

func (c *HTTP) CriarPedidoPix(ctx context.Context, p NovoPix) (Pedido, error) {
	type pix struct {
		ExpirationDate string `json:"expiration_date"`
	}
	type metodo struct {
		Type string `json:"type"`
		Pix  pix    `json:"pix"`
	}
	type charge struct {
		ReferenceID   string `json:"reference_id"`
		Description   string `json:"description"`
		Amount        valor  `json:"amount"`
		PaymentMethod metodo `json:"payment_method"`
	}
	corpo := struct {
		ReferenceID      string   `json:"reference_id"`
		Customer         cliente  `json:"customer"`
		Items            []item   `json:"items"`
		Charges          []charge `json:"charges"`
		NotificationURLs []string `json:"notification_urls,omitempty"`
	}{
		ReferenceID: p.ReferenceID,
		Customer:    cliente{p.Comprador.Nome, p.Comprador.Email, p.Comprador.CPF},
		Items:       []item{{p.ReferenceID, p.Descricao, 1, p.ValorCentavos}},
		Charges: []charge{{p.ReferenceID, p.Descricao, valor{p.ValorCentavos, "BRL"},
			metodo{"PIX", pix{prazo(p.ValidoAte)}}}},
	}
	if p.NotificacaoURL != "" {
		corpo.NotificationURLs = []string{p.NotificacaoURL}
	}
	var b []byte
	if err := c.chamar(ctx, http.MethodPost, "/orders", corpo, &b); err != nil {
		return Pedido{}, err
	}
	pedido, err := LerPedido(b)
	if err != nil {
		return Pedido{}, fmt.Errorf("%w: resposta ilegível: %v", ErrSemResposta, err)
	}
	if pedido.QRTexto == "" {
		return Pedido{}, Erro("O PagBank criou o pedido sem QR Pix.")
	}
	return pedido, nil
}

func (c *HTTP) ConsultarPedido(ctx context.Context, id string) (Pedido, error) {
	var b []byte
	if err := c.chamar(ctx, http.MethodGet, "/orders/"+url.PathEscape(id), nil, &b); err != nil {
		return Pedido{}, err
	}
	return LerPedido(b)
}

func (c *HTTP) CriarCheckout(ctx context.Context, n NovoCheckout) (Checkout, error) {
	type forma struct {
		Type string `json:"type"`
	}
	corpo := struct {
		ReferenceID             string   `json:"reference_id"`
		ExpirationDate          string   `json:"expiration_date"`
		Customer                cliente  `json:"customer"`
		CustomerModifiable      bool     `json:"customer_modifiable"`
		Items                   []item   `json:"items"`
		PaymentMethods          []forma  `json:"payment_methods"`
		RedirectURL             string   `json:"redirect_url,omitempty"`
		PaymentNotificationURLs []string `json:"payment_notification_urls,omitempty"`
	}{
		ReferenceID:        n.ReferenceID,
		ExpirationDate:     prazo(n.ValidoAte),
		Customer:           cliente{n.Comprador.Nome, n.Comprador.Email, n.Comprador.CPF},
		CustomerModifiable: true,
		Items:              []item{{n.ReferenceID, n.Descricao, 1, n.ValorCentavos}},
		PaymentMethods:     []forma{{"CREDIT_CARD"}},
		RedirectURL:        n.RetornoURL,
	}
	if n.NotificacaoURL != "" {
		corpo.PaymentNotificationURLs = []string{n.NotificacaoURL}
	}
	var r struct {
		ID    string `json:"id"`
		Links []struct {
			Rel  string `json:"rel"`
			Href string `json:"href"`
		} `json:"links"`
	}
	if err := c.chamar(ctx, http.MethodPost, "/checkouts", corpo, &r); err != nil {
		return Checkout{}, err
	}
	for _, l := range r.Links {
		if l.Rel == "PAY" && r.ID != "" {
			return Checkout{ID: r.ID, LinkPagamento: l.Href}, nil
		}
	}
	return Checkout{}, Erro("O PagBank criou o Checkout sem link de pagamento.")
}

func (c *HTTP) InativarCheckout(ctx context.Context, id string) error {
	return c.chamar(ctx, http.MethodPost, "/checkouts/"+url.PathEscape(id)+"/inactivate", nil, nil)
}

// MotivoEmailDaConta: o PagBank não aceita comprador com o e-mail da conta.
const MotivoEmailDaConta = "o e-mail do comprador é o mesmo da conta PagBank, e o PagBank não aceita isso"

// motivosConhecidos traduz as recusas que quem opera o painel resolve.
var motivosConhecidos = map[string]string{
	"40002 customer.email": MotivoEmailDaConta,
}

// motivoDaRecusa resume o corpo de erro do PagBank (error_messages) como
// ": motivo; motivo", para o painel; vazio se o corpo não seguir o formato.
// O que não está traduzido vai como detalhe, em inglês, para o suporte.
func motivoDaRecusa(corpo []byte) string {
	var r struct {
		Erros []struct {
			Codigo    string `json:"code"`
			Descricao string `json:"description"`
			Parametro string `json:"parameter_name"`
		} `json:"error_messages"`
	}
	if json.Unmarshal(corpo, &r) != nil {
		return ""
	}
	var motivos []string
	for _, e := range r.Erros {
		if m, ok := motivosConhecidos[e.Codigo+" "+e.Parametro]; ok {
			motivos = append(motivos, m)
			continue
		}
		m := strings.TrimSpace(strings.TrimSuffix(e.Descricao, "."))
		if e.Parametro != "" {
			m = e.Parametro + ": " + m
		}
		if m = strings.TrimSpace(strings.Trim(m, ":")); m != "" {
			motivos = append(motivos, "o PagBank não explicou em português (detalhe para o suporte: "+m+")")
		}
	}
	if len(motivos) == 0 {
		return ""
	}
	return ": " + strings.Join(motivos, "; ")
}
