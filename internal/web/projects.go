package web

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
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
	repo, err := app.Workspace(ctx, dir)
	if err != nil {
		return store.Project{}, err
	}
	return db.EnsureProject(ctx, store.Project{NoWorktree: app.NoWorktree(ctx), Root: repo.Root, Remote: repo.Remote, DefaultBranch: repo.DefaultBranch})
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
// external daemon already owns the project, the web attaches to it while
// browsers watch (taking the daemon lease) and falls back to read-only
// daemon streams when a desktop TUI holds the lease.
type Project struct {
	ID      int64
	Root    string
	service *core.TaskService
	runtime *core.Runtime
	server  *daemon.Server
	address string
	notice  string

	mu          sync.Mutex
	done        chan struct{}
	closed      bool
	cancel      context.CancelFunc
	client      *daemon.Client
	clientDone  chan struct{}
	clientPanes map[int64]*term.Pane
	streamRefs  int
}

// streamMode describes how a browser terminal connects to a task's agent.
type streamMode int

const (
	streamLocal    streamMode = iota // the web server owns the runtime
	streamClient                     // the web server holds the daemon lease
	streamReadOnly                   // a desktop TUI holds the lease; view only
)

func newProject(ctx context.Context, id int64, root string, paths config.Paths) (*Project, error) {
	service, err := app.Open(ctx, root, paths)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &Project{ID: id, Root: root, service: service, done: make(chan struct{}), cancel: cancel, clientPanes: map[int64]*term.Pane{}}
	if address, err := daemon.Endpoint(paths.DataDir, service.Repo.Key()); err == nil {
		p.address = address
	}
	if service.Remote != nil {
		// Daemon-owned project: browser streams attach on demand.
		return p, nil
	}
	runtime, err := service.OpenRuntime()
	if err != nil {
		cancel()
		_ = service.Store.Close()
		return nil, err
	}
	p.runtime = runtime
	if p.address != "" {
		p.server = &daemon.Server{Runtime: runtime, Notifier: notify.Desktop{}}
		serveErr := make(chan error, 1)
		go func() { serveErr <- p.server.Serve(ctx, p.address) }()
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
	if p.closed {
		p.mu.Unlock()
		return nil, fmt.Errorf("project is shutting down")
	}
	if p.runtime != nil {
		p.mu.Unlock()
		return p.runtime.EnsureStarted(task, defaultCols, defaultRows)
	}
	client := p.client
	p.mu.Unlock()
	if client == nil {
		return nil, fmt.Errorf("%s", p.Notice())
	}
	pane, err := client.Start(task, defaultCols, defaultRows, false)
	if err != nil {
		return nil, err
	}
	p.trackPane(task.ID, pane)
	return pane, nil
}

func (p *Project) trackPane(taskID int64, pane *term.Pane) {
	p.mu.Lock()
	p.clientPanes[taskID] = pane
	p.mu.Unlock()
}

// attachedPane returns the tracked daemon-client pane for a task.
func (p *Project) attachedPane(taskID int64) *term.Pane {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.clientPanes[taskID]
}

// Live reports whether the web server can reach a running agent right now:
// it owns the runtime or holds the daemon lease.
func (p *Project) Live() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runtime != nil || p.client != nil
}

