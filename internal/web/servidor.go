// Package web expõe o painel: rotas, sessão e telas.
package web

import (
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/alexedwards/scs/pgxstore"
	"github.com/alexedwards/scs/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/guilo23/cobranca-api/internal/alerta"
	"github.com/guilo23/cobranca-api/internal/aprovacao"
	"github.com/guilo23/cobranca-api/internal/auth"
	"github.com/guilo23/cobranca-api/internal/cobranca"
	"github.com/guilo23/cobranca-api/internal/compra"
	"github.com/guilo23/cobranca-api/internal/evento"
	"github.com/guilo23/cobranca-api/internal/ingresso"
	"github.com/guilo23/cobranca-api/internal/pagbank"
	"github.com/guilo23/cobranca-api/internal/venda"
	"github.com/guilo23/cobranca-api/internal/visao"
)

//go:embed static
var estaticos embed.FS

const (
	chaveUsuario = "usuario_id"
	chaveVersao  = "versao_sessao"
	chaveAviso   = "aviso"
	chaveRecusa  = "recusa"
	chaveLink    = "link"
	duracao      = 12 * time.Hour
	// Envios do formulário de compra por hora, por IP e por link.
	enviosPorHora = 10
	// Senhas erradas no login, por IP, a cada janelaDoLogin.
	errosDeLogin  = 10
	janelaDoLogin = 15 * time.Minute
	// Quanto o health check espera pelo banco.
	esperaDaSaude = 2 * time.Second
)

type Servidor struct {
	usuarios  *auth.Usuarios
	eventos   *evento.Servico
	vendas    *aprovacao.Servico
	cobranca  *cobranca.Servico
	compra    *compra.Servico
	ingressos *ingresso.Servico
	visao     *visao.Servico
	sessoes   *scs.SessionManager
	store     *pgxstore.PostgresStore
	pool      *pgxpool.Pool
	links     bool // mostra o link do formulário no painel e no log
	envios    *limitador
	logins    *limitador
	proxy     bool
	publica   string // URL_PUBLICA, para montar o link de compra
}

type Opcoes struct {
	CookieSecure bool
	MostrarLinks bool
	PagBank      pagbank.Cliente // nil: pagamento indisponível
	URLPublica   string
	ProxyReverso bool
}

// Novo monta o servidor. Chame Fechar ao encerrar.
func Novo(pool *pgxpool.Pool, op Opcoes) *Servidor {
	store := pgxstore.New(pool)
	sessoes := scs.New()
	sessoes.Store = store
	sessoes.Lifetime = duracao
	sessoes.Cookie.HttpOnly = true
	sessoes.Cookie.SameSite = http.SameSiteLaxMode
	sessoes.Cookie.Secure = op.CookieSecure
	return &Servidor{
		usuarios:  auth.Novo(pool),
		eventos:   evento.Novo(pool, time.Now),
		vendas:    aprovacao.Novo(pool, time.Now),
		cobranca:  cobranca.Novo(pool, op.PagBank, time.Now, op.URLPublica),
		compra:    compra.Novo(pool, time.Now),
		ingressos: ingresso.Novo(pool, time.Now),
		visao:     visao.Novo(pool),
		sessoes:   sessoes,
		store:     store,
		pool:      pool,
		links:     op.MostrarLinks,
		envios:    novoLimitador(enviosPorHora, time.Hour, time.Now),
		logins:    novoLimitador(errosDeLogin, janelaDoLogin, time.Now),
		proxy:     op.ProxyReverso,
		publica:   op.URLPublica,
	}
}

// Fechar para a limpeza periódica de sessões.
func (s *Servidor) Fechar() { s.store.StopCleanup() }

// acesso diz quem usa uma rota. O valor zero é o mais restrito.
type acesso int

const (
	soAdmin acesso = iota
	logados        // admin e portaria
	todos          // sem login
)

type rota struct {
	padrao  string
	acesso  acesso
	handler http.HandlerFunc
}

