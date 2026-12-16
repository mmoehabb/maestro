package cli

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWebServiceLifecycle(t *testing.T) {
	if runtime.GOOS != "linux" || testing.Short() {
		t.Skipf("background process management is verified on linux only")
	}
	bin := filepath.Join(t.TempDir(), "maestro")
	build := exec.Command("go", "build", "-o", bin, "./cmd/maestro")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build maestro: %v\n%s", err, out)
	}
	previous := serviceExecutable
	serviceExecutable = func() (string, error) { return bin, nil }
	t.Cleanup(func() { serviceExecutable = previous })

	paths := tempPaths(t)
	port := freePort(t)

	start := &syncBuf{}
	if err := runServiceStart(context.Background(), start, "0.0.0.0", port, paths, true, false); err != nil {
		t.Fatalf("service start: %v", err)
	}
	text := start.String()
	if !strings.Contains(text, "Maestro web app: http://127.0.0.1:"+port) {
		t.Fatalf("missing banner: %q", text)
	}
	if !strings.Contains(text, "Password: ") {
		t.Fatalf("missing password for remote bind: %q", text)
	}
	if err := probeWeb(context.Background(), probeBase("0.0.0.0", port), 5*time.Second); err != nil {
		t.Fatalf("health after start: %v", err)
	}

	// A second start must refuse while the service is running.
	if err := runServiceStart(context.Background(), &syncBuf{}, "127.0.0.1", port, paths, false, false); err == nil {
		t.Fatal("duplicate start accepted")
	}

	status := &syncBuf{}
	if err := runServiceStatus(status, paths); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.String(), "running") || !strings.Contains(status.String(), "http://127.0.0.1:"+port) {
		t.Fatalf("status while running: %q", status.String())
	}

	stopped := &syncBuf{}
	if err := runServiceStop(stopped, paths); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stopped.String(), "stopped") {
		t.Fatalf("stop output: %q", stopped.String())
	}
	status = &syncBuf{}
	if err := runServiceStatus(status, paths); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.String(), "stopped") {
		t.Fatalf("status after stop: %q", status.String())
	}
}