// beginStream prepares live streaming for a task. Projects with an in-process
// runtime stream directly; daemon-owned projects attach while browsers watch
// (taking the daemon lease) and fall back to a read-only daemon stream when a
// desktop TUI holds the lease. Every stream that begins must call
// releaseStream when it finishes.
func (p *Project) beginStream(ctx context.Context, task store.Task) (*term.Pane, streamMode, string) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, streamReadOnly, "project is shutting down"
	}
	if p.runtime != nil {
		p.mu.Unlock()
		return p.pane(task.ID), streamLocal, ""
	}
	if p.client != nil {
		p.streamRefs++
		client := p.client
		p.mu.Unlock()
		pane, err := client.Start(task, defaultCols, defaultRows, false)
		if err != nil {
			p.releaseStream()
			return nil, streamReadOnly, err.Error()
		}
		p.trackPane(task.ID, pane)
		return pane, streamClient, ""
	}
	p.mu.Unlock()

	client, err := daemon.Attach(ctx, p.address)
	if err != nil {
		return nil, streamReadOnly, attachNotice(err)
	}
	p.mu.Lock()
	if p.client != nil {
		// A concurrent begin attached first; discard the duplicate lease.
		p.streamRefs++
		winner := p.client
		p.mu.Unlock()
		_ = client.Close()
		pane, err := winner.Start(task, defaultCols, defaultRows, false)
		if err != nil {
			p.releaseStream()
			return nil, streamReadOnly, err.Error()
		}
		p.trackPane(task.ID, pane)
		return pane, streamClient, ""
	}
	p.client = client
	p.clientDone = make(chan struct{})
	done := p.clientDone
	p.streamRefs = 1
	p.mu.Unlock()
	p.startClientPump(client, done)
	pane, err := client.Start(task, defaultCols, defaultRows, false)
	if err != nil {
		p.releaseStream()
		return nil, streamReadOnly, err.Error()
	}
	p.trackPane(task.ID, pane)
	return pane, streamClient, ""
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

// startClientPump drains the attached client's event stream: it keeps pane
// views fresh and detaches when the daemon connection is lost.
func (p *Project) startClientPump(client *daemon.Client, done chan struct{}) {
	go func() {
		for {
			select {
			case <-done:
				return
			case <-p.done:
				return
			case ev, ok := <-client.EventStream():
				if !ok {
					return
				}
				if ev.Pane != nil && ev.TaskID != 0 {
					p.trackPane(ev.TaskID, ev.Pane)
				}
				if ev.Err != nil {
					p.detachClient(client, done)
					return
				}
			}
		}
	}()
}

// releaseStream drops one browser stream reference and detaches the daemon
// client when the last one leaves, freeing the lease for the desktop TUI.
func (p *Project) releaseStream() {
	p.mu.Lock()
	if p.streamRefs > 0 {
		p.streamRefs--
	}
	var client *daemon.Client
	var done chan struct{}
	if p.streamRefs == 0 && p.client != nil && !p.closed {
		client, done = p.client, p.clientDone
		p.client, p.clientDone = nil, nil
		p.clientPanes = map[int64]*term.Pane{}
	}
	p.mu.Unlock()
	if client != nil {
		if done != nil {
			close(done)
		}
		_ = client.Close()
	}
}

// detachClient force-releases a lost client connection.
func (p *Project) detachClient(client *daemon.Client, done chan struct{}) {
	p.mu.Lock()
	if p.client != client {
		p.mu.Unlock()
		return
	}
	p.client = nil
	p.clientDone = nil
	p.clientPanes = map[int64]*term.Pane{}
	p.mu.Unlock()
	close(done)
	_ = client.Close()
}

// attachNotice explains why a browser stream degraded to read-only.
func attachNotice(err error) string {
	if strings.Contains(err.Error(), "already attached") {
		return "the desktop TUI is attached to this project; the terminal is read-only until it detaches (reload to take control)"
	}
	return "live terminal unavailable: " + err.Error()
}

func (p *Project) Create(ctx context.Context, in core.NewTask) (store.Task, error) {
	return p.service.Create(ctx, in)
}

// SwitchOptions describes an agent switch requested from the browser.
type SwitchOptions struct {
	Target    string
	Fresh     bool
	Force     bool
	Confirmed bool
}

// switchErrorCode classifies a switch failure so the browser can offer the
// matching retry: a fresh session or a forced switch.
func switchErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, core.ErrFreshStartRequired):
		return "fresh"
	case errors.Is(err, core.ErrInterruptRequired):
		return "busy"
	case errors.Is(err, core.ErrHandoffFailed):
		return "handoff"
	}
	return ""
}

// errNoLiveAgent explains why agent control is unavailable when the web server
// neither owns the runtime nor holds the daemon lease.
func (p *Project) errNoLiveAgent() error {
	if notice := p.Notice(); notice != "" {
		return errors.New(notice)
	}
	return errors.New("live agent control is unavailable: the desktop TUI is attached to this project; reload the page to take control")
}