// rotas é a lista única de rotas. Só a portaria e o que o comprador usa saem
// do soAdmin.
func (s *Servidor) rotas() []rota {
	return []rota{
		{"GET /static/", todos, servirEstaticos},
		{"GET /saude", todos, s.saude},
		{"GET /login", todos, s.telaLogin},
		{"POST /login", todos, s.entrar},
		// Do comprador; protegidas pelo token do link.
		{"GET /comprar/{token}", todos, s.telaCompra},
		{"POST /comprar/{token}", todos, s.enviarCompra},
		{"GET /formulario/{token}", todos, s.telaFormulario},
		{"POST /formulario/{token}", todos, s.enviarFormulario},
		{"GET /pagar/{token}", todos, s.telaPagar},
		{"GET /pagar/{token}/qr.png", todos, s.imagemQR},
		// Do PagBank; exige assinatura válida.
		{"POST /api/pagbank", todos, s.webhookPagBank},
		{"POST /logout", logados, s.sair},
		{"GET /{$}", logados, s.telaInicial},
		{"GET /portaria", logados, s.telaPortaria},
		{"GET /portaria/{id}", logados, s.telaLeitor},
		{"POST /portaria/{id}/consultar", logados, s.consultarEntrada},
		{"POST /portaria/{id}/entrada", logados, s.registrarEntrada},
		{"GET /eventos", soAdmin, s.listarEventos},
		{"GET /eventos/novo", soAdmin, s.telaNovoEvento},
		{"POST /eventos", soAdmin, s.criarEvento},
		{"GET /eventos/{id}", soAdmin, s.detalharEvento},
		{"GET /eventos/{id}/editar", soAdmin, s.telaEditarEvento},
		{"GET /eventos/{id}/links", soAdmin, s.telaHistoricoDeLinks},
		{"GET /eventos/{id}/links/novo", soAdmin, s.telaNovoLink},
		{"POST /eventos/{id}", soAdmin, s.atualizarEvento},
		{"POST /eventos/{id}/publicar", soAdmin, s.publicarEvento},
		{"POST /eventos/{id}/rascunho", soAdmin, s.despublicarEvento},
		{"POST /eventos/{id}/links", soAdmin, s.gerarLinkDeCompra},
		{"GET /eventos/{id}/extras", soAdmin, s.telaLiberarExtras},
		{"POST /eventos/{id}/extras/liberar", soAdmin, s.liberarExtras},
		{"POST /eventos/{id}/extras/programar", soAdmin, s.programarLiberacao},
		{"POST /eventos/{id}/extras/cancelar", soAdmin, s.cancelarLiberacao},
		{"POST /links/{id}/revogar", soAdmin, s.revogarLinkDeCompra},
		{"POST /vendas/{id}/link-de-extras", soAdmin, s.gerarLinkDeExtras},
		{"GET /vendas", soAdmin, s.telaVendas},
		{"GET /vendas.csv", soAdmin, s.exportarVendas},
		{"GET /vendas/{id}", soAdmin, s.telaVenda},
		{"GET /vendas/{id}/email", soAdmin, s.telaCorrigirEmail},
		{"POST /vendas/{id}/email", soAdmin, s.corrigirEmail},
		{"GET /pagamentos/{id}/reembolso", soAdmin, s.telaReembolso},
		{"POST /pagamentos/{id}/reembolso", soAdmin, s.registrarReembolso},
		{"GET /pagamentos/{id}/quitar", soAdmin, s.telaAceitar},
		{"POST /pagamentos/{id}/quitar", soAdmin, s.aceitarPagamento},
		{"GET /inadimplentes", soAdmin, s.telaInadimplentes},
		{"GET /alertas", soAdmin, s.telaAlertas},
		{"POST /alertas/{id}/resolver", soAdmin, s.resolverAlerta},
		{"GET /aprovacoes", soAdmin, s.telaAprovacoes},
		{"POST /vendas/{id}/aprovar", soAdmin, s.aprovarVenda},
		{"POST /vendas/{id}/rejeitar", soAdmin, s.rejeitarVenda},
		{"GET /cobrancas", soAdmin, s.telaCobrancas},
		{"POST /vendas/{id}/reenviar-formulario", soAdmin, s.reenviarFormulario},
		{"GET /vendas/{id}/expirar", soAdmin, s.telaExpirar},
		{"POST /vendas/{id}/expirar", soAdmin, s.expirarVenda},
		{"GET /vendas/{id}/cancelar", soAdmin, s.telaCancelar},
		{"POST /vendas/{id}/cancelar", soAdmin, s.cancelarVenda},
		{"POST /vendas/{id}/link-pagamento", soAdmin, s.novoLinkPagamento},
		{"POST /vendas/{id}/liberar-entrada", soAdmin, s.liberarEntrada},
		{"GET /vendas/{id}/ingressos", soAdmin, s.telaIngressos},
		{"POST /vendas/{id}/ingressos/reenviar", soAdmin, s.reenviarIngressos},
		{"GET /vendas/{id}/titulares/{titular}", soAdmin, s.telaCorrigirTitular},
		{"POST /vendas/{id}/titulares/{titular}", soAdmin, s.corrigirTitular},
		{"GET /ingressos/{id}/pdf", soAdmin, s.baixarIngresso},
		{"GET /ingressos/{id}/desfazer", soAdmin, s.telaDesfazerEntrada},
		{"POST /ingressos/{id}/desfazer", soAdmin, s.desfazerEntrada},
		{"POST /eventos/{id}/reenviar-ingressos", soAdmin, s.reenviarDesatualizados},
		{"GET /eventos/{id}/lista-da-portaria", soAdmin, s.baixarListaDaPortaria},
	}
}

