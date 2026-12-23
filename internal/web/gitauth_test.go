package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"

	"github.com/mmoehabb/maestro/internal/forge"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/testutil"
)

func TestMain(m *testing.M) {
	if handled, code := git.RunAskpass(os.Args[1:], os.Stdout); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func TestGitTransport(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://maestro.example/", nil)
	r.Header.Set("Origin", "http://maestro.example")
	if gitSecure(r) {
		t.Fatal("remote HTTP allowed")
	}
	r = httptest.NewRequest(http.MethodGet, "https://maestro.example/", nil)
	r.Header.Set("Origin", "https://other.example")
	if gitSecure(r) {
		t.Fatal("cross origin allowed")
	}
	r.Header.Set("Origin", "https://maestro.example")
	if !gitSecure(r) {
		t.Fatal("HTTPS blocked")
	}
	if label, _ := remoteLabel("https://user:token@example.org/r?token"); strings.Contains(label, "token") {
		t.Fatal("credentials exposed")
	}
}

type authTestForge struct{ forge.Provider }

func (authTestForge) PRForBranch(context.Context, forge.Repo, string) (*forge.PR, error) {
	return nil, nil
}

func (authTestForge) CreatePR(_ context.Context, _ forge.Repo, in forge.NewPR) (*forge.PR, error) {
	return &forge.PR{Number: 42, State: "open", HeadSHA: in.HeadSHA}, nil
}

func TestWebGitAuthentication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell SSH fixture")
	}
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sample"), []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := git.SSHIdentity("../sample"); err == nil {
		t.Fatal("accepted path traversal")
	}
	repo := testutil.Repo(t)
	server, err := New(t.Context(), writeFakeAgentConfig(t, t.TempDir()), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ts := httptest.NewServer(server.Handler())
	defer ts.Close()
	testutil.Git(t, repo, "remote", "add", "origin", "git@example.invalid:owner/repo.git")
	project, task := setupTask(t, ts.URL, repo)
	path := fmt.Sprintf("/api/projects/%d", project)
	req, err := http.NewRequest(http.MethodPost, ts.URL+path+"/git-settings", strings.NewReader(`{"save":true,"key":"sample"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", ts.URL)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var data struct {
		Key  string
		Keys []string
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil || data.Key != "sample" || len(data.Keys) != 1 {
		t.Fatal(resp.Status, data)
	}
	// Simulate Git's SSH transport and use the actual askpass executable.
	if err = os.WriteFile(filepath.Join(home, "ssh"), []byte(`#!/bin/sh
case "$*" in *-G*) exit 0;; esac
test "$MAESTRO_SSH_IDENTITY" = "$HOME/.ssh/sample" || exit 1
answer=$("$SSH_ASKPASS" 'Passphrase for sample:') || exit 1
test "$answer" = ' spaces ' || exit 1
case "$*" in
 *git-receive-pack*) exec git receive-pack "$HOME/remote.git";;
 *) printf '0000';;
esac
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	for _, value := range []string{"bad", " spaces "} {
		ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+path+"/git-auth", http.Header{"Origin": {ts.URL}})
		if response != nil {
			_ = response.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		defer ws.Close()
		_ = ws.SetReadDeadline(time.Now().Add(8 * time.Second))
		if err = ws.WriteJSON(map[string]string{"action": "test", "key": "sample"}); err != nil {
			t.Fatal(err)
		}
		var msg struct {
			Prompt, Error string
			Result        bool
		}
		if err = ws.ReadJSON(&msg); err != nil || msg.Prompt != "Passphrase for sample:" {
			t.Fatal(msg, err)
		}
		if err = ws.WriteJSON(map[string]string{"value": value}); err != nil {
			t.Fatal(err)
		}
		if err = ws.ReadJSON(&msg); err != nil || msg.Result != (value == " spaces ") {
			t.Fatal(msg, err)
		}
	}

	testutil.Git(t, home, "init", "--bare", "remote.git")
	// The unsupported fixture host keeps background forge polling disabled.
	projectHandle, ok := server.projects.get(project)
	if !ok {
		t.Fatal("project not open")
	}
	projectHandle.service.Config.GitLab.Host = "example.invalid"
	projectHandle.service.Forge = authTestForge{}
	head := strings.TrimSpace(testutil.Git(t, repo, "rev-parse", "HEAD"))
	for _, tc := range []struct{ action, lifecycle string }{{"push", "pushed"}, {"pr", "pr_open"}} {
		ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+taskPrefix(project, task)+"/git-auth", http.Header{"Origin": {ts.URL}})
		if response != nil {
			_ = response.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		defer ws.Close()
		_ = ws.SetReadDeadline(time.Now().Add(8 * time.Second))
		if err = ws.WriteJSON(map[string]string{"action": tc.action, "title": "Reviewed", "base": "main", "expected_head": head}); err != nil {
			t.Fatal(err)
		}
		var msg struct {
			Prompt, Error string
			Result        struct{ Lifecycle string }
		}
		if err = ws.ReadJSON(&msg); err != nil || msg.Prompt == "" {
			t.Fatal(msg, err)
		}
		if err = ws.WriteJSON(map[string]string{"value": " spaces "}); err != nil {
			t.Fatal(err)
		}
		if err = ws.ReadJSON(&msg); err != nil || msg.Result.Lifecycle != tc.lifecycle {
			t.Fatal(msg, err)
		}
	}
}

func TestDesktopGitLoopback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := New(ctx, writeFakeAgentConfig(t, t.TempDir()), Options{Auth: AuthOptions{Required: true, Password: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := Host{Server: s, listener: l, Remote: true, URL: "http://" + l.Addr().String()}
	local, err := h.DesktopURL()
	if err != nil || local == h.URL {
		t.Fatal(local, err)
	}
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx) }()
	for _, base := range []string{local, h.URL} {
		if code, _ := request(t, client(t), http.MethodGet, base+"/api/projects", ""); code != 401 {
			t.Fatalf("expected sign-in on %s: %d", base, code)
		}
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestBrowserGitSettings(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_CHROMIUM") == "" {
		t.Skip("set MAESTRO_TEST_CHROMIUM to exercise Git settings")
	}
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	ts := newTestServer(t, AuthOptions{})
	repo := testutil.Repo(t)
	testutil.Git(t, repo, "remote", "add", "origin", repo)
	setupTask(t, ts.URL, repo)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	alloc, release := chromedp.NewExecAllocator(ctx, chromedp.Headless, chromedp.Flag("no-sandbox", false))
	defer release()
	tab, closeTab := chromedp.NewContext(alloc)
	defer closeTab()
	if err := chromedp.Run(tab, chromedp.EmulateViewport(1366, 768), chromedp.Navigate(ts.URL), chromedp.Click(`[aria-label^="Git authentication for"]`), chromedp.WaitVisible("#gitSettings"), chromedp.Click("#gitTest"), chromedp.Poll(`document.querySelector("#gitStatus").textContent.startsWith("Connected.")`, nil)); err != nil {
		t.Fatal(err)
	}
}
