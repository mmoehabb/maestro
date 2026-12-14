package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gofrs/flock"

	"github.com/mmoehabb/maestro/internal/agent"
	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/forge"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/portable"
	"github.com/mmoehabb/maestro/internal/store"
)

type TaskService struct {
	Remote     Caller
	Forge      forge.Provider
	DataDir    string
	Config     config.Config
	Repo       git.Repo
	NoWorktree bool
	Project    store.Project
	Store      *store.Store
	LockPath   string
	mu         sync.Mutex
	lock       *flock.Flock
}

type NewTask struct{ Title, Agent, Base, Prompt string }

func Slug(title string) string {
	var b strings.Builder
	separator := false
	for _, c := range strings.ToLower(strings.TrimSpace(title)) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			if separator && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(c)
			separator = false
		} else {
			separator = true
		}
		if b.Len() >= 60 {
			break
		}
	}
	return b.String()
}

// Create serializes mutations with the future TUI's project lock. Listing does
// not acquire it, and remains available while a writer owns the project.
func (s *TaskService) Create(ctx context.Context, in NewTask) (store.Task, error) {
	if s.Remote != nil {
		var t store.Task
		err := s.Remote.Call(ctx, "create", Request{New: in}, &t)
		return t, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock != nil {
		return s.create(ctx, in)
	}
	lock := flock.New(s.LockPath)
	ok, err := lock.TryLock()
	if err != nil {
		return store.Task{}, err
	}
	if !ok {
		return store.Task{}, fmt.Errorf("this project is busy in another Maestro process")
	}
	defer lock.Close()
	return s.create(ctx, in)
}

func (s *TaskService) acquire() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock != nil {
		return fmt.Errorf("this service already has an active runtime")
	}
	lock := flock.New(s.LockPath)
	ok, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("this project is busy in another Maestro process")
	}
	s.lock = lock
	return nil
}

func (s *TaskService) release() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	return err
}

func (s *TaskService) HandoffTaskID(task store.Task) int64 {
	if s.NoWorktree {
		return task.ID
	}
	return 0
}

func (s *TaskService) Status(ctx context.Context, task store.Task) (git.Status, error) {
	if s.NoWorktree {
		return git.Status{}, nil
	}
	return git.WorktreeStatus(ctx, task.Worktree, task.BaseBranch)
}

// Keep handoffs private even if the directory becomes a Git checkout later.
func (s *TaskService) ensurePrivateDirectory() error {
	dir := filepath.Join(".maestro", "local")
	if err := portable.EnsureDirectory(s.Repo.Root, dir); err != nil {
		return err
	}
	name := filepath.Join(dir, ".gitignore")
	path := filepath.Join(s.Repo.Root, name)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return portable.WriteFile(s.Repo.Root, name, []byte("*\n"))
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s must be a regular file", path)
	}
	rules, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if strings.HasSuffix("\n"+strings.TrimRight(string(rules), "\r\n"), "\n*") {
		return nil
	}
	return portable.WriteFile(s.Repo.Root, name, append(rules, '\n', '*', '\n'))
}

func (s *TaskService) create(ctx context.Context, in NewTask) (store.Task, error) {
	in.Title = strings.TrimSpace(in.Title)
	slug := Slug(in.Title)
	if slug == "" {
		return store.Task{}, fmt.Errorf("title must contain at least one ASCII letter or digit")
	}
	if in.Agent == "" {
		in.Agent = s.Config.DefaultAgent
	}
	preset, ok := s.Config.Agents[in.Agent]
	if !ok {
		return store.Task{}, fmt.Errorf("unknown agent %q", in.Agent)
	}
	if err := (agent.Generic{Name: in.Agent, Config: preset}).ValidatePrompt(in.Prompt); err != nil {
		return store.Task{}, err
	}
	if s.NoWorktree && in.Base != "" {
		return store.Task{}, fmt.Errorf("--base is unavailable in no-worktree mode")
	}
	if in.Base == "" {
		in.Base = s.Repo.DefaultBranch
	}
	tasks, err := s.List(ctx, true)
	if err != nil {
		return store.Task{}, err
	}
	for _, t := range tasks {
		if t.Slug == slug {
			return store.Task{}, fmt.Errorf("task %q already exists; choose a different title", slug)
		}
	}
	if s.NoWorktree {
		if err := s.ensurePrivateDirectory(); err != nil {
			return store.Task{}, err
		}
		return s.Store.CreateTask(ctx, store.Task{ProjectID: s.Project.ID, Slug: slug, Title: in.Title, Goal: in.Prompt, Agent: in.Agent, Prompt: in.Prompt, Worktree: s.Repo.Root})
	}
	in.Base, err = s.Repo.StableBase(ctx, in.Base)
	if err != nil {
		return store.Task{}, err
	}
	t := store.Task{
		ProjectID: s.Project.ID, Slug: slug, Title: in.Title, Goal: in.Prompt,
		Agent: in.Agent, Prompt: in.Prompt, BaseBranch: in.Base, Branch: s.Config.Worktree.BranchPrefix + slug,
		Worktree: filepath.Join(s.Config.Worktree.Root, s.Repo.Key(), slug),
	}
	if err := s.Repo.CreateWorktree(ctx, git.WorktreeSpec{
		Path: t.Worktree, Branch: t.Branch, Base: t.BaseBranch,
		Copy: s.Config.Worktree.Copy, Setup: s.Config.Worktree.Setup,
	}); err != nil {
		return store.Task{}, err
	}
	created, err := s.Store.CreateTask(ctx, t)
	if err != nil {
		return store.Task{}, fmt.Errorf("save task: %w; worktree retained at %s (branch %s)", err, t.Worktree, t.Branch)
	}
	return created, nil
}

func (s *TaskService) List(ctx context.Context, all bool) ([]store.Task, error) {
	return s.Store.Tasks(ctx, s.Project.ID, all)
}
