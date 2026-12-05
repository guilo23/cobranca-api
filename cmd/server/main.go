// Comando server sobe o painel ou cria um usuário.
//
//	server                                       sobe o servidor
//	server criar-usuario -email X -nome Y        pede a senha no terminal
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/guilo23/cobranca-api/internal/auth"
	"github.com/guilo23/cobranca-api/internal/banco"
	"github.com/guilo23/cobranca-api/internal/config"
	"github.com/guilo23/cobranca-api/internal/planilha"
	"github.com/guilo23/cobranca-api/internal/sincronizacao"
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
	if err := banco.Migrar(ctx, cfg.DatabaseURL); err != nil {
		return err
	}
	pool, err := banco.Abrir(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if len(args) > 0 {
		if args[0] != "criar-usuario" {
			return fmt.Errorf("comando desconhecido: %s", args[0])
		}
		return criarUsuario(ctx, auth.Novo(pool), args[1:])
	}

	opcoes := web.Opcoes{CookieSecure: cfg.CookieSecure, SyncToken: cfg.SyncToken, MostrarLinks: cfg.MostrarLinks}
	if cfg.GoogleCredenciais != "" {
		leitor, err := planilha.NovoGoogle([]byte(cfg.GoogleCredenciais))
		if err != nil {
			return err
		}
		opcoes.Sincronizador = sincronizacao.Novo(pool, leitor, time.Now)
		agendador, pararAgendador := context.WithCancel(ctx)
		var wg sync.WaitGroup
		wg.Go(func() { opcoes.Sincronizador.Agendar(agendador, 5*time.Minute) })
		// Roda antes de pool.Close: espera a execução em andamento parar.
		defer func() { pararAgendador(); wg.Wait() }()
	} else {
		slog.Warn("sincronização desligada: GOOGLE_CREDENTIALS_BASE64 não definida")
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

func criarUsuario(ctx context.Context, usuarios *auth.Usuarios, args []string) error {
	fs := flag.NewFlagSet("criar-usuario", flag.ContinueOnError)
	email := fs.String("email", "", "e-mail de login")
	nome := fs.String("nome", "", "nome do usuário")
	if err := fs.Parse(args); err != nil {
		return err
	}
	senha, err := lerSenha()
	if err != nil {
		return err
	}
	if err := usuarios.Criar(ctx, *email, *nome, senha); err != nil {
		return err
	}
	fmt.Println("Usuário criado.")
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
