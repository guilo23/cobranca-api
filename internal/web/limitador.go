package web

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// limitador conta tentativas por chave numa janela deslizante. Fica em
// memória: a aplicação roda numa instância só.
type limitador struct {
	mu        sync.Mutex
	maximo    int
	janela    time.Duration
	agora     func() time.Time
	tentativa map[string][]time.Time
}

func novoLimitador(maximo int, janela time.Duration, agora func() time.Time) *limitador {
	return &limitador{maximo: maximo, janela: janela, agora: agora, tentativa: map[string][]time.Time{}}
}

// permitir registra uma tentativa para todas as chaves, se nenhuma estiver no
// limite. Recusada, nada é registrado.
func (l *limitador) permitir(chaves ...string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	agora := l.agora()
	corte := agora.Add(-l.janela)
	recentes := func(chave string) []time.Time {
		ts := l.tentativa[chave]
		i := 0
		for i < len(ts) && !ts[i].After(corte) {
			i++
		}
		return ts[i:]
	}
	for _, c := range chaves {
		if len(recentes(c)) >= l.maximo {
			return false
		}
	}
	for _, c := range chaves {
		l.tentativa[c] = append(recentes(c), agora)
	}
	// Faxina ocasional, para o mapa não crescer sem fim.
	if len(l.tentativa) > 10_000 {
		for c := range l.tentativa {
			if len(recentes(c)) == 0 {
				delete(l.tentativa, c)
			}
		}
	}
	return true
}

// devolver desfaz a tentativa mais recente da chave: a que não deve contar.
func (l *limitador) devolver(chave string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ts := l.tentativa[chave]; len(ts) > 1 {
		l.tentativa[chave] = ts[:len(ts)-1]
	} else {
		delete(l.tentativa, chave)
	}
}

// ipDoVisitante usa o último item de X-Forwarded-For só atrás de proxy
// reverso; sem proxy, o cabeçalho poderia ser forjado.
func ipDoVisitante(r *http.Request, proxyReverso bool) string {
	if proxyReverso {
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			partes := strings.Split(xff[len(xff)-1], ",")
			if ip := strings.TrimSpace(partes[len(partes)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
