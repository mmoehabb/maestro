package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/mmoehabb/maestro/internal/term"
)

const (
	terminalMessageLimit = 64 << 10
	terminalPingInterval = 15 * time.Second
	terminalReadTimeout  = 45 * time.Second
	terminalWriteTimeout = 5 * time.Second
	terminalOutputWindow = 16
)

var terminalUpgrader = websocket.Upgrader{CheckOrigin: terminalOrigin}

func terminalOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		return false
	}
	u, err := url.Parse(origins[0])
	return err == nil && (u.Scheme == "https" || (u.Scheme == "http" && r.TLS == nil)) &&
		u.User == nil && u.Path == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" &&
		u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func terminalDimensions(cols, rows int) bool {
	return cols >= 1 && rows >= 1 && cols <= 1000 && rows <= 500
}

func (s *Server) terminalDirectory(r *http.Request) (string, error) {
	if r.PathValue("id") == "" {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", errors.New("cannot find the server account's home directory")
		}
		return home, nil
	}
	projectID, validProject := pathID(r, "id")
	if !validProject {
		return "", errors.New("invalid project ID")
	}
	ctx := r.Context()
	project, err := s.projectRow(ctx, projectID)
	if err != nil {
		return "", err
	}
	if r.PathValue("task") == "" {
		if !availableTerminalDirectory(project.Root) {
			return "", errors.New("project directory is unavailable")
		}
		return project.Root, nil
	}
	taskID, validTask := pathID(r, "task")
	if !validTask {
		return "", errors.New("invalid task ID")
	}
	tasks, err := s.store.Tasks(ctx, projectID, true)
	if err != nil {
		return "", err
	}
	task, err := findTaskByID(tasks, taskID)
	if err != nil {
		return "", err
	}
	if !availableTerminalDirectory(task.Worktree) {
		return "", errors.New("task directory is unavailable")
	}
	return task.Worktree, nil
}

