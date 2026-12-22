package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/mmoehabb/maestro/internal/store"
)

const hostStreamPath = "/api/terminal/stream?cols=80&rows=24"

func TestTerminalOutputProducer(t *testing.T) {
	exitFile := os.Getenv("MAESTRO_TEST_TERMINAL_EXIT")
	if exitFile == "" {
		return
	}
	if runtime.GOOS == "darwin" {
		// Give the session a controlling-terminal reference so the kernel
		// waits for unread PTY output during process exit.
		tty, err := os.Open("/dev/tty")
		if err != nil {
			t.Fatal(err)
		}
		if err := tty.Close(); err != nil {
			t.Fatal(err)
		}
	}
	go func() {
		data := []byte(strings.Repeat("output\n", 4096))
		for {
			if _, err := os.Stdout.Write(data); err != nil {
				return
			}
		}
	}()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(exitFile); err == nil {
			os.Exit(7)
		}
		time.Sleep(10 * time.Millisecond)
	}
	os.Exit(1)
}

func TestHostTerminalAccess(t *testing.T) {
	for _, tc := range []struct {
		name, origin, host string
		enabled, signedIn  bool
		want               int
	}{
		{"disabled", "http://127.0.0.1", "127.0.0.1", false, false, 404},
		{"requires session", "http://127.0.0.1", "127.0.0.1", true, false, 401},
		{"foreign origin", "http://example.test", "127.0.0.1", true, true, 403},
		{"missing origin", "", "127.0.0.1", true, true, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := New(context.Background(), writeFakeAgentConfig(t, t.TempDir()), Options{
				Auth: AuthOptions{Password: "test"}, DesktopEnabled: tc.enabled, TerminalEnabled: tc.enabled,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.Close)
			for _, path := range []string{"/api/desktop/stream", hostStreamPath, "/api/projects/1/terminal/stream?cols=80&rows=24", "/api/projects/1/tasks/1/terminal/stream?cols=80&rows=24"} {
				r := httptest.NewRequest(http.MethodGet, path, nil)
				r.Host, r.RemoteAddr = tc.host, "127.0.0.1:1234"
				if tc.origin != "" {
					r.Header.Set("Origin", tc.origin)
				}
				if tc.signedIn {
					login := httptest.NewRecorder()
					s.auth.login(login, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"test"}`)))
					r.AddCookie(login.Result().Cookies()[0])
				}
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, r)
				if w.Code != tc.want {
					t.Fatalf("%s got status %d, want %d", path, w.Code, tc.want)
				}
			}
		})
	}
}

func TestHostTerminalShell(t *testing.T) {
	home := t.TempDir()
	t.Setenv(PasswordEnv, "must-not-leak")
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	} else {
		t.Setenv("HOME", home)
		t.Setenv("SHELL", "/bin/sh")
	}
	s, err := New(context.Background(), writeFakeAgentConfig(t, t.TempDir()), Options{
		Auth: AuthOptions{Required: true, Password: "test"}, TerminalEnabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	c := client(t)
	if status, _ := request(t, c, http.MethodPost, ts.URL+"/api/login", `{"password":"test"}`); status != http.StatusNoContent {
		t.Fatalf("login status %d", status)
	}
	connect := func(path, want string) *websocket.Conn {
		t.Helper()
		base, _ := url.Parse(ts.URL)
		headers := http.Header{"Origin": {ts.URL}}
		for _, cookie := range c.Jar.Cookies(base) {
			headers.Add("Cookie", cookie.String())
		}
		ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+path, headers)
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ws.Close() })
		_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
		var event terminalEvent
		if err := ws.ReadJSON(&event); err != nil || event.Type != want {
			t.Fatalf("ready: %+v, %v", event, err)
		}
		return ws
	}

	dial := func() *websocket.Conn { return connect(hostStreamPath, "ready") }

	// A second shell must survive the first shell exiting and still handle commands.
	second := dial()
	ws := dial()
	if err := ws.WriteJSON(clientMessage{Type: "resize", Cols: 101, Rows: 39}); err != nil {
		t.Fatal(err)
	}
	command := "pwd; stty size; printf '%s\\n' \"${MAESTRO_WEB_PASSWORD:-clean}\"; exit 7\r"
	if runtime.GOOS == "windows" {
		command = "cd & if not defined MAESTRO_WEB_PASSWORD echo clean\r\nexit 7\r\n"
	}
	runToExit := func(ws *websocket.Conn, command string) string {
		t.Helper()
		if err := ws.WriteMessage(websocket.BinaryMessage, []byte(command)); err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		for {
			kind, data, err := ws.ReadMessage()
			if err != nil {
				t.Fatalf("waiting for shell exit after output %q: %v", output.String(), err)
			}
			if kind == websocket.BinaryMessage {
				output.Write(data)
				if err := ws.WriteJSON(clientMessage{Type: "ack"}); err != nil {
					t.Fatalf("acknowledge shell output: %v", err)
				}
				continue
			}
			var event terminalEvent
			if err := json.Unmarshal(data, &event); err != nil || event.Type != "exit" || event.ExitCode == nil || *event.ExitCode != 7 {
				t.Fatalf("exit event %s: %v", data, err)
			}
			break
		}
		return output.String()
	}
	got := runToExit(ws, command)
	if !strings.Contains(got, home) || !strings.Contains(got, "clean\r") || strings.Contains(got, "must-not-leak") ||
		(runtime.GOOS != "windows" && !strings.Contains(got, "39 101")) {
		t.Fatalf("unexpected shell output %q", got)
	}

	if got := runToExit(second, command); !strings.Contains(got, "clean\r") {
		t.Fatalf("second shell output %q", got)
	}

	ctx := t.Context()
	connect("/api/projects/0/terminal/stream?cols=80&rows=24", "error")
	connect("/api/projects/999/terminal/stream?cols=80&rows=24", "error")
	var previous int64
	for _, direct := range []bool{false, true} {
		project, err := s.store.EnsureProject(ctx, store.Project{Root: t.TempDir(), NoWorktree: direct})
		if err != nil {
			t.Fatal(err)
		}
		projectPath := fmt.Sprintf("/api/projects/%d/terminal/stream?cols=500&rows=24", project.ID)
		if got := runToExit(connect(projectPath, "ready"), command); !strings.Contains(got, project.Root) {
			t.Fatalf("expected project root %q in %q", project.Root, got)
		}
		dir := project.Root
		if !direct {
			dir = filepath.Join(t.TempDir(), "task with spaces")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		task, err := s.store.CreateTask(ctx, store.Task{ProjectID: project.ID, Slug: "task", Worktree: dir})
		if err != nil {
			t.Fatal(err)
		}
		path := func(id int64) string {
			return fmt.Sprintf("/api/projects/%d/tasks/%d/terminal/stream?cols=500&rows=24", project.ID, id)
		}
		if got := runToExit(connect(path(task.ID), "ready"), command); !strings.Contains(got, dir) {
			t.Fatalf("expected %q in %q", dir, got)
		}
		connect(path(0), "error")
		if previous != 0 {
			connect(path(previous), "error")
		}
		previous = task.ID
		if !direct {
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
			connect(path(task.ID), "error")
			if err := os.Remove(project.Root); err != nil {
				t.Fatal(err)
			}
			connect(projectPath, "error")
		} else {
			if err := s.store.HideProject(ctx, project.ID); err != nil {
				t.Fatal(err)
			}
			connect(projectPath, "error")
		}
	}

	if runtime.GOOS != "windows" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		exitFile := filepath.Join(t.TempDir(), "exit")
		t.Setenv("MAESTRO_TEST_TERMINAL_EXE", exe)
		t.Setenv("MAESTRO_TEST_TERMINAL_EXIT", exitFile)
		flood := dial()
		if err := flood.WriteMessage(websocket.BinaryMessage, []byte("exec \"$MAESTRO_TEST_TERMINAL_EXE\" -test.run '^TestTerminalOutputProducer$'\r")); err != nil {
			t.Fatal(err)
		}
		for range terminalOutputWindow {
			if kind, _, err := flood.ReadMessage(); err != nil || kind != websocket.BinaryMessage {
				t.Fatalf("output window: %v", err)
			}
		}
		next := make(chan error, 1)
		go func() { _, _, err := flood.ReadMessage(); next <- err }()
		select {
		case err := <-next:
			t.Fatalf("output exceeded window: %v", err)
		case <-time.After(150 * time.Millisecond):
		}
		if err := flood.WriteJSON(clientMessage{Type: "ack"}); err != nil {
			t.Fatal(err)
		}
		if err := <-next; err != nil {
			t.Fatal(err)
		}
		// The producer exits independently of PTY input and output.
		if err := os.WriteFile(exitFile, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		var event terminalEvent
		if err := flood.ReadJSON(&event); err != nil || event.Type != "exit" || event.ExitCode == nil || *event.ExitCode != 7 {
			t.Fatalf("exit with a full output window: %+v, %v", event, err)
		}
		_ = flood.Close()
	}
	logoutSocket := dial()
	if status, _ := request(t, c, http.MethodPost, ts.URL+"/api/logout", "{}"); status != http.StatusNoContent {
		t.Fatalf("logout status %d", status)
	}
	waitForTerminalClose(t, logoutSocket)

	if status, _ := request(t, c, http.MethodPost, ts.URL+"/api/login", `{"password":"test"}`); status != http.StatusNoContent {
		t.Fatalf("second login status %d", status)
	}
	disconnected := dial()
	_ = disconnected.Close()
	active := dial()
	s.Close()
	waitForTerminalClose(t, active)
}

func waitForTerminalClose(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			if netErr, ok := err.(interface{ Timeout() bool }); ok && netErr.Timeout() {
				t.Fatal("shell connection did not close")
			}
			return
		}
	}
}