// Switch replaces the task's agent. A runtime the web server owns switches
// locally; a daemon-owned project asks the daemon that holds the project lock.
// The returned code and message explain why a switch was refused, so the caller
// can offer a fresh or forced retry.
func (p *Project) Switch(ctx context.Context, task store.Task, opts SwitchOptions) (store.Task, string, string, error) {
	var err error
	if p.runtime != nil {
		switch {
		case opts.Force:
			_, err = p.runtime.SwitchForce(ctx, task, opts.Target, defaultCols, defaultRows, opts.Fresh)
		case opts.Fresh:
			_, err = p.runtime.SwitchFresh(ctx, task, opts.Target, defaultCols, defaultRows, opts.Confirmed)
		default:
			_, err = p.runtime.Switch(ctx, task, opts.Target, defaultCols, defaultRows, opts.Confirmed)
		}
	} else {
		var client *daemon.Client
		p.mu.Lock()
		client = p.client
		p.mu.Unlock()
		if client == nil {
			return task, "", "", p.errNoLiveAgent()
		}
		var pane *term.Pane
		switch {
		case opts.Force:
			pane, err = client.SwitchForce(ctx, task, opts.Target, defaultCols, defaultRows, opts.Fresh)
		case opts.Fresh:
			pane, err = client.SwitchFresh(ctx, task, opts.Target, defaultCols, defaultRows, opts.Confirmed)
		default:
			pane, err = client.Switch(ctx, task, opts.Target, defaultCols, defaultRows, opts.Confirmed)
		}
		if err == nil && pane != nil {
			// The daemon replaced the pane; keep the browser stream on it.
			p.trackPane(task.ID, pane)
		}
	}
	if err != nil {
		return task, switchErrorCode(err), err.Error(), err
	}
	// The database owns the selected agent, including a pending failed switch.
	updated, findErr := p.service.Find(ctx, task.Slug)
	if findErr != nil {
		return task, "", "", findErr
	}
	return updated, "", "", nil
}

// Stop ends the task's agent and saves its final history.
func (p *Project) Stop(ctx context.Context, task store.Task) error {
	if p.runtime != nil {
		p.runtime.Stop(task.ID)
		return nil
	}
	p.mu.Lock()
	client := p.client
	p.mu.Unlock()
	if client == nil {
		return p.errNoLiveAgent()
	}
	// Propagate daemon failures instead of reporting a stop that never happened.
	return client.Call(ctx, "stop", core.Request{TaskID: task.ID}, nil)
}

// Restart starts the task's agent again from scratch: the current session is
// dropped and a fresh native session begins, keeping the saved history.
func (p *Project) Restart(ctx context.Context, task store.Task) (store.Task, error) {
	if p.runtime != nil {
		if _, err := p.runtime.Start(task, defaultCols, defaultRows, true); err != nil {
			return task, err
		}
	} else {
		p.mu.Lock()
		client := p.client
		p.mu.Unlock()
		if client == nil {
			return task, p.errNoLiveAgent()
		}
		pane, err := client.Start(task, defaultCols, defaultRows, true)
		if err != nil {
			return task, err
		}
		if pane != nil {
			// The daemon replaced the pane; keep the browser stream on it.
			p.trackPane(task.ID, pane)
		}
	}
	updated, err := p.service.Find(ctx, task.Slug)
	if err != nil {
		return task, nil
	}
	return updated, nil
}

// Diff returns the worktree diff against the task's base branch.
func (p *Project) Diff(ctx context.Context, task store.Task) (git.DiffResult, error) {
	if p.service.NoWorktree {
		return git.DiffResult{}, errors.New("diff is unavailable in no-worktree mode")
	}
	return git.WorktreeDiff(ctx, task.Worktree, task.BaseBranch)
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
	client, done := p.client, p.clientDone
	p.client, p.clientDone = nil, nil
	p.mu.Unlock()
	close(p.done)
	p.cancel()
	if client != nil {
		if done != nil {
			close(done)
		}
		_ = client.Close()
	}
	if p.runtime != nil {
		_ = p.runtime.Close()
	}
	_ = p.service.Store.Close()
}
