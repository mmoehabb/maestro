// Package web serves the Maestro browser interface and its HTTP API. Each
// registered project runs inside the server process like a project daemon:
// the web app owns the runtime, terminal panes and forge workflows, while the
// desktop TUI can still attach through the same daemon protocol endpoint.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/store"
	"github.com/mmoehabb/maestro/internal/version"
)

// AuthOptions configures password enforcement for the web server.
type AuthOptions struct {
	Required bool
	Password string
}

type Options struct {
	Auth            AuthOptions
	DesktopEnabled  bool
	TerminalEnabled bool
}

// Server serves the embedded browser app and its JSON API.
type Server struct {
	paths           config.Paths
	store           *store.Store
	auth            *auth
	projects        *registry
	mux             *http.ServeMux
	closeOnce       sync.Once
	ctx             context.Context
	cancel          context.CancelFunc
	desktopEnabled  bool
	terminalEnabled bool
	terminalMu      sync.Mutex
	desktopBusy     bool
	terminals       sync.WaitGroup
}

// context returns the server's lifetime context for long-lived connections.
func (s *Server) context() context.Context {
	return s.ctx
}

// New builds the web server over the given data directory.
func New(ctx context.Context, paths config.Paths, options Options) (*Server, error) {
	if options.TerminalEnabled || options.DesktopEnabled {
		options.Auth.Required = true
		if options.Auth.Password == "" {
			return nil, errors.New("host access requires a web password")
		}
	}
	db, err := store.Open(ctx, filepath.Join(paths.DataDir, "maestro.db"))
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(ctx)
	s := &Server{
		paths:           paths,
		store:           db,
		auth:            newAuth(options.Auth.Required, options.Auth.Password),
		projects:        newRegistry(paths),
		ctx:             lifetime,
		cancel:          cancel,
		desktopEnabled:  options.DesktopEnabled,
		terminalEnabled: options.TerminalEnabled,
	}
	s.routes()
	return s, nil
}

// Handler exposes the HTTP handler for tests.
func (s *Server) Handler() http.Handler { return s.mux }

// AddDirectory validates and registers a workspace in the mode set by ctx.
func (s *Server) AddDirectory(ctx context.Context, dir string) (store.Project, error) {
	return s.projects.add(ctx, s.store, dir)
}

// Serve accepts connections until the context is cancelled or the listener
// fails, then shuts down gracefully and releases every project.
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	return s.serve(ctx, listener)
}

func (s *Server) serve(ctx context.Context, listeners ...net.Listener) error {
	stop := context.AfterFunc(ctx, s.cancel)
	defer stop()
	srv := &http.Server{Handler: s.mux, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	served := make(chan error, len(listeners))
	for _, listener := range listeners {
		go func() { served <- srv.Serve(listener) }()
	}
	remaining := len(listeners)
	var result error
	collect := func(err error) {
		remaining--
		if !errors.Is(err, http.ErrServerClosed) {
			result = errors.Join(result, err)
		}
	}
	select {
	case <-ctx.Done():
	case err := <-served:
		collect(err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result = errors.Join(result, srv.Shutdown(shutdownCtx))
	for remaining > 0 {
		collect(<-served)
	}
	s.Close()
	return result
}

// Close releases every open project and the shared store. Safe to call twice.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		s.terminalMu.Lock()
		s.cancel()
		s.terminalMu.Unlock()
		s.terminals.Wait()
		s.projects.closeAll()
		_ = s.store.Close()
	})
}