// Handler devolve a aplicação completa, já com os middlewares.
func (s *Servidor) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, r := range s.rotas() {
		if r.acesso == todos {
			mux.Handle(r.padrao, r.handler)
		} else {
			mux.Handle(r.padrao, s.exigirLogin(r.acesso, r.handler))
		}
	}
	protegido := http.NewCrossOriginProtection().Handler(s.sessoes.LoadAndSave(mux))
	return cabecalhos(http.MaxBytesHandler(protegido, 64<<10))
}

func cabecalhos(prox http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		prox.ServeHTTP(w, r)
	})
}

// servirEstaticos manda o resumo do arquivo como ETag: os embutidos não têm
// data, e sem ele o navegador baixaria a fonte e o CSS de novo a cada página.
func servirEstaticos(w http.ResponseWriter, r *http.Request) {
	if etag, ok := etags()[strings.TrimPrefix(r.URL.Path, "/")]; ok {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "no-cache") // guarda, mas confere antes de usar
	}
	http.FileServerFS(estaticos).ServeHTTP(w, r)
}

var etags = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	err := fs.WalkDir(estaticos, "static", func(nome string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := estaticos.ReadFile(nome)
		m[nome] = fmt.Sprintf(`"%x"`, sha256.Sum256(b))
		return err
	})
	if err != nil {
		panic(err) // os arquivos estão no binário
	}
	return m
})

type chaveDoContexto struct{}

// quemPede é o que exigirLogin guarda para os handlers e para o menu.
type quemPede struct {
	usuario auth.Usuario
	pagina  string
}

// usuarioDe devolve quem fez a requisição. Só existe depois de exigirLogin.
func usuarioDe(r *http.Request) auth.Usuario { return usuarioDoContexto(r.Context()) }

func usuarioDoContexto(ctx context.Context) auth.Usuario {
	q, _ := ctx.Value(chaveDoContexto{}).(quemPede)
	return q.usuario
}

// paginaDe devolve o caminho pedido, para o menu marcar a página atual.
func paginaDe(ctx context.Context) string {
	q, _ := ctx.Value(chaveDoContexto{}).(quemPede)
	return q.pagina
}

