package daemon_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmoehabb/maestro/internal/app"
	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/daemon"
	"github.com/mmoehabb/maestro/internal/term"
	"github.com/mmoehabb/maestro/internal/testutil"
)

// The stream method serves read-only frames without an attach lease, so a
// browser can watch a project while a desktop TUI keeps the lease.
func TestStreamServesReadOnlyFrames(t *testing.T) {
	t.Setenv("MAESTRO_DAEMON_HELPER", "1")
	ctx := context.Background()
	dir := testutil.Repo(t)
	data := t.TempDir()
	paths := config.Paths{ConfigFile: filepath.Join(data, "config.toml"), DataDir: data}
	s, err := app.Open(ctx, dir, paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Store.Close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s.Config.Agents["fake"] = config.Agent{Cmd: []string{exe}, New: []string{"-test.run=^TestDaemonAgentHelper$", "--", "new", "{{.SessionID}}"}, Resume: []string{"-test.run=^TestDaemonAgentHelper$", "--", "resume", "{{.SessionID}}"}, GenerateSessionID: true}
	task, err := s.Create(ctx, core.NewTask{Title: "stream", Agent: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := s.OpenRuntime()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	address, err := daemon.Endpoint(data, s.Repo.Key())
	if err != nil {
		t.Fatal(err)
	}
	serverCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	server := daemon.Server{Runtime: runtime}
	go func() { done <- server.Serve(serverCtx, address) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	eventually(t, func() bool { _, e := daemon.Probe(ctx, address); return e == nil })
	if _, err := runtime.EnsureStarted(task, 80, 24); err != nil {
		t.Fatal(err)
	}

	streamCtx, stop := context.WithCancel(ctx)
	defer stop()
	frames := make(chan term.Frame, 64)
	streamDone := make(chan error, 1)
	go func() {
		streamDone <- (daemon.Remote{Address: address}).Stream(streamCtx, task.ID, func(frame term.Frame) bool {
			select {
			case frames <- frame:
			default:
			}
			return true
		})
	}()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-streamDone:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
		}
	})

	var init term.Frame
	select {
	case init = <-frames:
	case err := <-streamDone:
		t.Fatalf("stream ended early: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no stream frames")
	}
	if init.Mode != "init" || init.Screen == "" {
		t.Fatalf("bad init frame: %+v", init)
	}
	deadline := time.Now().Add(10 * time.Second)
	sawReady := strings.Contains(init.Screen, "ready new")
	for !sawReady && time.Now().Before(deadline) {
		select {
		case frame := <-frames:
			sawReady = strings.Contains(frame.Screen, "ready new") ||
				strings.Contains(strings.Join(frame.Lines, "\n"), "ready new")
		case err := <-streamDone:
			t.Fatalf("stream ended: %v", err)
		case <-time.After(time.Second):
		}
	}
	if !sawReady {
		t.Fatal("agent banner never appeared in stream frames")
	}

	// Input stays lease-gated even while read-only frames flow.
	remote := daemon.Remote{Address: address}
	if err := remote.Call(ctx, "input", core.Request{TaskID: task.ID, Action: "write", Text: "x"}, nil); err == nil {
		t.Fatal("write accepted without an attach lease")
	}
}
