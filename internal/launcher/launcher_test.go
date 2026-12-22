package launcher

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/web"
)

func newLauncher(t *testing.T) *Launcher {
	t.Helper()
	l := New(config.Paths{DataDir: filepath.Join(t.TempDir(), "data")})
	t.Cleanup(func() {
		if err := l.Reset(); err != nil {
			t.Error(err)
		}
	})
	return l
}

func submit(t *testing.T, l *Launcher, form url.Values, status int) destination {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/launch", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	l.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("unexpected launch status %d, want %d", w.Code, status)
	}
	var dest destination
	if status == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &dest); err != nil {
			t.Fatal(err)
		}
	}
	return dest
}

func TestLauncherConnect(t *testing.T) {
	l := newLauncher(t)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			t.Errorf("unexpected probe %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"ok":true,"version":"maestro dev","auth_required":true}`))
	}))
	defer remote.Close()
	form := url.Values{"mode": {"connect"}, "url": {remote.URL + "/"}}
	submit(t, l, form, http.StatusForbidden)
	form.Set("token", l.token)
	dest := submit(t, l, form, http.StatusOK)
	if dest.URL != remote.URL || l.Shared() || dest.Password != "" {
		t.Fatal("connect must open the remote origin without starting a server")
	}
	submit(t, l, form, http.StatusForbidden)
	if err := l.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, err := connect(t.Context(), remote.URL); err != nil {
		t.Fatal(err)
	}
	if saved := New(l.paths).prefs; saved.URL != remote.URL || saved.Mode != "connect" {
		t.Fatal("missing saved connection")
	}
}

func TestLauncherRejectsInvalidServers(t *testing.T) {
	wrong := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer wrong.Close()
	for _, raw := range []string{"file:///tmp", "ftp://localhost", "https://user:pass@example.org", wrong.URL + "/path", wrong.URL + "?token=test", wrong.URL + "#token", wrong.URL} {
		if _, err := connect(t.Context(), raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestLauncherHost(t *testing.T) {
	for _, tc := range []struct {
		name, host, access string
	}{
		{"private", "127.0.0.1", ""},
		{"terminal", "127.0.0.1", "terminal"},
		{"desktop", "127.0.0.1", "desktop"},
		{"shared", "0.0.0.0", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(web.PasswordEnv, "")
			l := newLauncher(t)
			page := httptest.NewRecorder()
			l.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
			if !strings.Contains(page.Body.String(), l.token) || !strings.Contains(page.Body.String(), `name="mode" value="host"`) {
				t.Fatal("incomplete launcher page")
			}
			busy, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer busy.Close()
			_, port, _ := net.SplitHostPort(busy.Addr().String())
			form := url.Values{"token": {l.token}, "mode": {"host"}, "host": {"127.0.0.1"}, "port": {port}}
			submit(t, l, form, http.StatusBadRequest)
			_ = busy.Close()
			form.Set("host", tc.host)
			if tc.access != "" {
				form.Set(tc.access, "on")
			}
			dest := submit(t, l, form, http.StatusOK)
			shared := tc.host == "0.0.0.0"
			auth := shared || tc.access != ""
			if l.Shared() != shared || dest.AuthRequired != auth || (dest.Password != "") != auth || dest.URL != "http://127.0.0.1:"+port {
				t.Fatal("incorrect server address or authentication policy")
			}
			submit(t, l, form, http.StatusForbidden)
			body, err := os.ReadFile(l.settingsFile())
			if err != nil || auth && strings.Contains(string(body), dest.Password) {
				t.Fatal("bad launcher preferences or persisted credentials")
			}
			if saved := New(l.paths).prefs; saved.Mode != "host" || saved.Host != tc.host || saved.Port != port {
				t.Fatal("missing saved host settings")
			}
			// Both the webview and an independent client use the same server.
			client := newLauncher(t)
			submit(t, client, url.Values{"mode": {"connect"}, "url": {dest.URL}, "token": {client.token}}, http.StatusOK)
			if err := client.Reset(); err != nil {
				t.Fatal(err)
			}
			resp, err := http.Get(dest.URL + "/api/session")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var info map[string]bool
			if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || info["auth_required"] != auth || info["terminal_enabled"] != (tc.access == "terminal") || info["desktop_enabled"] != (tc.access == "desktop") {
				t.Fatal("session capabilities do not match the launcher")
			}
			if err := l.Reset(); err != nil {
				t.Fatal(err)
			}
			if _, err := connect(t.Context(), dest.URL); err == nil || l.Shared() {
				t.Fatal("server survived shutdown")
			}
		})
	}
}

type checkingBody struct {
	*strings.Reader
	check func()
}

func (b checkingBody) Read(p []byte) (int, error) {
	b.check()
	return b.Reader.Read(p)
}

func TestLaunchReadsBodyBeforeLocking(t *testing.T) {
	l := newLauncher(t)
	read := false
	body := checkingBody{strings.NewReader("token=invalid"), func() {
		read = true
		if !l.mu.TryLock() {
			t.Error("request body read blocks native window callbacks")
			return
		}
		l.mu.Unlock()
	}}
	req := httptest.NewRequest(http.MethodPost, "/launch", body)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	l.ServeHTTP(w, req)
	if !read || w.Code != http.StatusForbidden {
		t.Fatalf("read=%v status=%d", read, w.Code)
	}
}
