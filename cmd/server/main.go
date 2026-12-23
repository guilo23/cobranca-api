// Comando server sobe o painel, cuida dos usuários ou autoriza o Gmail.
//
//	server                                       sobe o servidor
//	server criar-usuario -email X -nome Y -papel admin|portaria
//	                                             pede a senha no terminal
//	server trocar-senha -email X                 pede a senha nova
//	server desativar-usuario -email X [-reativar]
//	server autorizar-gmail [-porta 8085]         gera o GMAIL_REFRESH_TOKEN
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/guilo23/cobranca-api/internal/auth"
	"github.com/guilo23/cobranca-api/internal/banco"
	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/compra"
	"github.com/guilo23/cobranca-api/internal/config"
	"github.com/guilo23/cobranca-api/internal/email"
	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/web"
)

func main() {
	if err := executar(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

func executar(args []string) error {
	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer parar()

	cfg, err := config.Carregar(os.Getenv)
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "autorizar-gmail" {
		return autorizarGmail(ctx, cfg, args[1:])
	}
	if err := banco.Migrar(ctx, cfg.DatabaseURL); err != nil {
		return err
	}
	pool, err := banco.Abrir(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if len(args) > 0 {
		usuarios := auth.Novo(pool)
		switch args[0] {
		case "criar-usuario":
			return criarUsuario(ctx, usuarios, args[1:])
		case "trocar-senha":
			return trocarSenha(ctx, usuarios, args[1:])
		case "desativar-usuario":
			return desativarUsuario(ctx, usuarios, args[1:])
		}
		return fmt.Errorf("comando desconhecido: %s", args[0])
	}

	opcoes := web.Opcoes{CookieSecure: cfg.CookieSecure, MostrarLinks: cfg.MostrarLinks,
		URLPublica: cfg.URLPublica, ProxyReverso: cfg.ProxyReverso}
	var wg sync.WaitGroup
	agendadores, pararAgendadores := context.WithCancel(ctx)
	// Roda antes de pool.Close: espera as execuções em andamento pararem.
	defer func() { pararAgendadores(); wg.Wait() }()
	var cliente pagbank.Cliente
	if cfg.PagBankToken != "" {
		cliente = pagbank.NovoHTTP(cfg.PagBankURL, cfg.PagBankToken)
		opcoes.PagBank = cliente
	}
	cobrancas := cobranca.Novo(pool, cliente, time.Now, cfg.URLPublica)
	// Calendário, inadimplência, links das parcelas e cancelamento por atraso.
	wg.Go(func() { cobrancas.AgendarParcelas(agendadores, time.Hour) })
	if cliente != nil {
		wg.Go(func() { cobrancas.Agendar(agendadores, 5*time.Minute) })
		if cfg.URLPublica == "" {
			slog.Warn("sem URL_PUBLICA: sem webhook; Pix só pela consulta periódica, cartão sem confirmação")
		}
	} else {
		slog.Warn("pagamento desligado: PAGBANK_TOKEN não definido")
	}
	compras := compra.Novo(pool, time.Now)
	wg.Go(func() { compras.AgendarLiberacoes(agendadores, time.Minute) })
	if enviador := escolherEnviador(cfg); enviador != nil {
		fila := email.NovaFila(pool, enviador, cfg.BaseDosLinks(), time.Now)
		wg.Go(func() { fila.Agendar(agendadores, 10*time.Second) })
	}
	app := web.Novo(pool, opcoes)
	defer app.Fechar()
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	falhou := make(chan error, 1)
	go func() { falhou <- srv.ListenAndServe() }()
	slog.Info("servidor no ar", "endereco", cfg.HTTPAddr)

	select {
	case err := <-falhou:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		limite, cancelar := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancelar()
		return srv.Shutdown(limite)
	}
}

// escolherEnviador: o Gmail; sem ele, o log no ambiente local; senão nenhum,
// e os e-mails esperam na fila.
func escolherEnviador(cfg config.Config) email.Enviador {
	switch {
	case cfg.Gmail():
		return email.NovoGmail(email.Credenciais{ClientID: cfg.GmailClientID, ClientSecret: cfg.GmailClientSecret,
			RefreshToken: cfg.GmailRefreshToken}, cfg.GmailRemetente, cfg.GmailNomeRemetente)
	case cfg.MostrarLinks:
		slog.Warn("sem Gmail: os e-mails saem só no log (MOSTRAR_LINKS=true)")
		return email.Log{}
	}
	slog.Warn("e-mail desligado: GMAIL_REFRESH_TOKEN não definido; os e-mails esperam na fila")
	return nil
}

// autorizarGmail faz o consentimento da conta Gmail e mostra o refresh token.
// O Google volta para http://127.0.0.1:porta; se essa página não abrir (por
// exemplo, dentro do Docker), basta colar o endereço da barra do navegador.
func autorizarGmail(ctx context.Context, cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("autorizar-gmail", flag.ContinueOnError)
	porta := fs.Int("porta", 8085, "porta local para onde o Google volta")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if cfg.GmailClientID == "" || cfg.GmailClientSecret == "" {
		return errors.New("defina GMAIL_CLIENT_ID e GMAIL_CLIENT_SECRET antes")
	}
	a := email.NovaAutorizacao(cfg.GmailClientID, cfg.GmailClientSecret, fmt.Sprintf("http://127.0.0.1:%d", *porta))

	chegou := make(chan url.Values, 2)
	if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *porta)); err == nil {
		srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case chegou <- r.URL.Query():
			default:
			}
			fmt.Fprintln(w, "Pronto. Pode fechar esta janela e voltar ao terminal.")
		})}
		go srv.Serve(ln)
		defer srv.Close()
	}
	go func() {
		linha, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if u, err := url.Parse(strings.TrimSpace(linha)); err == nil {
			chegou <- u.Query()
		}
	}()

	fmt.Printf("1. Abra este endereço no navegador, entre com a conta Gmail dedicada e autorize:\n\n%s\n\n", a.URL())
	fmt.Println("2. Se o navegador não mostrar \"Pronto\", copie o endereço inteiro da barra dele e cole aqui:")
	var consulta url.Values
	select {
	case consulta = <-chegou:
	case <-ctx.Done():
		return ctx.Err()
	}
	codigo, err := a.Codigo(consulta)
	if err != nil {
		return err
	}
	token, err := a.Trocar(ctx, codigo)
	if err != nil {
		return err
	}
	fmt.Printf("\nAutorizado. Coloque no .env (é um segredo):\n\nGMAIL_REFRESH_TOKEN=%s\n", token)
	return nil
}

