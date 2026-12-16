package web

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	PasswordEnv      = "MAESTRO_WEB_PASSWORD"
	sessionCookie    = "maestro_session"
	sessionTTL       = 7 * 24 * time.Hour
	maxLoginAttempts = 10
	loginWindow      = time.Minute
)

type authSession struct {
	expiry time.Time
	done   chan struct{}
}

type auth struct {
	required bool
	hash     [32]byte
	mu       sync.Mutex
	sessions map[string]*authSession
	attempts map[string][]time.Time
	now      func() time.Time
}

func newAuth(required bool, password string) *auth {
	a := &auth{required: required, sessions: map[string]*authSession{}, attempts: map[string][]time.Time{}, now: time.Now}
	if password != "" {
		a.hash = sha256.Sum256([]byte(password))
	}
	return a
}

// GeneratePassword returns a random passphrase for remote web access. The
// alphabet excludes look-alike characters and the value is grouped for typing.
func GeneratePassword() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate web password: %w", err)
	}
	const alphabet = "0123456789abcdefghjkmnpqrstvwxyz"
	var out strings.Builder
	for i, c := range buf {
		if i > 0 && i%5 == 0 {
			out.WriteByte('-')
		}
		out.WriteByte(alphabet[int(c)%len(alphabet)])
	}
	return out.String(), nil
}

// IsLoopbackHost reports whether every address the host resolves to is a
// loopback address. Unspecified or empty hosts listen on every interface and
// are never considered local.
func IsLoopbackHost(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if !ip.IsLoopback() {
			return false
		}
	}
	return true
}

// allow reports whether the request carries a live session. Live sessions are
// extended so active browsers stay signed in.
func (a *auth) allow(r *http.Request) bool {
	return a.session(r, true) != nil
}

func (a *auth) session(r *http.Request, renew bool) *authSession {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return nil
	}
	token, err := hex.DecodeString(cookie.Value)
	if err != nil || len(token) != 32 {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	session := a.sessions[cookie.Value]
	if session == nil {
		return nil
	}
	if !now.Before(session.expiry) {
		a.revokeLocked(cookie.Value)
		return nil
	}
	if renew {
		session.expiry = now.Add(sessionTTL)
	}
	return session
}

func (a *auth) revokeLocked(token string) {
	if session := a.sessions[token]; session != nil {
		close(session.done)
		delete(a.sessions, token)
	}
}

// origin rejects state-changing cross-site requests that cookies would
// otherwise authorize.
func (a *auth) origin(r *http.Request) error {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return nil
	}
	u, err := url.Parse(origin)
	if err != nil {
		return fmt.Errorf("invalid Origin header")
	}
	if u.Host != "" && u.Host == r.Host {
		return nil
	}
	return fmt.Errorf("cross-origin request rejected")
}

func (a *auth) login(w http.ResponseWriter, r *http.Request) {
	if !a.required {
		httpError(w, http.StatusBadRequest, "authentication is not enabled")
		return
	}
	if err := a.origin(r); err != nil {
		httpError(w, http.StatusForbidden, err.Error())
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ip := remoteIP(r)
	if a.rateLimited(ip) {
		httpError(w, http.StatusTooManyRequests, "too many attempts; try again in a minute")
		return
	}
	if !a.verify(body.Password) {
		a.record(ip)
		time.Sleep(200 * time.Millisecond)
		httpError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		httpError(w, http.StatusInternalServerError, "generate session: "+err.Error())
		return
	}
	value := hex.EncodeToString(token)
	a.mu.Lock()
	a.sessions[value] = &authSession{expiry: a.now().Add(sessionTTL), done: make(chan struct{})}
	a.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (a *auth) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		a.mu.Lock()
		a.revokeLocked(cookie.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (a *auth) verify(password string) bool {
	sum := sha256.Sum256([]byte(password))
	a.mu.Lock()
	defer a.mu.Unlock()
	return subtle.ConstantTimeCompare(sum[:], a.hash[:]) == 1
}

func (a *auth) rateLimited(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	recent := a.attempts[ip][:0]
	for _, at := range a.attempts[ip] {
		if now.Sub(at) < loginWindow {
			recent = append(recent, at)
		}
	}
	a.attempts[ip] = recent
	return len(recent) >= maxLoginAttempts
}

func (a *auth) record(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.attempts[ip] = append(a.attempts[ip], a.now())
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
