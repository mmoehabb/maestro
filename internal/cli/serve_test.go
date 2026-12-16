package cli

import (
	"bytes"
	"context"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mmoehabb/maestro/internal/config"
)

// syncBuf is a concurrency-safe writer for background command output.
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func freePort(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
}

func tempPaths(t *testing.T) config.Paths {
	t.Helper()
	dir := t.TempDir()
	return config.Paths{ConfigFile: filepath.Join(dir, "config.toml"), DataDir: filepath.Join(dir, "data")}
}

func runServeUntilReady(t *testing.T, host, port string, paths config.Paths, out *syncBuf) (context.CancelFunc, chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runServe(ctx, out, host, port, paths, false, false) }()
	if err := probeWeb(ctx, probeBase(host, port), 10*time.Second); err != nil {
		cancel()
		t.Fatalf("serve did not become ready: %v", err)
	}
	return cancel, done
}

func stopServe(t *testing.T, cancel context.CancelFunc, done chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func TestServeLocalHostNeedsNoPassword(t *testing.T) {
	paths := tempPaths(t)
	port := freePort(t)
	out := &syncBuf{}
	cancel, done := runServeUntilReady(t, "127.0.0.1", port, paths, out)
	defer stopServe(t, cancel, done)
	text := out.String()
	if !strings.Contains(text, "Maestro web app: http://127.0.0.1:"+port) {
		t.Fatalf("missing banner: %q", text)
	}
	if strings.Contains(text, "Password:") {
		t.Fatalf("password printed for a loopback bind: %q", text)
	}
}

func TestServeRemoteHostPrintsPasswordOnce(t *testing.T) {
	t.Setenv(webPasswordEnv, "")
	paths := tempPaths(t)
	port := freePort(t)
	out := &syncBuf{}
	cancel, done := runServeUntilReady(t, "0.0.0.0", port, paths, out)
	defer stopServe(t, cancel, done)
	text := out.String()
	if !strings.Contains(text, "Maestro web app: http://127.0.0.1:"+port) {
		t.Fatalf("missing banner: %q", text)
	}
	pattern := regexp.MustCompile(`Password: ([0-9a-hjkmnp-tv-z-]{19})\n`)
	if !pattern.MatchString(text) {
		t.Fatalf("missing password line: %q", text)
	}
	if len(pattern.FindAllString(text, -1)) != 1 {
		t.Fatalf("password printed more than once: %q", text)
	}
}

func TestServeInheritedPasswordIsNotPrinted(t *testing.T) {
	t.Setenv(webPasswordEnv, "from-service-parent")
	paths := tempPaths(t)
	port := freePort(t)
	out := &syncBuf{}
	cancel, done := runServeUntilReady(t, "0.0.0.0", port, paths, out)
	defer stopServe(t, cancel, done)
	if strings.Contains(out.String(), "Password:") {
		t.Fatalf("inherited password printed again: %q", out.String())
	}
}
