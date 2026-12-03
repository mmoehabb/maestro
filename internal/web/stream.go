package web

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/mmoehabb/maestro/internal/daemon"
	"github.com/mmoehabb/maestro/internal/term"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	// Browser terminals carry the session cookie on the upgrade request, so
	// cross-site upgrades are rejected exactly like cross-site POSTs.
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		return err == nil && u.Host == r.Host
	},
}

type streamMessage struct {
	Type        string      `json:"type"` // hello | frame | error
	Interactive bool        `json:"interactive,omitempty"`
	Notice      string      `json:"notice,omitempty"`
	Error       string      `json:"error,omitempty"`
	Frame       *term.Frame `json:"frame,omitempty"`
}

type clientMessage struct {
	Type       string `json:"type"` // input | resize
	Data       string `json:"data,omitempty"`
	Cols, Rows int
}

// taskStream upgrades a browser to a live terminal feed for one task.
func (s *Server) taskStream(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(s.context())
	defer cancel()
	// Server shutdown or project close tears the stream down.
	go func() {
		select {
		case <-ctx.Done():
		case <-handle.done:
		}
		_ = conn.Close()
	}()

	out := &frameSink{conn: conn}
	pane, mode, notice := handle.beginStream(ctx, task)
	if mode == streamClient {
		// Only attached-client streams hold a reference on the daemon lease.
		defer handle.releaseStream()
	}
	if pane == nil && mode != streamReadOnly {
		_ = out.send(streamMessage{Type: "error", Error: firstString(notice, "agent is not running")})
		return
	}
	if !out.send(streamMessage{Type: "hello", Interactive: mode != streamReadOnly, Notice: notice}) {
		return
	}
	go s.produce(ctx, handle, task.ID, pane, mode, out)
	s.consume(handle, task.ID, mode, out)
}

func firstString(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// frameSink serializes WebSocket writes; producers run in one goroutine but
// the reader reports errors too, so every write is locked.
type frameSink struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (f *frameSink) send(message streamMessage) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = f.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return f.conn.WriteJSON(message) == nil
}

// produce streams rendered frames until the connection drops.
func (s *Server) produce(ctx context.Context, handle *Project, taskID int64, pane *term.Pane, mode streamMode, out *frameSink) {
	switch mode {
	case streamLocal:
		streamLocalPane(ctx, handle, taskID, pane, out)
	case streamClient:
		streamClientPane(ctx, handle, taskID, out)
	case streamReadOnly:
		streamRelay(ctx, handle, taskID, out)
	}
}

// consume applies browser input and resize requests. It returns when the
// browser disconnects or the stream is torn down, which closes the
// connection and unblocks the read.
func (s *Server) consume(handle *Project, taskID int64, mode streamMode, out *frameSink) {
	for {
		var msg clientMessage
		if err := out.conn.ReadJSON(&msg); err != nil {
			return
		}
		switch msg.Type {
		case "resize":
			if msg.Cols < 1 || msg.Rows < 1 || msg.Cols > 1000 || msg.Rows > 500 {
				continue
			}
			if target := handle.paneFor(taskID, mode); target != nil {
				_ = target.Resize(msg.Cols, msg.Rows)
			}
		case "input":
			if msg.Data == "" {
				continue
			}
			if mode == streamReadOnly {
				_ = out.send(streamMessage{Type: "error", Error: "the desktop TUI is attached; input is read-only"})
				continue
			}
			if target := handle.paneFor(taskID, mode); target != nil {
				target.Write(msg.Data)
			}
		}
	}
}

// paneFor resolves the current pane for input and resize requests, following
// pane replacements and daemon detachments.
func (p *Project) paneFor(taskID int64, mode streamMode) *term.Pane {
	switch mode {
	case streamLocal:
		return p.pane(taskID)
	case streamClient:
		return p.attachedPane(taskID)
	default:
		return nil
	}
}

func sameRender(a, b term.Snapshot) bool {
	return a.Screen == b.Screen && a.X == b.X && a.Y == b.Y &&
		a.CursorVisible == b.CursorVisible && a.State == b.State
}

// streamLocalPane pushes frames from a locally owned pane, driven by its
// dirty channel with a slow fallback tick.
func streamLocalPane(ctx context.Context, handle *Project, taskID int64, pane *term.Pane, out *frameSink) {
	snap := pane.Snapshot(true)
	if !out.send(streamMessage{Type: "frame", Frame: framePtr(term.InitFrame(snap, pane.Scrollback()))}) {
		return
	}
	prev := term.ScreenLines(snap.Screen)
	last := snap
	for {
		select {
		case <-pane.Dirty():
		case <-time.After(120 * time.Millisecond):
		case <-ctx.Done():
			return
		case <-handle.done:
			return
		}
		current := handle.pane(taskID)
		if current == nil {
			_ = out.send(streamMessage{Type: "error", Error: "agent pane is gone"})
			return
		}
		if current != pane {
			// The agent was switched or restarted; rebuild the diff baseline.
			pane = current
			prev = nil
		}
		snap := pane.Snapshot(true)
		if sameRender(last, snap) {
			continue
		}
		frame, next := term.NextFrame(prev, snap)
		if !out.send(streamMessage{Type: "frame", Frame: &frame}) {
			return
		}
		prev, last = next, snap
	}
}

// streamClientPane pushes frames from an attached daemon client's pane view;
// the client's own poll keeps the view snapshots fresh.
func streamClientPane(ctx context.Context, handle *Project, taskID int64, out *frameSink) {
	var prev []string
	var last term.Snapshot
	primed := false
	for {
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return
		case <-handle.done:
			return
		}
		pane := handle.attachedPane(taskID)
		if pane == nil {
			_ = out.send(streamMessage{Type: "error", Error: "agent pane is gone"})
			return
		}
		snap := pane.Snapshot(false)
		if !primed {
			primed = true
			scrollback, _ := pane.FetchScrollback(ctx)
			if !out.send(streamMessage{Type: "frame", Frame: framePtr(term.InitFrame(snap, scrollback))}) {
				return
			}
			prev = term.ScreenLines(snap.Screen)
			last = snap
			continue
		}
		if sameRender(last, snap) {
			continue
		}
		frame, next := term.NextFrame(prev, snap)
		if !out.send(streamMessage{Type: "frame", Frame: &frame}) {
			return
		}
		prev, last = next, snap
	}
}

// streamRelay forwards read-only frames from a daemon whose lease a desktop
// TUI holds.
func streamRelay(ctx context.Context, handle *Project, taskID int64, out *frameSink) {
	remote, ok := handle.service.Remote.(daemon.Remote)
	if !ok {
		_ = out.send(streamMessage{Type: "error", Error: "live terminal unavailable"})
		return
	}
	if err := remote.Stream(ctx, taskID, func(frame term.Frame) bool {
		return out.send(streamMessage{Type: "frame", Frame: &frame})
	}); err != nil {
		_ = out.send(streamMessage{Type: "error", Error: err.Error()})
	}
}

func framePtr(frame term.Frame) *term.Frame { return &frame }
