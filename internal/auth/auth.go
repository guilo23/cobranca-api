// Package auth cuida dos usuários do painel e das senhas.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrCredenciais  = errors.New("e-mail ou senha inválidos")
	ErrEmail        = errors.New("e-mail inválido")
	ErrNome         = errors.New("informe o nome")
	ErrSenhaCurta   = errors.New("a senha precisa ter pelo menos 8 caracteres")
	ErrSenhaLonga   = errors.New("a senha pode ter no máximo 72 bytes")
	ErrEmailEmUso   = errors.New("já existe um usuário com esse e-mail")
	hashFicticio, _ = bcrypt.GenerateFromPassword([]byte("senha-ficticia"), bcrypt.DefaultCost)
)

type Usuarios struct{ pool *pgxpool.Pool }

func Novo(pool *pgxpool.Pool) *Usuarios { return &Usuarios{pool} }

func normalizar(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// Criar cadastra um usuário do painel.
func (u *Usuarios) Criar(ctx context.Context, email, nome, senha string) error {
	email, nome = normalizar(email), strings.TrimSpace(nome)
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
		return ErrEmail
	}
	if nome == "" {
		return ErrNome
	}
	if len([]rune(senha)) < 8 {
		return ErrSenhaCurta
	}
	if len(senha) > 72 {
		return ErrSenhaLonga
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(senha), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("gerar hash: %w", err)
	}
	_, err = u.pool.Exec(ctx,
		"INSERT INTO usuarios (email, nome, senha_hash) VALUES ($1, $2, $3)", email, nome, string(hash))
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrEmailEmUso
	}
	return err
}

// Autenticar devolve o id do usuário ou ErrCredenciais.
func (u *Usuarios) Autenticar(ctx context.Context, email, senha string) (int64, error) {
	var (
		id   int64
		hash string
	)
	err := u.pool.QueryRow(ctx,
		"SELECT id, senha_hash FROM usuarios WHERE email = $1", normalizar(email)).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		// Compara mesmo assim para o tempo de resposta não revelar quem existe.
		_ = bcrypt.CompareHashAndPassword(hashFicticio, []byte(senha))
		return 0, ErrCredenciais
	}
	if err != nil {
		return 0, fmt.Errorf("buscar usuário: %w", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(senha)) != nil {
		return 0, ErrCredenciais
	}
	return id, nil
}
