package launcher

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"runtime"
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
	wantCalls := "tailscale up,tailscale ip -4"
	if runtime.GOOS == "linux" {
		wantCalls = "tailscale status --json," + wantCalls
	}
	if launcherPost(l, "/tailscale", "wrong") != http.StatusForbidden || launcherPost(l, "/tailscale", l.token) != http.StatusOK || strings.Join(calls, ",") != wantCalls || l.resolved != "100.64.1.2" {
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

func TestLinuxTailscale(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux authorization")
	}
	const status = "tailscale status --json"
	const up = "tailscale up"
	const auth = "/usr/bin/pkexec --disable-internal-agent /usr/bin/tailscale up"
	const ip = "tailscale ip -4"
	denied := &exec.ExitError{Stderr: []byte("Access denied: prefs write access denied")}
	canceled := exec.Command("/bin/sh", "-c", "exit 126").Run()
	for _, tc := range []struct {
		name, state               string
		statusErr, upErr, authErr error
		want                      []string
		message                   string
	}{
		{"connected", "Running", nil, nil, nil, []string{status, ip}, ""},
		{"operator", "Stopped", nil, nil, nil, []string{status, up, ip}, ""},
		{"authorized", "Stopped", nil, denied, nil, []string{status, up, auth, ip}, ""},
		{"canceled", "Stopped", nil, denied, canceled, []string{status, up, auth}, "canceled"},
		{"no agent", "Stopped", nil, denied, os.ErrPermission, []string{status, up, auth}, "sudo tailscale up"},
		{"no pkexec", "Stopped", nil, denied, exec.ErrNotFound, []string{status, up, auth}, "sudo tailscale up"},
		{"missing", "", exec.ErrNotFound, nil, nil, []string{status}, "install Tailscale"},
		{"service", "", os.ErrNotExist, nil, nil, []string{status}, "tailscaled"},
		{"login", "NeedsLogin", nil, nil, nil, []string{status}, "sign in"},
		{"approval", "NeedsMachineAuth", nil, nil, nil, []string{status}, "approve"},
		{"other failure", "Stopped", nil, &exec.ExitError{Stderr: []byte("connection refused")}, nil, []string{status, up}, "up failed"},
		{"timeout", "Stopped", nil, denied, nil, []string{status, up, auth}, "timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls []string
			got, err := resolve(ctx, func(_ context.Context, args ...string) ([]byte, error) {
				command := strings.Join(args, " ")
				calls = append(calls, command)
				switch command {
				case status:
					return []byte(`{"BackendState":"` + tc.state + `"}`), tc.statusErr
				case up:
					return nil, tc.upErr
				case auth:
					if tc.name == "timeout" {
						cancel()
					}
					return nil, tc.authErr
				case ip:
					return []byte("100.64.1.2"), nil
				default:
					t.Fatalf("unexpected command %s", command)
					return nil, nil
				}
			})
			if strings.Join(calls, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("calls %v, want %v", calls, tc.want)
			}
			if tc.message == "" {
				if err != nil || got != "100.64.1.2" {
					t.Fatal(got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.message) || got != "" {
				t.Fatal(got, err)
			}
		})
	}
}
