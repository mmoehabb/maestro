package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestGeneratePassword(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-hjkmnp-tv-z-]{19}$`)
	seen := map[string]bool{}
	for i := 0; i < 32; i++ {
		password, err := GeneratePassword()
		if err != nil {
			t.Fatal(err)
		}
		if !pattern.MatchString(password) {
			t.Fatalf("unexpected password format %q", password)
		}
		if seen[password] {
			t.Fatalf("duplicate password %q", password)
		}
		seen[password] = true
	}
}

func TestIsLoopbackHost(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1":   true,
		"127.8.8.8":   true,
		"::1":         true,
		"localhost":   true,
		"LOCALHOST":   true,
		"0.0.0.0":     false,
		"::":          false,
		"":            false,
		"10.1.2.3":    false,
		"192.168.0.5": false,
	}
	for host, want := range cases {
		if got := IsLoopbackHost(host); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestAuthSessionsAndLogin(t *testing.T) {
	a := newAuth(true, "secret")
	if a.verify("secret") != true || a.verify("wrong") {
		t.Fatalf("verify failed")
	}

	// Login sets a usable session cookie.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"secret"}`))
	req.Header.Set("Origin", "http://"+req.Host)
	a.login(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("login status %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Value == "" {
		t.Fatalf("no session cookie: %v", cookies)
	}

	authed := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	authed.AddCookie(cookies[0])
	if !a.allow(authed) {
		t.Fatal("session cookie rejected")
	}

	// Expired sessions stop working.
	a.mu.Lock()
	a.sessions[cookies[0].Value].expiry = a.now().Add(-time.Second)
	a.mu.Unlock()
	if a.allow(authed) {
		t.Fatal("expired session accepted")
	}

	// Cross-origin state changes are rejected before authentication matters.
	foreign := httptest.NewRequest(http.MethodPost, "/api/projects", nil)
	foreign.Header.Set("Origin", "http://evil.example")
	if err := a.origin(foreign); err == nil {
		t.Fatal("cross-origin request accepted")
	}
	if err := a.origin(authed); err != nil {
		t.Fatalf("same-origin request rejected: %v", err)
	}
}

func TestLoginRateLimit(t *testing.T) {
	a := newAuth(true, "secret")
	ip := "203.0.113.9"
	for i := 0; i < maxLoginAttempts; i++ {
		if a.rateLimited(ip) {
			t.Fatalf("rate limited after %d attempts", i)
		}
		a.record(ip)
	}
	if !a.rateLimited(ip) {
		t.Fatal("rate limit not enforced")
	}
	other := "203.0.113.10"
	if a.rateLimited(other) {
		t.Fatal("rate limit leaked across clients")
	}
}
