package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/testutil"
)

// TestAgentProcess re-executes the test binary as a controllable fake agent.
func TestAgentProcess(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_HELPER") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Exit(testutil.FakeAgent(os.Args[i+1:]))
		}
	}
	os.Exit(2)
}

// configureFakeAgentRace removes the per-process exit delay from fake agents
// under the race detector.
func configureFakeAgentRace(t *testing.T) {
	t.Helper()
	options := strings.Fields(os.Getenv("GORACE"))
	filtered := options[:0]
	for _, option := range options {
		if !strings.HasPrefix(option, "atexit_sleep_ms=") {
			filtered = append(filtered, option)
		}
	}
	filtered = append(filtered, "atexit_sleep_ms=0")
	t.Setenv("GORACE", strings.Join(filtered, " "))
}

func writeFakeAgentConfig(t *testing.T, dir string) config.Paths {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`default_agent = "fake"

[activity]
idle_after = "80ms"

[agents.fake]
cmd = %q
new = ["-test.run=TestAgentProcess", "--", "new", "{{.SessionID}}", "{{.Prompt}}"]
resume = ["-test.run=TestAgentProcess", "--", "resume", "{{.SessionID}}"]
generate_session_id = true
`, exe)
	paths := config.Paths{ConfigFile: filepath.Join(dir, "config.toml"), DataDir: filepath.Join(dir, "data")}
	if err := os.WriteFile(paths.ConfigFile, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return paths
}

func newTestServer(t *testing.T, options AuthOptions) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	paths := writeFakeAgentConfig(t, dir)
	server, err := New(context.Background(), paths, Options{Auth: options})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	ts := httptest.NewServer(server.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func client(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Timeout: 30 * time.Second}
}

func request(t *testing.T, c *http.Client, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(raw)
}

// encodeBody marshals a small request payload. Dynamic values such as
// filesystem paths must go through this: raw string splicing breaks on
// Windows, where paths contain backslashes that are invalid JSON escapes.
func encodeBody(t *testing.T, payload any) string {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode request body: %v", err)
	}
	return string(body)
}

func eventually(t *testing.T, timeout time.Duration, check func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal(message)
}