// exigirLogin lê o usuário no banco a cada requisição: papel novo, senha
// trocada e usuário desativado valem na hora.
func (s *Servidor) exigirLogin(a acesso, prox http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		w.Header().Set("Cache-Control", "no-store")
		id := s.sessoes.GetInt64(ctx, chaveUsuario)
		if id == 0 {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		us, achou, err := s.usuarios.Obter(ctx, id)
		if err != nil {
			falha(w, r, err)
			return
		}
		if !achou || us.Versao != s.sessoes.GetInt(ctx, chaveVersao) {
			if err := s.sessoes.Destroy(ctx); err != nil {
				falha(w, r, err)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if us.Papel != auth.Admin && a != logados {
			render(w, r, http.StatusForbidden, paginaSemAcesso())
			return
		}
		prox.ServeHTTP(w, r.WithContext(context.WithValue(ctx, chaveDoContexto{}, quemPede{us, r.URL.Path})))
	})
}

// inicio é a primeira página de cada papel.
func inicio(p auth.Papel) string {
	if p == auth.Admin {
		return "/"
	}
	return "/portaria"
}

func render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil {
		slog.Error("renderizar", "rota", r.URL.Path, "erro", err)
	}
}

func falha(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, evento.ErrNaoEncontrado) || errors.Is(err, aprovacao.ErrNaoEncontrada) ||
		errors.Is(err, ingresso.ErrNaoEncontrado) || errors.Is(err, visao.ErrNaoEncontrada) ||
		errors.Is(err, cobranca.ErrNaoEncontrado) || errors.Is(err, alerta.ErrNaoEncontrado) {
		http.NotFound(w, r)
		return
	}
	slog.Error("requisição", "rota", r.URL.Path, "erro", err)
	http.Error(w, "Erro interno. Tente novamente.", http.StatusInternalServerError)
}

