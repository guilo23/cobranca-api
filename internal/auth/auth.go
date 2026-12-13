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
	ErrPapel        = errors.New("o papel deve ser admin ou portaria")
	ErrDesconhecido = errors.New("não há usuário com esse e-mail")
	hashFicticio, _ = bcrypt.GenerateFromPassword([]byte("senha-ficticia"), bcrypt.DefaultCost)
)

// Papel diz o que o usuário acessa.
type Papel string

const (
	Admin    Papel = "admin"    // o painel inteiro e a portaria
	Portaria Papel = "portaria" // só o leitor de QR e a busca por CPF
)

// Usuario é quem está usando o sistema.
type Usuario struct {
	ID    int64
	Nome  string
	Papel Papel
	// Versao muda quando as sessões abertas deixam de valer.
	Versao int
}

type Usuarios struct{ pool *pgxpool.Pool }

func Novo(pool *pgxpool.Pool) *Usuarios { return &Usuarios{pool} }

func normalizar(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// Criar cadastra um usuário do painel.
func (u *Usuarios) Criar(ctx context.Context, email, nome, senha string, papel Papel) error {
	email, nome = normalizar(email), strings.TrimSpace(nome)
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
		return ErrEmail
	}
	if nome == "" {
		return ErrNome
	}
	if papel != Admin && papel != Portaria {
		return ErrPapel
	}
	hash, err := gerarHash(senha)
	if err != nil {
		return err
	}
	_, err = u.pool.Exec(ctx, "INSERT INTO usuarios (email, nome, senha_hash, papel) VALUES ($1, $2, $3, $4)",
		email, nome, hash, papel)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrEmailEmUso
	}
	return err
}

func gerarHash(senha string) (string, error) {
	if len([]rune(senha)) < 8 {
		return "", ErrSenhaCurta
	}
	if len(senha) > 72 {
		return "", ErrSenhaLonga
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(senha), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("gerar hash: %w", err)
	}
	return string(hash), nil
}

// TrocarSenha define outra senha e encerra as sessões abertas.
func (u *Usuarios) TrocarSenha(ctx context.Context, email, senha string) error {
	hash, err := gerarHash(senha)
	if err != nil {
		return err
	}
	return u.mudar(ctx, "senha_hash = $2", normalizar(email), hash)
}

// Desativar impede o login e encerra as sessões abertas.
func (u *Usuarios) Desativar(ctx context.Context, email string) error {
	return u.mudar(ctx, "desativado_em = coalesce(desativado_em, now())", normalizar(email))
}

// Reativar devolve o acesso, com a senha de antes.
func (u *Usuarios) Reativar(ctx context.Context, email string) error {
	return u.mudar(ctx, "desativado_em = NULL", normalizar(email))
}

func (u *Usuarios) mudar(ctx context.Context, campo string, args ...any) error {
	tag, err := u.pool.Exec(ctx, "UPDATE usuarios SET versao_sessao = versao_sessao + 1, "+campo+" WHERE email = $1", args...)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrDesconhecido
	}
	return err
}

// Obter devolve um usuário ativo; achou é falso se não existir ou estiver desativado.
func (u *Usuarios) Obter(ctx context.Context, id int64) (us Usuario, achou bool, err error) {
	err = u.pool.QueryRow(ctx, "SELECT id, nome, papel, versao_sessao FROM usuarios WHERE id = $1 AND desativado_em IS NULL",
		id).Scan(&us.ID, &us.Nome, &us.Papel, &us.Versao)
	if errors.Is(err, pgx.ErrNoRows) {
		return Usuario{}, false, nil
	}
	return us, err == nil, err
}

// Autenticar devolve o usuário ou ErrCredenciais.
func (u *Usuarios) Autenticar(ctx context.Context, email, senha string) (Usuario, error) {
	var us Usuario
	var hash string
	err := u.pool.QueryRow(ctx, `SELECT id, nome, papel, versao_sessao, senha_hash FROM usuarios
		WHERE email = $1 AND desativado_em IS NULL`, normalizar(email)).Scan(&us.ID, &us.Nome, &us.Papel, &us.Versao, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		// Compara mesmo assim para o tempo de resposta não revelar quem existe.
		_ = bcrypt.CompareHashAndPassword(hashFicticio, []byte(senha))
		return Usuario{}, ErrCredenciais
	}
	if err != nil {
		return Usuario{}, fmt.Errorf("buscar usuário: %w", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(senha)) != nil {
		return Usuario{}, ErrCredenciais
	}
	return us, nil
}
