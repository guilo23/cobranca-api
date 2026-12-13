package email

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	urlToken = "https://oauth2.googleapis.com/token"
	urlEnvio = "https://gmail.googleapis.com/gmail/v1/users/me/messages/send"
	// EscopoEnvio só permite enviar: o sistema não lê a caixa.
	EscopoEnvio = "https://www.googleapis.com/auth/gmail.send"
)

// Credenciais da conta Gmail dedicada (OAuth com refresh token).
type Credenciais struct {
	ClientID, ClientSecret, RefreshToken string
}

// Gmail envia pela Gmail API, com o escopo gmail.send.
type Gmail struct {
	cred      Credenciais
	remetente mail.Address
	http      *http.Client
	urlToken  string
	urlEnvio  string
	agora     func() time.Time

	mu       sync.Mutex
	acesso   string
	expiraEm time.Time
}

// NovoGmail recebe as credenciais e o remetente (endereço da conta e nome).
func NovoGmail(cred Credenciais, endereco, nome string) *Gmail {
	return &Gmail{
		cred:      cred,
		remetente: mail.Address{Name: limparCabecalho(nome), Address: endereco},
		http:      &http.Client{Timeout: 30 * time.Second},
		urlToken:  urlToken,
		urlEnvio:  urlEnvio,
		agora:     time.Now,
	}
}

func (g *Gmail) Enviar(ctx context.Context, m Mensagem) error {
	bruta, err := montarMIME(g.remetente, m, g.agora())
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRecusado, err)
	}
	corpo, _ := json.Marshal(map[string]string{"raw": base64.URLEncoding.EncodeToString(bruta)})
	for tentativa := 0; ; tentativa++ {
		acesso, err := g.tokenDeAcesso(ctx)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.urlEnvio, bytes.NewReader(corpo))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+acesso)
		req.Header.Set("Content-Type", "application/json")
		resp, err := g.http.Do(req)
		if err != nil {
			return err // resultado desconhecido
		}
		resposta, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		// 401 antes do envio: o token de acesso venceu antes da hora. Um novo,
		// uma vez só.
		if resp.StatusCode == http.StatusUnauthorized && tentativa == 0 {
			g.esquecerToken()
			continue
		}
		return g.interpretar(resp, resposta)
	}
}

// erroDaAPI é o corpo de erro das APIs do Google.
type erroDaAPI struct {
	Error struct {
		Message string `json:"message"`
		Errors  []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	} `json:"error"`
}

var reRetryAfter = regexp.MustCompile(`Retry after (\S+)`)

// interpretar traduz a resposta do envio para os erros da fila.
func (g *Gmail) interpretar(resp *http.Response, corpo []byte) error {
	if resp.StatusCode/100 == 2 {
		return nil
	}
	var e erroDaAPI
	_ = json.Unmarshal(corpo, &e)
	msg := e.Error.Message
	if msg == "" {
		msg = strings.TrimSpace(string(corpo))
	}
	detalhe := fmt.Sprintf("Gmail %d: %s", resp.StatusCode, msg)
	razoes := map[string]bool{}
	for _, r := range e.Error.Errors {
		razoes[r.Reason] = true
	}
	cota := razoes["dailyLimitExceeded"] || razoes["userRateLimitExceeded"] ||
		razoes["rateLimitExceeded"] || razoes["quotaExceeded"]
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && cota):
		return ErroDeCota{Ate: g.ate(resp, msg)}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrAutorizacao, detalhe)
	case resp.StatusCode >= 500:
		return errors.New(detalhe) // temporário
	}
	return fmt.Errorf("%w: %s", ErrRecusado, detalhe)
}

// ate lê até quando esperar: "Retry after <data>" na mensagem ou o cabeçalho
// Retry-After (segundos ou data).
func (g *Gmail) ate(resp *http.Response, msg string) time.Time {
	if m := reRetryAfter.FindStringSubmatch(msg); m != nil {
		if t, err := time.Parse(time.RFC3339, strings.TrimRight(m[1], ".")); err == nil {
			return t
		}
	}
	v := resp.Header.Get("Retry-After")
	if s, err := strconv.Atoi(v); err == nil {
		return g.agora().Add(time.Duration(s) * time.Second)
	}
	if t, err := http.ParseTime(v); err == nil {
		return t
	}
	return time.Time{}
}

func (g *Gmail) esquecerToken() {
	g.mu.Lock()
	g.acesso = ""
	g.mu.Unlock()
}

