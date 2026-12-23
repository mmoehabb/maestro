package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/portable"
)

func gitSecure(r *http.Request) bool {
	if !terminalOrigin(r) {
		return false
	}
	host := (&url.URL{Host: r.Host}).Hostname()
	local := net.ParseIP(remoteIP(r)).IsLoopback()
	return r.TLS != nil || local && (strings.HasPrefix(r.Header.Get("Origin"), "https://") || net.ParseIP(host).IsLoopback() || host == "localhost")
}

func identityFile(p *Project) string { return p.service.Repo.Key() + ".ssh-key" }

func (s *Server) identity(p *Project) (string, error) {
	data, err := os.ReadFile(filepath.Join(s.paths.DataDir, identityFile(p)))
	if os.IsNotExist(err) {
		return "", nil
	}
	return string(data), err
}

func remoteLabel(remote string) (string, string) {
	if u, err := url.Parse(remote); err == nil && u.Host != "" {
		u.RawQuery = ""
		u.Fragment = ""
		u.User = nil
		switch u.Scheme {
		case "ssh":
			return u.String(), "SSH"
		case "https", "http":
			return u.String(), strings.ToUpper(u.Scheme)
		}
	}
	if !strings.Contains(remote, "://") && strings.Contains(remote, "@") && strings.Contains(remote, ":") {
		return remote, "SSH"
	}
	return "Local or unavailable", "Git"
}

func (s *Server) gitSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok || !gitSecure(r) {
		httpError(w, 403, "Open Maestro over HTTPS or localhost to manage Git credentials.")
		return
	}
	p, err := s.openProject(r, id)
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	remote, method := remoteLabel(p.service.Repo.Remote)
	var body struct {
		Save bool
		Key  string
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Save {
		if _, err = git.SSHIdentity(body.Key); err != nil || body.Key != "" && method != "SSH" {
			httpError(w, 400, "Select an available SSH key.")
			return
		}
		if err = portable.WriteFile(s.paths.DataDir, identityFile(p), []byte(body.Key)); err != nil {
			httpError(w, 500, "Could not save Git settings.")
			return
		}
	}
	key, err := s.identity(p)
	if err != nil {
		httpError(w, 500, "Could not load Git settings.")
		return
	}
	var keys []string
	if method == "SSH" {
		keys = git.SSHIdentities()
	}
	writeJSON(w, 200, map[string]any{"remote": remote, "method": method, "keys": keys, "key": key})
}

// Each socket owns exactly one operation. Challenges and replies never cross tabs.
func (s *Server) gitOperation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok || !gitSecure(r) {
		httpError(w, 403, "Use HTTPS or localhost for interactive Git authentication.")
		return
	}
	p, err := s.openProject(r, id)
	if err != nil {
		httpError(w, 400, err.Error())
		return
	}
	var slug string
	if r.PathValue("task") != "" {
		_, task, ok := s.taskByID(w, r)
		if !ok {
			return
		}
		slug = task.Slug
	}
	var revoked <-chan struct{}
	if s.auth.required {
		session := s.auth.session(r, false)
		if session == nil {
			httpError(w, 401, "Sign in required")
			return
		}
		revoked = session.done
	}
	conn, err := terminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	go func() {
		select {
		case <-ctx.Done():
		case <-revoked:
			cancel()
		}
	}()
	conn.SetReadLimit(1 << 20)
	var req struct {
		Action, Title, Body, Base, Key string
		Head                           string `json:"expected_head"`
	}
	if conn.ReadJSON(&req) != nil {
		return
	}
	send := func(v any) error {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteJSON(v)
	}
	replies := make(chan string)
	go func() {
		defer cancel()
		for {
			var reply struct{ Value string }
			if conn.ReadJSON(&reply) != nil {
				return
			}
			select {
			case replies <- reply.Value:
			case <-ctx.Done():
				return
			}
		}
	}()
	var mu sync.Mutex
	opCtx := git.WithCredentialPrompt(ctx, func(op context.Context, prompt string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if s.auth.required && s.auth.session(r, false) == nil {
			return "", git.ErrCredentialCanceled
		}
		if err := send(map[string]string{"prompt": prompt}); err != nil {
			return "", err
		}
		select {
		case <-op.Done():
			return "", op.Err()
		case value := <-replies:
			if s.auth.required && s.auth.session(r, false) == nil {
				return "", git.ErrCredentialCanceled
			}
			return value, nil
		}
	})
	var result any
	switch {
	case slug == "" && req.Action == "test":
		var testCtx context.Context
		testCtx, err = git.WithIdentity(opCtx, req.Key)
		if err == nil {
			err = git.TestConnection(testCtx, p.Root)
		}
		result = true
	case slug != "" && (req.Action == "push" || req.Action == "pr" && req.Head != ""):
		var key string
		key, err = s.identity(p)
		if err == nil {
			result, err = p.Workflow(opCtx, slug, req.Action, core.WorkflowOptions{Title: req.Title, Body: req.Body, BodySet: true, Base: req.Base, ExpectedHead: req.Head, SSHIdentity: key})
		}
	default:
		err = errors.New("invalid Git operation")
	}
	mu.Lock()
	defer mu.Unlock()
	if err != nil {
		_ = send(map[string]string{"error": err.Error()})
		return
	}
	_ = send(map[string]any{"result": result})
}