func (s *Server) routes() {
	mux := http.NewServeMux()
	mux.Handle("GET /assets/", Assets())
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/session", s.sessionInfo)
	mux.HandleFunc("POST /api/login", s.auth.login)
	mux.HandleFunc("POST /api/logout", s.protect(s.auth.logout))
	if s.desktopEnabled {
		mux.HandleFunc("GET /api/desktop/stream", s.protect(s.desktopStream))
	}
	if s.terminalEnabled {
		mux.HandleFunc("GET /api/projects/{id}/terminal/stream", s.protect(s.terminalStream))
		mux.HandleFunc("GET /api/projects/{id}/tasks/{task}/terminal/stream", s.protect(s.terminalStream))
		mux.HandleFunc("GET /api/terminal/stream", s.protect(s.terminalStream))
	}

	mux.HandleFunc("GET /api/projects", s.protect(s.listProjects))
	mux.HandleFunc("GET /api/activity", s.protect(s.activity))
	mux.HandleFunc("POST /api/projects", s.protect(s.addProject))
	mux.HandleFunc("DELETE /api/projects/{id}", s.protect(s.removeProject))
	mux.HandleFunc("GET /api/fs/dirs", s.protect(s.listDirs))
	mux.HandleFunc("GET /api/projects/{id}", s.protect(s.projectDetail))
	mux.HandleFunc("GET /api/projects/{id}/branches", s.protect(s.sessionOptions))
	mux.HandleFunc("GET /api/projects/{id}/tasks", s.protect(s.listTasks))
	mux.HandleFunc("POST /api/projects/{id}/tasks", s.protect(s.createTask))
	mux.HandleFunc("GET /api/projects/{id}/tasks/{task}/output", s.protect(s.taskOutput))
	mux.HandleFunc("GET /api/projects/{id}/tasks/{task}/stream", s.protect(s.taskStream))
	mux.HandleFunc("GET /api/projects/{id}/tasks/{task}/scrollback", s.protect(s.taskScrollback))
	mux.HandleFunc("GET /api/projects/{id}/tasks/{task}/history", s.protect(s.taskHistory))
	mux.HandleFunc("POST /api/projects/{id}/tasks/{task}/input", s.protect(s.taskInput))
	mux.HandleFunc("POST /api/projects/{id}/tasks/{task}/resize", s.protect(s.taskResize))
	mux.HandleFunc("GET /api/projects/{id}/tasks/{task}/pr-draft", s.protect(s.taskPRDraft))
	mux.HandleFunc("POST /api/projects/{id}/git-settings", s.protect(s.gitSettings))
	mux.HandleFunc("GET /api/projects/{id}/git-auth", s.protect(s.gitOperation))
	mux.HandleFunc("GET /api/projects/{id}/tasks/{task}/git-auth", s.protect(s.gitOperation))
	mux.HandleFunc("POST /api/projects/{id}/tasks/{task}/workflow", s.protect(s.taskWorkflow))
	mux.HandleFunc("POST /api/projects/{id}/tasks/{task}/notes", s.protect(s.taskNotes))
	mux.HandleFunc("POST /api/projects/{id}/tasks/{task}/rename", s.protect(s.taskRename))
	mux.HandleFunc("POST /api/projects/{id}/tasks/{task}/switch", s.protect(s.taskSwitch))
	mux.HandleFunc("POST /api/projects/{id}/tasks/{task}/stop", s.protect(s.taskStop))
	mux.HandleFunc("POST /api/projects/{id}/tasks/{task}/restart", s.protect(s.taskRestart))
	mux.HandleFunc("GET /api/projects/{id}/tasks/{task}/diff", s.protect(s.taskDiff))
	s.mux = mux
}

func (s *Server) protect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.auth.origin(r); err != nil {
			httpError(w, http.StatusForbidden, err.Error())
			return
		}
		if s.auth.required && !s.auth.allow(r) {
			httpError(w, http.StatusUnauthorized, "sign in required")
			return
		}
		next(w, r)
	}
}

func (s *Server) page(w http.ResponseWriter, _ *http.Request) {
	body, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		http.Error(w, "web assets are missing from this build", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"auth_required": s.auth.required,
		"version":       version.Get().String(),
	})
}

func (s *Server) sessionInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_required":    s.auth.required,
		"authenticated":    !s.auth.required || s.auth.allow(r),
		"desktop_enabled":  s.desktopEnabled,
		"terminal_enabled": s.terminalEnabled,
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func httpError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func readJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		httpError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func pathID(r *http.Request, name string) (int64, bool) {
	value, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return value, err == nil && value > 0
}
