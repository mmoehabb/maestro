package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mmoehabb/maestro/internal/daemon"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/forge"
	"github.com/mmoehabb/maestro/internal/forge/codeberg"
	"github.com/mmoehabb/maestro/internal/forge/github"
	"github.com/mmoehabb/maestro/internal/forge/gitlab"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/store"
)

type workspaceModeKey struct{}

func WithNoWorktree(ctx context.Context) context.Context {
	return context.WithValue(ctx, workspaceModeKey{}, true)
}

func NoWorktree(ctx context.Context) bool {
	enabled, _ := ctx.Value(workspaceModeKey{}).(bool)
	return enabled
}

func Workspace(ctx context.Context, dir string) (git.Repo, error) {
	if !NoWorktree(ctx) {
		return git.Discover(ctx, dir)
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return git.Repo{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return git.Repo{}, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return git.Repo{}, err
	}
	if !info.IsDir() {
		return git.Repo{}, fmt.Errorf("workspace must be a directory: %s", root)
	}
	return git.Repo{Root: root, CommonDir: "directory:" + root}, nil
}

func Open(ctx context.Context, dir string, paths config.Paths) (*core.TaskService, error) {
	s, err := OpenLocal(ctx, dir, paths)
	if err != nil {
		return nil, err
	}
	if err = s.DiscoverTasks(ctx); err != nil {
		_ = s.Store.Close()
		return nil, err
	}
	return s, nil
}

// DirectoryDatabase stores sessions created without worktrees.
const DirectoryDatabase = "maestro-directory.db"

// OpenLocal bypasses discovery so conflicting checkpoints can be reconciled.
func OpenLocal(ctx context.Context, dir string, paths config.Paths) (*core.TaskService, error) {
	repo, err := Workspace(ctx, dir)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(paths, repo.Root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(paths.DataDir, "locks"), 0o700); err != nil {
		return nil, err
	}
	dbName := "maestro.db"
	if NoWorktree(ctx) {
		dbName = DirectoryDatabase
	}
	db, err := store.Open(ctx, filepath.Join(paths.DataDir, dbName))
	if err != nil {
		return nil, err
	}
	project, err := db.EnsureProject(ctx, store.Project{Root: repo.Root, Remote: repo.Remote, DefaultBranch: repo.DefaultBranch})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	var provider forge.Provider
	if !NoWorktree(ctx) {
		provider = github.New(cfg.GitHub.Token)
		host := forge.RemoteHost(repo.Remote)
		if host == "gitlab.com" || (cfg.GitLab.Host != "" && strings.EqualFold(host, cfg.GitLab.Host)) {
			provider = gitlab.New(host, cfg.GitLab.Token)
		} else if host == "codeberg.org" || (cfg.Codeberg.Host != "" && strings.EqualFold(host, cfg.Codeberg.Host)) {
			provider = codeberg.New(host, cfg.Codeberg.Token)
		}
	}
	service := &core.TaskService{
		NoWorktree: NoWorktree(ctx),
		Forge:      provider, DataDir: paths.DataDir,
		Config: cfg, Repo: repo, Project: project, Store: db,
		LockPath: filepath.Join(paths.DataDir, "locks", repo.Key()+".lock"),
	}
	address, err := daemon.Endpoint(paths.DataDir, repo.Key())
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	probe, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err = daemon.Probe(probe, address); err == nil {
		service.Remote = daemon.Remote{Address: address}
	}
	return service, nil
}
