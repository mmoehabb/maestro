package launcher

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func launcherPost(l *Launcher, path, token string) int {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(url.Values{"token": {token}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	l.ServeHTTP(w, r)
	// Match Wails' fallback when a handler did not commit a response.
	w.WriteHeader(http.StatusNotImplemented)
	return w.Code
}

func TestStaleConnectPreservesAutoHostSettings(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"version":"maestro dev"}`))
	}))
	defer remote.Close()

	first := newLauncher(t)
	stale := New(first.paths)
	if !first.updateSettings(func(p *settings) {
		p.AutoHost, p.AutoTerminal, p.AutoDesktop = true, true, true
	}) {
		t.Fatal("could not enable auto-host")
	}
	form := url.Values{"mode": {"connect"}, "url": {remote.URL}, "token": {stale.token}}
	submit(t, stale, form, http.StatusOK)
	if got := New(first.paths).prefs; !got.AutoHost || !got.AutoTerminal || !got.AutoDesktop {
		t.Fatalf("stale Connect lost auto-host settings: %+v", got)
	}
	if err := stale.Reset(); err != nil {
		t.Fatal(err)
	}
	if launcherPost(first, "/disable", first.token) != http.StatusOK {
		t.Fatal("disable failed")
	}
	if got := New(first.paths).prefs; got.URL != remote.URL || got.AutoHost {
		t.Fatalf("disable overwrote connection settings: %+v", got)
	}
	// The hidden Host controls can still be checked in a Connect submission.
	form.Set("token", stale.token)
	form.Set("auto", "on")
	submit(t, stale, form, http.StatusOK)
	for _, got := range []settings{stale.prefs, New(first.paths).prefs} {
		if got.AutoHost || got.AutoTerminal || got.AutoDesktop || got.URL != remote.URL {
			t.Fatalf("stale Connect overwrote preferences: %+v", got)
		}
	}
}

func TestAutoHost(t *testing.T) {
	l := newLauncher(t)
	var calls []string
	l.run = func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return []byte("100.64.1.2\n"), nil
	}
	if launcherPost(l, "/tailscale", "wrong") != http.StatusForbidden || launcherPost(l, "/tailscale", l.token) != http.StatusOK || strings.Join(calls, ",") != "up,ip -4" || l.resolved != "100.64.1.2" {
		t.Fatal(calls, l.resolved)
	}
	// Substitute a bindable address for the fake tailnet address.
	l.resolved = "127.0.0.1"
	port := freePort(t)
	dest := submit(t, l, url.Values{"token": {l.token}, "mode": {"host"}, "auto": {"on"}, "terminal": {"on"}, "port": {port}}, http.StatusOK)
	if !dest.AuthRequired || dest.URL != "http://127.0.0.1:"+port {
		t.Fatal("wrong host or authentication")
	}
	next := New(l.paths)
	if !next.prefs.AutoTerminal || next.prefs.Port != port {
		t.Fatal(next.prefs)
	}
	for _, want := range []string{"true", "false"} {
		w := httptest.NewRecorder()
		next.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if !strings.Contains(w.Body.String(), `data-startup="`+want+`"`) {
			t.Fatal(w.Body.String())
		}
		if err := next.Reset(); err != nil {
			t.Fatal(err)
		}
	}
	if launcherPost(next, "/disable", next.token) != http.StatusOK || New(l.paths).prefs.AutoHost {
		t.Fatal("auto-host still enabled")
	}
}

func TestTailscaleFailure(t *testing.T) {
	for _, e := range []error{exec.ErrNotFound, os.ErrPermission, nil} {
		l := newLauncher(t)
		l.run = func(context.Context, ...string) ([]byte, error) { return []byte("0.0.0.0"), e }
		if launcherPost(l, "/tailscale", l.token) != http.StatusBadRequest || l.resolved != "" {
			t.Fatal("unexpected success")
		}
	}
}

func TestResetCancelsTailscale(t *testing.T) {
	l := newLauncher(t)
	started := make(chan struct{})
	l.run = func(ctx context.Context, _ ...string) ([]byte, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	done := make(chan int, 1)
	go func() { done <- launcherPost(l, "/tailscale", l.token) }()
	<-started
	if err := l.Reset(); err != nil {
		t.Fatal(err)
	}
	if <-done != http.StatusConflict {
		t.Fatal("stale request accepted")
	}
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	_ = ln.Close()
	return port
}
