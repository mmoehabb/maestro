package web

import (
	"context"
	"fmt"
	"sort"
	"sync"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/mmoehabb/maestro/internal/app"
	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/daemon"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/notify"
	"github.com/mmoehabb/maestro/internal/store"
	"github.com/mmoehabb/maestro/internal/term"
)

const (
	defaultCols  = 120
	defaultRows  = 32
	enterKeyCode = 13
)

var uvKeyEnter = uv.Key{Code: enterKeyCode}

type registry struct {
	paths config.Paths
	mu    sync.Mutex
	items map[int64]*Project
}

func newRegistry(paths config.Paths) *registry {
	return &registry{paths: paths, items: map[int64]*Project{}}
}

func (r *registry) get(id int64) (*Project, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.items[id]
	return p, ok
}

func (r *registry) add(ctx context.Context, db *store.Store, dir string) (store.Project, error) {
	repo, err := git.Discover(ctx, dir)
	if err != nil {
		return store.Project{}, err
	}
	return db.EnsureProject(ctx, store.Project{Root: repo.Root, Remote: repo.Remote, DefaultBranch: repo.DefaultBranch})
}

func (r *registry) open(ctx context.Context, id int64, root string) (*Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.items[id]; ok {
		return p, nil
	}
	p, err := newProject(ctx, id, root, r.paths)
	if err != nil {
		return nil, err
	}
	r.items[id] = p
	return p, nil
}

func (r *registry) closeAll() {
	r.mu.Lock()
	items := r.items
	r.items = map[int64]*Project{}
	r.mu.Unlock()
	for _, p := range items {
		p.Close()
	}
}

// Project owns one repository's runtime inside the web server process. When an
// external daemon already owns the project the handle degrades to observe
// mode: tasks and workflows stay available, but live terminal access stays
// with the daemon's attached TUI.
type Project struct {
	ID      int64
	Root    string
	service *core.TaskService
	runtime *core.Runtime
	server  *daemon.Server
	notice  string

	mu     sync.Mutex
	done   chan struct{}
	closed bool
	cancel context.CancelFunc
}

func newProject(ctx context.Context, id int64, root string, paths config.Paths) (*Project, error) {
	service, err := app.Open(ctx, root, paths)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &Project{ID: id, Root: root, service: service, done: make(chan struct{}), cancel: cancel}
	if service.Remote != nil {
		p.notice = "this project is managed by a running Maestro daemon; run 'maestro daemon stop' in it to control agents from the web app"
		return p, nil
	}
	runtime, err := service.OpenRuntime()
	if err != nil {
		cancel()
		_ = service.Store.Close()
		return nil, err
	}
	p.runtime = runtime
	if address, err := daemon.Endpoint(paths.DataDir, service.Repo.Key()); err == nil {
		p.server = &daemon.Server{Runtime: runtime, Notifier: notify.Desktop{}}
		serveErr := make(chan error, 1)
		go func() { serveErr <- p.server.Serve(ctx, address) }()
		go func() {
			select {
			case err := <-serveErr:
				if err != nil {
					p.setNotice("terminal sharing for the desktop TUI is unavailable: " + err.Error())
				}
			case <-ctx.Done():
			}
		}()
	}
	// Mirror the TUI attach behavior: every unarchived task gets its agent
	// started or resumed so sessions are live as soon as the project opens.
	if tasks, err := service.List(ctx, false); err == nil {
		for _, t := range tasks {
			_, _ = runtime.EnsureStarted(t, defaultCols, defaultRows)
		}
	}
	// The runtime event channel must always be drained; emit blocks otherwise.
	go func() {
		for {
			select {
			case <-p.done:
				return
			case _, ok := <-runtime.Events:
				if !ok {
					return
				}
			}
		}
	}()
	return p, nil
}

func (p *Project) setNotice(notice string) {
	p.mu.Lock()
	p.notice = notice
	p.mu.Unlock()
}

// Notice explains degraded capabilities, if any.
func (p *Project) Notice() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.notice
}

func (p *Project) pane(taskID int64) *term.Pane {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.runtime == nil {
		return nil
	}
	for _, info := range p.runtime.Panes() {
		if info.TaskID == taskID {
			return info.Pane
		}
	}
	return nil
}

// EnsureStarted launches or resumes the task's agent and returns its pane.
func (p *Project) EnsureStarted(task store.Task) (*term.Pane, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, fmt.Errorf("project is shutting down")
	}
	if p.runtime == nil {
		return nil, fmt.Errorf("%s", p.notice)
	}
	return p.runtime.EnsureStarted(task, defaultCols, defaultRows)
}

// Agents lists configured agent identifiers and the default agent.
func (p *Project) Agents() ([]string, string) {
	names := make([]string, 0, len(p.service.Config.Agents))
	for name := range p.service.Config.Agents {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, p.service.Config.DefaultAgent
}

func (p *Project) Create(ctx context.Context, in core.NewTask) (store.Task, error) {
	return p.service.Create(ctx, in)
}

func (p *Project) Workflow(ctx context.Context, slug, action string, opts core.WorkflowOptions) (store.Task, error) {
	// A runtime the web server owns holds the project lock, so mutations must
	// go through it; otherwise the service routes through the daemon or its
	// own lock.
	if p.runtime != nil {
		task, err := p.service.Find(ctx, slug)
		if err != nil {
			return store.Task{}, err
		}
		return p.runtime.Workflow(ctx, task, action, opts)
	}
	return p.service.Workflow(ctx, slug, action, opts)
}

func (p *Project) Find(ctx context.Context, slug string) (store.Task, error) {
	return p.service.Find(ctx, slug)
}

func (p *Project) SetNotes(ctx context.Context, slug, notes string) error {
	if p.runtime != nil {
		task, err := p.service.Find(ctx, slug)
		if err != nil {
			return err
		}
		return p.runtime.SetNotes(ctx, task, notes)
	}
	return p.service.SetNotes(ctx, slug, notes)
}

func (p *Project) Rename(ctx context.Context, slug, title string) error {
	if p.runtime != nil {
		task, err := p.service.Find(ctx, slug)
		if err != nil {
			return err
		}
		return p.runtime.Rename(ctx, task, title)
	}
	return p.service.Rename(ctx, slug, title)
}

func (p *Project) Checkpoint(ctx context.Context, slug string) (string, error) {
	if p.runtime != nil {
		task, err := p.service.Find(ctx, slug)
		if err != nil {
			return "", err
		}
		return p.runtime.Checkpoint(ctx, task)
	}
	return p.service.Checkpoint(ctx, slug)
}

func (p *Project) History(ctx context.Context, slug string) (store.History, error) {
	return p.service.History(ctx, slug)
}

// Close stops the in-process runtime (agents save their history first) and
// releases the project lock. Safe to call twice.
func (p *Project) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.mu.Unlock()
	close(p.done)
	p.cancel()
	if p.runtime != nil {
		_ = p.runtime.Close()
	}
	_ = p.service.Store.Close()
}
