package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gofrs/flock"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/handoff"
	"github.com/mmoehabb/maestro/internal/testutil"
)

func TestTasksSurviveRestartAndShareProjectLock(t *testing.T) {
	ctx := context.Background()
	dir := testutil.Repo(t)
	data := t.TempDir()
	paths := config.Paths{ConfigFile: filepath.Join(data, "config.toml"), DataDir: data}
	s, err := Open(ctx, dir, paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Store.Close() })
	first, err := s.Create(ctx, core.NewTask{Title: "Fix auth!", Prompt: "repair login"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Slug != "fix-auth" || first.Branch != "fix-auth" || first.Agent != "codex" || first.Prompt != "repair login" {
		t.Fatalf("bad task: %+v", first)
	}
	if _, err := s.Create(ctx, core.NewTask{Title: "Fix auth"}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := s.Create(ctx, core.NewTask{Title: "Unknown", Agent: "missing"}); err == nil {
		t.Fatal("unknown agent accepted")
	}
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	// Opening from a managed worktree must restore the main project's tasks.
	s, err = Open(ctx, first.Worktree, paths)
	if err != nil {
		t.Fatal(err)
	}
	lock := flock.New(s.LockPath)
	ok, err := lock.TryLock()
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	tasks, err := s.List(ctx, false)
	if err != nil || len(tasks) != 1 || tasks[0].ID != first.ID {
		t.Fatalf("restore under lock: %+v %v", tasks, err)
	}
	if _, err := s.Create(ctx, core.NewTask{Title: "Locked"}); err == nil {
		t.Fatal("mutation ignored lock")
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	second, err := s.Create(ctx, core.NewTask{Title: "Second"})
	if err != nil || second.TabOrder != 1 {
		t.Fatalf("second task: %+v %v", second, err)
	}
}

func TestDirectoryWorkspaceLifecycle(t *testing.T) {
	ctx := WithNoWorktree(t.Context())
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	data := t.TempDir()
	paths := config.Paths{DataDir: data}
	s, err := Open(ctx, dir, paths)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Store.Close()
	for _, title := range []string{"First", "Second"} {
		task, err := s.Create(ctx, core.NewTask{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if task.Worktree != s.Repo.Root || task.Branch != "" || task.BaseBranch != "" {
			t.Fatalf("unexpected checkout: %+v", task)
		}
		if err := handoff.Write(task.Worktree, title, s.HandoffTaskID(task)); err != nil {
			t.Fatal(err)
		}
	}
	tasks, err := s.List(ctx, false)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks: %v, %v", tasks, err)
	}
	for _, task := range tasks {
		content, err := os.ReadFile(filepath.Join(task.Worktree, handoff.Directory(task.ID), "handoff.md"))
		if err != nil || string(content) != task.Title {
			t.Fatalf("handoff for %s: %q, %v", task.Title, content, err)
		}
	}
	if _, err := s.Workflow(ctx, "first", "cleanup", core.WorkflowOptions{Force: true}); err == nil {
		t.Fatal("cleanup was accepted")
	}
	for _, action := range []func(context.Context, string) error{s.Archive, s.Reopen, s.Archive, s.DeleteArchived} {
		if err := action(ctx, "first"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".maestro", "local")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Fatalf("expected no Git directory, got %v", err)
	}
}

func TestDirectoryHandoffIgnoredByGit(t *testing.T) {
	dir := testutil.Repo(t)
	ctx := WithNoWorktree(t.Context())
	s, err := Open(ctx, dir, config.Paths{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Store.Close()
	task, err := s.Create(ctx, core.NewTask{Title: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err = handoff.Write(task.Worktree, "private conversation", task.ID); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, dir, "add", ".")
	if files := testutil.Git(t, dir, "ls-files", ".maestro/local"); files != "" {
		t.Fatalf("staged private files: %s", files)
	}
}