// tokenDeAcesso troca o refresh token por um token de acesso e o guarda até
// um minuto antes de vencer.
func (g *Gmail) tokenDeAcesso(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.acesso != "" && g.agora().Before(g.expiraEm) {
		return g.acesso, nil
	}
	var r struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := postarToken(ctx, g.http, g.urlToken, url.Values{
		"client_id":     {g.cred.ClientID},
		"client_secret": {g.cred.ClientSecret},
		"refresh_token": {g.cred.RefreshToken},
		"grant_type":    {"refresh_token"},
	}, &r); err != nil {
		return "", err
	}
	g.acesso = r.AccessToken
	g.expiraEm = g.agora().Add(time.Duration(r.ExpiresIn)*time.Second - time.Minute)
	return g.acesso, nil
}

// postarToken chama o endpoint de token do Google. 400 e 401 (invalid_grant,
// invalid_client) são falha de autorização; o resto é temporário.
func postarToken(ctx context.Context, c *http.Client, endereco string, form url.Values, destino any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endereco, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("token do Google: %w", err)
	}
	defer resp.Body.Close()
	corpo, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(corpo, &e)
		return fmt.Errorf("%w: %s %s", ErrAutorizacao, e.Error, e.Description)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("token do Google: status %d", resp.StatusCode)
	}
	if err := json.Unmarshal(corpo, destino); err != nil {
		return fmt.Errorf("token do Google: %w", err)
	}
	return nil
}

// limparCabecalho tira quebras de linha, que abririam um cabeçalho novo.
func limparCabecalho(s string) string { return strings.Join(strings.Fields(s), " ") }

// montarMIME escreve a mensagem com texto e HTML (multipart/alternative) e,
// se houver, os anexos (multipart/mixed).
func montarMIME(de mail.Address, m Mensagem, agora time.Time) ([]byte, error) {
	para, err := mail.ParseAddress(m.Para)
	if err != nil || para.Address != m.Para {
		return nil, fmt.Errorf("destinatário inválido: %q", m.Para)
	}
	para.Name = limparCabecalho(m.NomePara)

	var b bytes.Buffer
	partes := multipart.NewWriter(&b)
	if err := escreverTextos(partes, m); err != nil {
		return nil, err
	}
	tipo := `multipart/alternative; boundary="` + partes.Boundary() + `"`
	if len(m.Anexos) > 0 {
		// Os textos viram a primeira parte; os anexos vêm depois.
		textos := b
		b = bytes.Buffer{}
		misto := multipart.NewWriter(&b)
		w, err := misto.CreatePart(textproto.MIMEHeader{"Content-Type": {tipo}})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(textos.Bytes()); err != nil {
			return nil, err
		}
		for _, a := range m.Anexos {
			if err := escreverAnexo(misto, a); err != nil {
				return nil, err
			}
		}
		if err := misto.Close(); err != nil {
			return nil, err
		}
		tipo = `multipart/mixed; boundary="` + misto.Boundary() + `"`
	}

	var topo bytes.Buffer
	for _, c := range []struct{ nome, valor string }{
		{"From", de.String()},
		{"To", para.String()},
		{"Subject", mime.QEncoding.Encode("utf-8", limparCabecalho(m.Assunto))},
		{"Date", agora.Format(time.RFC1123Z)},
		{"MIME-Version", "1.0"},
		{"Content-Type", tipo},
	} {
		fmt.Fprintf(&topo, "%s: %s\r\n", c.nome, c.valor)
	}
	topo.WriteString("\r\n")
	return append(topo.Bytes(), b.Bytes()...), nil
}

// escreverTextos escreve as duas versões do texto e fecha o multipart.
func escreverTextos(partes *multipart.Writer, m Mensagem) error {
	for _, p := range []struct{ tipo, corpo string }{
		{"text/plain; charset=utf-8", m.Texto},
		{"text/html; charset=utf-8", m.HTML},
	} {
		w, err := partes.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {p.tipo},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return err
		}
		qp := quotedprintable.NewWriter(w)
		// As quebras de linha saem como CRLF.
		if _, err := qp.Write([]byte(p.corpo)); err != nil {
			return err
		}
		if err := qp.Close(); err != nil {
			return err
		}
	}
	return partes.Close()
}

// escreverAnexo escreve o arquivo em base64, em linhas de 76 caracteres.
func escreverAnexo(partes *multipart.Writer, a Anexo) error {
	w, err := partes.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {a.Tipo},
		"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": a.Nome})},
		"Content-Transfer-Encoding": {"base64"},
	})
	if err != nil {
		return err
	}
	for resto := base64.StdEncoding.EncodeToString(a.Conteudo); resto != ""; {
		n := min(76, len(resto))
		if _, err := fmt.Fprintf(w, "%s\r\n", resto[:n]); err != nil {
			return err
		}
		resto = resto[n:]
	}
	return nil
}