// saude responde ao health check: 200 com o banco respondendo, senão 503. O
// motivo vai só para o log.
func (s *Servidor) saude(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancelar := context.WithTimeout(r.Context(), esperaDaSaude)
	defer cancelar()
	if err := s.pool.Ping(ctx); err != nil {
		slog.Error("health check", "erro", err)
		http.Error(w, "indisponível", http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok\n"))
}

func (s *Servidor) telaLogin(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, paginaLogin("", ""))
}

func (s *Servidor) entrar(w http.ResponseWriter, r *http.Request) {
	email := r.PostFormValue("email")
	// A tentativa conta antes de conferir a senha, para tentativas simultâneas
	// não passarem do limite, e é devolvida se a senha não estava errada. Não há
	// limite por e-mail: qualquer um poderia trancar a conta do admin.
	ip := ipDoVisitante(r, s.proxy)
	if !s.logins.permitir(ip) {
		render(w, r, http.StatusTooManyRequests, paginaLogin(email, "Muitas tentativas. Tente mais tarde."))
		return
	}
	us, err := s.usuarios.Autenticar(r.Context(), email, r.PostFormValue("senha"))
	if errors.Is(err, auth.ErrCredenciais) {
		render(w, r, http.StatusUnauthorized, paginaLogin(email, "E-mail ou senha inválidos."))
		return
	}
	s.logins.devolver(ip)
	if err != nil {
		falha(w, r, err)
		return
	}
	// Troca o token no login para evitar fixação de sessão.
	if err := s.sessoes.RenewToken(r.Context()); err != nil {
		falha(w, r, err)
		return
	}
	s.sessoes.Put(r.Context(), chaveUsuario, us.ID)
	s.sessoes.Put(r.Context(), chaveVersao, us.Versao)
	http.Redirect(w, r, inicio(us.Papel), http.StatusSeeOther)
}

func (s *Servidor) sair(w http.ResponseWriter, r *http.Request) {
	if err := s.sessoes.Destroy(r.Context()); err != nil {
		falha(w, r, err)
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Servidor) listarEventos(w http.ResponseWriter, r *http.Request) {
	eventos, err := s.eventos.Listar(r.Context())
	if err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaLista(eventos))
}

func (s *Servidor) telaNovoEvento(w http.ResponseWriter, r *http.Request) {
	render(w, r, http.StatusOK, paginaNovo(evento.Formulario{}, nil))
}

func lerFormulario(r *http.Request) evento.Formulario {
	v := r.PostFormValue
	return evento.Formulario{
		Nome: v("nome"), Descricao: v("descricao"), Data: v("data"), Local: v("local"),
		PrecoPacote: v("preco_pacote"), IngressosNoPacote: v("ingressos_no_pacote"), PrecoExtra: v("preco_extra"),
		Capacidade: v("capacidade"), LimitePorComprador: v("limite_por_comprador"),
		VendasInicio: v("vendas_inicio"), VendasFim: v("vendas_fim"),
	}
}

func (s *Servidor) criarEvento(w http.ResponseWriter, r *http.Request) {
	f := lerFormulario(r)
	id, err := s.eventos.Criar(r.Context(), f)
	var erros evento.Erros
	if errors.As(err, &erros) {
		render(w, r, http.StatusUnprocessableEntity, paginaNovo(f, erros))
		return
	}
	if err != nil {
		falha(w, r, err)
		return
	}
	s.concluir(w, r, id, "Evento criado como rascunho.")
}

// concluir guarda o aviso e redireciona, para recarregar a página não reenviar.
func (s *Servidor) concluir(w http.ResponseWriter, r *http.Request, id int64, aviso string) {
	s.sessoes.Put(r.Context(), chaveAviso, aviso)
	http.Redirect(w, r, "/eventos/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

// eventoDaRota carrega o evento do {id}; responde o erro e devolve false se falhar.
func (s *Servidor) eventoDaRota(w http.ResponseWriter, r *http.Request) (evento.Evento, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return evento.Evento{}, false
	}
	e, err := s.eventos.Obter(r.Context(), id)
	if err != nil {
		falha(w, r, err)
		return evento.Evento{}, false
	}
	return e, true
}

// detalharEvento mostra os dados do evento, os botões e o resumo de ocupação e
// valores.
func (s *Servidor) detalharEvento(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	antigos, err := venda.PDFsDesatualizados(r.Context(), s.pool, e.ID)
	if err != nil {
		falha(w, r, err)
		return
	}
	resumo, err := s.visao.ResumirEvento(r.Context(), e.ID)
	if err != nil {
		falha(w, r, err)
		return
	}
	recebido := lerPeriodo(r, time.Now())
	recebido.Acao = caminho(e.ID, "")
	if err := recebido.carregar(r.Context(), s.visao, e.ID); err != nil {
		falha(w, r, err)
		return
	}
	render(w, r, http.StatusOK, paginaEvento(e, resumo, recebido, antigos, podeLiberar(e, resumo), s.lerRecados(r)))
}

func (s *Servidor) telaEditarEvento(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	render(w, r, http.StatusOK, paginaEditar(e, e.ParaFormulario(), nil))
}

func (s *Servidor) atualizarEvento(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	f := lerFormulario(r)
	err := s.eventos.Atualizar(r.Context(), e.ID, f)
	aviso := "Alterações salvas."
	if err == nil && e.LiberarExtrasDias != nil {
		novo, err := s.eventos.Obter(r.Context(), e.ID)
		if err != nil {
			falha(w, r, err)
			return
		}
		if novo.LiberarExtrasDias == nil && novo.ExtrasLiberadosEm == nil {
			aviso += " A liberação programada dos extras foi cancelada: com a data nova, a hora dela já teria passado."
		}
	}
	s.responder(w, r, e, f, err, aviso)
}

func (s *Servidor) publicarEvento(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	s.responder(w, r, e, e.ParaFormulario(), s.eventos.Publicar(r.Context(), e.ID), "Evento publicado.")
}

func (s *Servidor) despublicarEvento(w http.ResponseWriter, r *http.Request) {
	e, ok := s.eventoDaRota(w, r)
	if !ok {
		return
	}
	s.responder(w, r, e, e.ParaFormulario(), s.eventos.VoltarParaRascunho(r.Context(), e.ID), "Evento voltou para rascunho.")
}

func (s *Servidor) responder(w http.ResponseWriter, r *http.Request, e evento.Evento, f evento.Formulario, err error, aviso string) {
	// Erro de validação (ao salvar ou ao publicar incompleto): a edição, com
	// os campos marcados.
	var erros evento.Erros
	if errors.As(err, &erros) {
		render(w, r, http.StatusUnprocessableEntity, paginaEditar(e, f, erros))
		return
	}
	if err != nil {
		falha(w, r, err)
		return
	}
	s.concluir(w, r, e.ID, aviso)
}
