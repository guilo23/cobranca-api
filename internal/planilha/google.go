package planilha

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	escopo = "https://www.googleapis.com/auth/spreadsheets.readonly"
	apiURL = "https://sheets.googleapis.com"

	tempoLimite = 20 * time.Second
)

// Google lê planilhas com uma conta de serviço, somente leitura.
type Google struct {
	cliente *http.Client
	base    string
}

// NovoGoogle recebe o JSON da chave da conta de serviço.
func NovoGoogle(credenciais []byte) (*Google, error) {
	cfg, err := google.JWTConfigFromJSON(credenciais, escopo)
	if err != nil {
		return nil, fmt.Errorf("credencial da conta de serviço: %w", err)
	}
	// A busca do token não usa o contexto da requisição; sem este cliente ela
	// não teria tempo limite.
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, &http.Client{Timeout: tempoLimite})
	c := cfg.Client(ctx)
	c.Timeout = tempoLimite
	return &Google{c, apiURL}, nil
}

// Ler implementa Leitor.
func (g *Google) Ler(ctx context.Context, planilhaID string) ([][]Celula, error) {
	// Intervalo sem nome de aba vale para a primeira aba visível.
	u := g.base + "/v4/spreadsheets/" + url.PathEscape(planilhaID) +
		"/values/A:ZZ?valueRenderOption=UNFORMATTED_VALUE"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := g.cliente.Do(req)
	if err != nil {
		return nil, fmt.Errorf("chamar a Sheets API: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		return nil, Erro("Sem acesso à planilha. Compartilhe-a com o e-mail da conta de serviço e confira se a Sheets API está ativa.")
	case http.StatusNotFound:
		return nil, Erro("Planilha não encontrada.")
	case http.StatusTooManyRequests:
		return nil, Erro("Limite de leituras do Google atingido. A próxima sincronização tenta de novo.")
	default:
		return nil, Erro("A Sheets API respondeu com o código " + strconv.Itoa(resp.StatusCode) + ".")
	}

	var corpo struct {
		Values [][]any `json:"values"`
	}
	dec := json.NewDecoder(resp.Body)
	dec.UseNumber() // preserva o número como texto, sem passar por float
	if err := dec.Decode(&corpo); err != nil {
		return nil, fmt.Errorf("ler a resposta da Sheets API: %w", err)
	}
	linhas := make([][]Celula, len(corpo.Values))
	for i, linha := range corpo.Values {
		for _, v := range linha {
			c := Celula{}
			switch v := v.(type) {
			case json.Number:
				c = Celula{v.String(), true}
			case nil:
			default:
				c.Texto = fmt.Sprint(v)
			}
			linhas[i] = append(linhas[i], c)
		}
	}
	return linhas, nil
}