func criarUsuario(ctx context.Context, usuarios *auth.Usuarios, args []string) error {
	fs := flag.NewFlagSet("criar-usuario", flag.ContinueOnError)
	email := fs.String("email", "", "e-mail de login")
	nome := fs.String("nome", "", "nome do usuário")
	papel := fs.String("papel", "", "admin (painel inteiro) ou portaria (só o check-in)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if p := auth.Papel(*papel); p != auth.Admin && p != auth.Portaria {
		return fmt.Errorf("-papel: %w", auth.ErrPapel) // antes de pedir a senha
	}
	senha, err := lerSenha()
	if err != nil {
		return err
	}
	if err := usuarios.Criar(ctx, *email, *nome, senha, auth.Papel(*papel)); err != nil {
		return err
	}
	fmt.Println("Usuário criado.")
	return nil
}

func trocarSenha(ctx context.Context, usuarios *auth.Usuarios, args []string) error {
	fs := flag.NewFlagSet("trocar-senha", flag.ContinueOnError)
	email := fs.String("email", "", "e-mail de login")
	if err := fs.Parse(args); err != nil {
		return err
	}
	senha, err := lerSenha()
	if err != nil {
		return err
	}
	if err := usuarios.TrocarSenha(ctx, *email, senha); err != nil {
		return err
	}
	fmt.Println("Senha trocada. As sessões abertas foram encerradas.")
	return nil
}

func desativarUsuario(ctx context.Context, usuarios *auth.Usuarios, args []string) error {
	fs := flag.NewFlagSet("desativar-usuario", flag.ContinueOnError)
	email := fs.String("email", "", "e-mail de login")
	reativar := fs.Bool("reativar", false, "devolve o acesso, com a senha de antes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *reativar {
		if err := usuarios.Reativar(ctx, *email); err != nil {
			return err
		}
		fmt.Println("Usuário reativado.")
		return nil
	}
	if err := usuarios.Desativar(ctx, *email); err != nil {
		return err
	}
	fmt.Println("Usuário desativado. As sessões abertas foram encerradas.")
	return nil
}

// lerSenha não aceita a senha por argumento, para ela não ficar no histórico.
func lerSenha() (string, error) {
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		fmt.Print("Senha: ")
		b, err := term.ReadPassword(fd)
		fmt.Println()
		return string(b), err
	}
	linha, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(linha, "\r\n"), nil
}