func availableTerminalDirectory(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

func shellCommand(dir string) *exec.Cmd {
	shell := os.Getenv("SHELL")
	fallback := "/bin/sh"
	if runtime.GOOS == "windows" {
		shell, fallback = os.Getenv("COMSPEC"), "cmd.exe"
	}
	if shell == "" {
		shell = fallback
	}
	cmd := exec.Command(shell)
	cmd.Dir = dir
	for _, entry := range cmd.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, PasswordEnv) {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
	return cmd
}

type terminalEvent struct {
	Type     string `json:"type"`
	Error    string `json:"error,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

func (s *Server) terminalStream(w http.ResponseWriter, r *http.Request) {
	if !terminalOrigin(r) {
		httpError(w, http.StatusForbidden, "terminal requires an allowed browser origin")
		return
	}
	session := s.auth.session(r, false)
	if session == nil {
		httpError(w, http.StatusUnauthorized, "sign in required")
		return
	}
	cols, colsErr := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, rowsErr := strconv.Atoi(r.URL.Query().Get("rows"))
	if colsErr != nil || rowsErr != nil || !terminalDimensions(cols, rows) {
		httpError(w, http.StatusBadRequest, "invalid terminal size")
		return
	}

	s.terminalMu.Lock()
	if s.ctx.Err() != nil {
		s.terminalMu.Unlock()
		httpError(w, http.StatusServiceUnavailable, "server is stopping")
		return
	}
	s.terminals.Add(1)
	s.terminalMu.Unlock()
	defer s.terminals.Done()

	conn, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	send := func(event terminalEvent) error {
		_ = conn.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
		return conn.WriteJSON(event)
	}

	conn.SetReadLimit(terminalMessageLimit)
	_ = conn.SetReadDeadline(time.Now().Add(terminalReadTimeout))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(terminalReadTimeout))
	})
	go s.watchTerminal(ctx, cancel, r, conn, session.done)
	if ctx.Err() != nil || s.auth.session(r, false) == nil {
		return
	}
	dir, err := s.terminalDirectory(r)
	if err != nil {
		_ = send(terminalEvent{Type: "error", Error: err.Error()})
		return
	}
	process, err := term.StartProcess(shellCommand(dir), cols, rows)
	if err != nil {
		_ = send(terminalEvent{Type: "error", Error: "Could not start the server shell: " + err.Error()})
		return
	}
	if err := send(terminalEvent{Type: "ready"}); err != nil {
		process.Close()
		process.Wait()
		return
	}

	var workers sync.WaitGroup
	input := make(chan []byte, 16)
	// Each slot represents one frame awaiting xterm write completion (512 KiB total).
	pending := make(chan struct{}, terminalOutputWindow)
	outputCtx, stopOutput := context.WithCancel(ctx)
	defer stopOutput()
	outputDone := make(chan struct{})
	workers.Go(func() { readTerminalInput(conn, process, input, pending); cancel() })
	workers.Go(func() { writeTerminalInput(ctx, process, input) })
	workers.Go(func() {
		defer close(outputDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := process.Read(buf)
			if n > 0 {
				if !reserveTerminalOutput(outputCtx, process, pending) {
					return
				}
				_ = conn.SetWriteDeadline(time.Now().Add(terminalWriteTimeout))
				if conn.WriteMessage(websocket.BinaryMessage, buf[:n]) != nil {
					cancel()
					return
				}
			}
			if err != nil {
				return
			}
		}
	})

	select {
	case <-process.Done():
		// A child can still hold the terminal open after the shell exits.
		select {
		case <-outputDone:
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
		}
		// Closing the PTY unblocks Read, but not a writer waiting for an
		// acknowledgement. Release both before waiting to send the exit event.
		stopOutput()
		process.Close()
		<-outputDone
		if ctx.Err() == nil {
			code := process.Wait()
			_ = send(terminalEvent{Type: "exit", ExitCode: &code})
		}
	case <-ctx.Done():
		process.Close()
	}
	cancel()
	_ = conn.Close()
	workers.Wait()
	process.Wait()
}

func reserveTerminalOutput(ctx context.Context, process *term.Process, pending chan<- struct{}) bool {
	var checkExit <-chan time.Time
	if runtime.GOOS == "darwin" && len(pending) == cap(pending) {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		checkExit = ticker.C
	}
	for {
		select {
		case pending <- struct{}{}:
			return true
		case <-ctx.Done():
			return false
		case <-checkExit:
			if process.Exiting() {
				// A full window prevents macOS from making the shell waitable.
				// Drain the remaining PTY output so we can send its exit status.
				_, _ = io.Copy(io.Discard, process)
				return false
			}
		}
	}
}

func (s *Server) watchTerminal(ctx context.Context, cancel context.CancelFunc, r *http.Request, conn *websocket.Conn, signedOut <-chan struct{}) {
	ticker := time.NewTicker(terminalPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-signedOut:
			cancel()
			return
		case <-ticker.C:
			if s.auth.session(r, false) == nil ||
				conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(terminalWriteTimeout)) != nil {
				cancel()
				return
			}
		}
	}
}

func readTerminalInput(conn *websocket.Conn, process *term.Process, input chan<- []byte, pending <-chan struct{}) {
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		switch kind {
		case websocket.BinaryMessage:
			select {
			case input <- data:
			default:
				return
			}
		case websocket.TextMessage:
			var msg clientMessage
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "ack":
				select {
				case <-pending:
				default:
					return
				}
			case "resize":
				if !terminalDimensions(msg.Cols, msg.Rows) {
					continue
				}
				_ = process.Resize(msg.Cols, msg.Rows)
			}
		}
	}
}

func writeTerminalInput(ctx context.Context, process *term.Process, input <-chan []byte) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-process.Done():
			return
		case data := <-input:
			if _, err := process.Write(data); err != nil {
				return
			}
		}
	}
}
