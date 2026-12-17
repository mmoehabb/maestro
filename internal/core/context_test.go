package core_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/mmoehabb/maestro/internal/app"
	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/handoff"
	"github.com/mmoehabb/maestro/internal/store"
	"github.com/mmoehabb/maestro/internal/term"
	"github.com/mmoehabb/maestro/internal/testutil"
)

// TestContextAgentProcess speaks real fixture formats, but never invokes a model.
func TestContextAgentProcess(t *testing.T) {
	if os.Getenv("MAESTRO_CONTEXT_HELPER") != "1" {
		return
	}
	var args []string
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) < 3 {
		os.Exit(2)
	}
	kind, mode, id := args[0], args[1], args[2]
	if os.Getenv("MAESTRO_FAIL_STARTUP_AGENT") == kind {
		fmt.Println("startup failed before session initialization")
		delay, _ := time.ParseDuration(os.Getenv("MAESTRO_FAIL_STARTUP_DELAY"))
		time.Sleep(delay)
		os.Exit(7)
	}
	dir, _ := os.Getwd()
	var path string
	if kind == "codex" {
		path = filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "rollout-"+id+".jsonl")
	} else {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, ".gemini", "antigravity-cli", "brain", id, ".system_generated", "logs", "transcript.jsonl")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		os.Exit(2)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(2)
	}
	enc := json.NewEncoder(f)
	emit := func(event, content string) {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if kind == "codex" {
			var payload any
			ty := "event_msg"
			switch event {
			case "meta":
				ty = "session_meta"
				payload = map[string]any{"id": id, "cwd": dir, "timestamp": now}
			case "start":
				payload = map[string]any{"type": "task_started"}
			case "done":
				payload = map[string]any{"type": "task_complete"}
			default:
				ty = "response_item"
				payload = map[string]any{"type": "message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": content}}}
			}
			_ = enc.Encode(map[string]any{"type": ty, "timestamp": now, "payload": payload})
		} else {
			ty := "PLANNER_RESPONSE"
			if event == "start" {
				ty = "USER_INPUT"
			}
			if event == "meta" {
				return
			}
			_ = enc.Encode(map[string]any{"type": ty, "created_at": now, "step_index": time.Now().UnixNano(), "status": "DONE", "content": content})
		}
		_ = f.Sync()
	}
	if mode == "new" {
		emit("meta", "")
	}
	// Record both native ID and argv prompt in output for end-to-end assertions.
	fmt.Printf("ready %s %s %s\n", kind, mode, id)
	if len(args) > 3 {
		fmt.Println("prompt:", args[3])
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	go func() { <-signals; emit("message", "Final context saved on stop."); _ = f.Close(); os.Exit(0) }()
	input := bufio.NewScanner(os.Stdin)
	redraw := 0
	progress := ""
	for input.Scan() {
		line := ansi.Strip(input.Text())
		if strings.HasPrefix(line, "Wrap up this conversation") {
			if os.Getenv("MAESTRO_NO_CREDITS_AGENT") == kind {
				// An exhausted account answers instantly without writing the file.
				emit("start", "Writing handoff")
				fmt.Println("error: you have no credits left")
				emit("done", "No credits")
				continue
			}
			_, rest, _ := strings.Cut(line, "next steps to ")
			dest, _, _ := strings.Cut(rest, ". Write the complete file")
			emit("start", "Writing handoff")
			if err := os.WriteFile(dest, []byte("The login fix is complete. Agent-written handoff. "+progress), 0o600); err != nil {
				os.Exit(3)
			}
			emit("done", "Handoff ready")
			fmt.Println("handoff ready")
			continue
		}
		switch ansi.Strip(input.Text()) {
		case "progress":
			progress = "Progress persisted before restart."
			emit("message", progress)
			fmt.Println(progress)
		case "work":
			emit("start", "Continue the task.")
			fmt.Println("working")
		case "done":
			emit("message", "The login fix is complete.")
			emit("done", "The login fix is complete.")
			fmt.Println("complete")
		case "approve", "repaint":
			if ansi.Strip(input.Text()) == "approve" {
				emit("start", "Approve the command.")
			}
			redraw++
			fmt.Printf("\x1b[2J\x1b[HApproval redraw %d\r\nWould you like to run the following command?\r\n\r\n$ go test ./...\r\n\r\n› 1. Yes, proceed\r\n  2. No, and tell Codex what to do differently\r\n\r\nPress enter to confirm or esc to cancel", redraw)
		case "accept":
			fmt.Print("\x1b[2J\x1b[Hresumed command")
		case "exit":
			emit("message", "Final context saved on exit.")
			_ = f.Close()
			os.Exit(0)
		}
	}
	os.Exit(0)
}

func TestNativeApprovalPromptInteractionAndRecovery(t *testing.T) {
	s, r, task := contextRuntimeForAgent(t, "work-codex")
	p, err := r.Start(task, 40, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	sendLine(p, "approve")
	awaitPane(t, p, term.NeedsInput, "Approval redraw 1")
	revision := p.Snapshot(false).Revision
	p.Key(uv.Key{Code: uv.KeyDown}, false)
	p.Paste("repaint")
	if got := p.Snapshot(false); got.State != term.NeedsInput || got.Revision != revision {
		t.Fatal("editing/navigation consumed approval", got)
	}
	p.Key(uv.Key{Code: uv.KeyEnter}, false)
	awaitPane(t, p, term.NeedsInput, "Approval redraw 2")
	if got := p.Snapshot(false); got.Revision != revision {
		t.Fatal("menu repaint duplicated the transition", got)
	}
	// A native transcript failure and recovery must not dismiss the screen.
	session, err := s.Store.LatestAgentSession(context.Background(), task.ID, "work-codex")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "rollout-"+session.NativeID+".jsonl")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(append([]byte{}, b...), []byte("invalid\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
waitFailure:
	for {
		select {
		case event := <-r.Events:
			if event.Err != nil && strings.Contains(event.Err.Error(), "native transcript unavailable") {
				break waitFailure
			}
		case <-deadline:
			t.Fatal("native failure not observed")
		}
	}
	awaitPane(t, p, term.NeedsInput, "Approval redraw 2")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	// The watcher polls once a second even when an fsnotify event is missed.
	time.Sleep(1200 * time.Millisecond)
	awaitPane(t, p, term.NeedsInput, "Approval redraw 2")
	sendLine(p, "accept")
	awaitPane(t, p, term.Working, "resumed command")
	time.Sleep(200 * time.Millisecond)
	if p.Snapshot(false).State != term.Working {
		t.Fatal("silence completed native work after approval")
	}
	sendLine(p, "done")
	awaitPane(t, p, term.Done, "complete")
}

func TestAliasResumeRejectsNativeSessionFromLaterLaunch(t *testing.T) {
	s, r, task := contextRuntimeForAgent(t, "work-codex")
	ctx := contextTestContext(t)
	workConfig := s.Config.Agents[task.Agent]
	workConfig.GenerateSessionID = false
	s.Config.Agents[task.Agent] = workConfig
	s.Config.Agents["personal-codex"] = workConfig

	started := time.Now().Add(-time.Minute)
	work, err := s.Store.StartSession(ctx, task, "", started)
	if err != nil {
		t.Fatal(err)
	}
	// Starting another launch also closes an unfinished launch in the store.
	personalTask := task
	personalTask.Agent = "personal-codex"
	personalStarted := started.Add(10 * time.Second)
	if _, err := s.Store.StartSession(ctx, personalTask, "personal-id", personalStarted); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(os.Getenv("CODEX_HOME"), "sessions")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	record := fmt.Sprintf(`{"type":"session_meta","payload":{"id":"personal-id","cwd":%q,"timestamp":%q}}`,
		task.Worktree, personalStarted.Add(time.Second).Format(time.RFC3339Nano))
	if err := os.WriteFile(filepath.Join(root, "rollout-personal-id.jsonl"), []byte(record+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(task, 80, 24, false); !errors.Is(err, core.ErrFreshStartRequired) {
		t.Fatalf("resume should require a fresh launch, got %v", err)
	}
	saved, err := s.Store.LatestAgentSession(ctx, task.ID, task.Agent)
	if err != nil || saved.ID != work.ID || saved.NativeID != "" {
		t.Fatalf("launch should remain unbound: %+v, %v", saved, err)
	}
}

func TestAgentAliasesKeepSeparateSessions(t *testing.T) {
	s, r, task := contextRuntimeForAgent(t, "work-codex")
	s.Config.Agents["personal-codex"] = s.Config.Agents["work-codex"]
	ctx := contextTestContext(t)
	started, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, started, term.Done, "ready codex new")
	work, err := s.Store.LatestAgentSession(ctx, task.ID, "work-codex")
	if err != nil || work.NativeID == "" {
		t.Fatalf("work session: %+v, %v", work, err)
	}
	personalPane, err := r.SwitchForce(ctx, task, "personal-codex", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, personalPane, term.Done, "ready codex new")
	personal, err := s.Store.LatestAgentSession(ctx, task.ID, "personal-codex")
	if err != nil || personal.NativeID == "" || personal.NativeID == work.NativeID {
		t.Fatalf("personal session: %+v, %v", personal, err)
	}
	resumed, err := r.SwitchForce(ctx, task, "work-codex", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, resumed, term.Done, "ready codex resume")
	latest, err := s.Store.LatestAgentSession(ctx, task.ID, "work-codex")
	if err != nil || latest.NativeID != work.NativeID {
		t.Fatalf("resumed session: %+v, %v", latest, err)
	}

	r.Stop(task.ID)
	delete(s.Config.Agents, "work-codex")
	if _, err := r.Start(task, 80, 24, false); err == nil || !strings.Contains(err.Error(), "agent is no longer configured: work-codex") {
		t.Fatalf("start with removed agent: %v", err)
	}
	history, err := s.History(ctx, task.Slug)
	if err != nil || len(history.Sessions) != 3 {
		t.Fatalf("history after removing the agent: %+v, %v", history, err)
	}
}

func contextRuntime(t *testing.T) (*core.TaskService, *core.Runtime, store.Task) {
	t.Helper()
	return contextRuntimeForAgent(t, "codex")
}

func contextRuntimeForAgent(t *testing.T, agentName string) (*core.TaskService, *core.Runtime, store.Task) {
	t.Helper()
	t.Setenv("MAESTRO_CONTEXT_HELPER", "1")
	configureFakeAgentRace(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	s, err := app.Open(context.Background(), testutil.Repo(t), config.Paths{ConfigFile: filepath.Join(data, "config.toml"), DataDir: data})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Store.Close() })
	for _, name := range []string{"codex", "agy"} {
		s.Config.Agents[name] = config.Agent{Preset: name, Cmd: []string{exe}, GenerateSessionID: true, New: []string{"-test.run=^TestContextAgentProcess$", "--", name, "new", "{{.SessionID}}", "{{.Prompt}}"}, Resume: []string{"-test.run=^TestContextAgentProcess$", "--", name, "resume", "{{.SessionID}}", "{{.Prompt}}"}}
	}
	s.Config.Agents[agentName] = s.Config.Agents["codex"]
	s.Config.Activity.IdleAfter = "100ms"
	task, err := s.Create(context.Background(), core.NewTask{Title: "Login fix", Agent: agentName, Prompt: "Fix authentication"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.OpenRuntime()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return s, r, task
}

func awaitPane(t *testing.T, p *term.Pane, state term.State, text string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		s := p.Snapshot(true)
		if s.State == state && strings.Contains(s.Screen, text) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("pane did not reach %s/%q: %+v", state, text, p.Snapshot(true))
}
func sendLine(p *term.Pane, s string) { p.Paste(s); p.Key(uv.Key{Code: uv.KeyEnter}, false) }

func TestTaskBasePreservesGitContext(t *testing.T) {
	for _, base := range []string{"HEAD", "@", "HEAD~1", "main~1", "main", "origin/main", "detached default"} {
		t.Run(base, func(t *testing.T) {
			s, r, _ := contextRuntime(t)
			ctx := contextTestContext(t)
			testutil.Git(t, s.Repo.Root, "commit", "--allow-empty", "-m", "advance source")
			testutil.Git(t, s.Repo.Root, "update-ref", "refs/remotes/origin/main", "HEAD")
			requested := base
			if base == "detached default" {
				testutil.Git(t, s.Repo.Root, "checkout", "--detach")
				var err error
				s.Repo, err = git.Discover(ctx, s.Repo.Root)
				if err != nil {
					t.Fatal(err)
				}
				requested = ""
			}
			task, err := r.Create(ctx, core.NewTask{Title: "Base context", Agent: "codex", Base: requested})
			if err != nil {
				t.Fatal(err)
			}
			if (base == "main" || base == "origin/main") && task.BaseBranch != base {
				t.Fatal("named base changed", task.BaseBranch)
			}
			if err = os.WriteFile(filepath.Join(task.Worktree, "base-fix.txt"), []byte("committed task work\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			testutil.Git(t, task.Worktree, "add", "base-fix.txt")
			testutil.Git(t, task.Worktree, "commit", "-m", "implement-base-context-task")
			status, err := s.Status(ctx, task)
			if err != nil || status.Commits != 1 {
				t.Fatal("base hid task commit", task.BaseBranch, status, err)
			}
			saved, err := s.Find(ctx, task.Slug)
			if err != nil || saved.BaseBranch != task.BaseBranch {
				t.Fatal("stable base was not persisted", saved, err)
			}
			p, err := r.Switch(ctx, saved, "agy", 80, 24, true)
			if err != nil {
				t.Fatal(err)
			}
			awaitPane(t, p, term.Done, "ready agy new")
			brief, err := os.ReadFile(filepath.Join(task.Worktree, ".maestro", "local", "handoff.md"))
			if err != nil || !strings.Contains(string(brief), "implement-base-context-task") || !strings.Contains(string(brief), "base-fix.txt") {
				t.Fatal("handoff lost committed Git context", string(brief), err)
			}
		})
	}
}

func TestContextSwitchResumeAndHistorySurvivesDeletion(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	original, err := s.Store.LatestAgentSession(ctx, task.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	sendLine(p, "work")
	// Wait for the native start to be observed, then exceed the quiet timeout.
	time.Sleep(1300 * time.Millisecond)
	awaitPane(t, p, term.Working, "working")
	if p.Snapshot(false).State != term.Working {
		t.Fatal("native work completed on silence", p.Snapshot(true))
	}
	waitCtx, cancelWait := context.WithTimeout(ctx, 300*time.Millisecond)
	if _, err = r.Switch(waitCtx, task, "agy", 80, 24, false); !errors.Is(err, context.Canceled) {
		t.Fatal("busy switch did not wait", err)
	}
	cancelWait()
	sendLine(p, "done")
	awaitPane(t, p, term.Done, "complete")
	p, err = r.Switch(ctx, task, "agy", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
	b, err := os.ReadFile(filepath.Join(task.Worktree, ".maestro", "local", "handoff.md"))
	if err != nil || !strings.Contains(string(b), "login fix") {
		t.Fatal("context missing", string(b), err)
	}
	if !strings.Contains(strings.ReplaceAll(strings.Join(p.Scrollback(), ""), "\n", ""), "handoff.md first") {
		t.Fatalf("handoff instruction not delivered. Expected: %s\nGot: %s", handoff.Prompt(task.Worktree), strings.Join(p.Scrollback(), "\n"))
	}
	sendLine(p, "work")
	time.Sleep(1200 * time.Millisecond)
	sendLine(p, "done")
	awaitPane(t, p, term.Done, "complete")
	p, err = r.Switch(ctx, task, "codex", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex resume")
	resumed, err := s.Store.LatestAgentSession(ctx, task.ID, "codex")
	if err != nil || resumed.NativeID != original.NativeID {
		t.Fatal("wrong resume identity", original, resumed, err)
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	h, err := s.History(ctx, task.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Sessions) != 3 || len(h.Handoffs) != 2 {
		t.Fatal("missing switch history", h)
	}
	keys := map[string]bool{}
	for _, turn := range h.Turns {
		if turn.SourceKey == "" {
			continue
		}
		key := fmt.Sprintf("%s/%s", h.Sessions[turn.SessionID-1].Agent, turn.SourceKey)
		if keys[key] {
			t.Fatal("duplicated native turn", key)
		}
		keys[key] = true
	}
	before, _ := json.Marshal(h)
	if err = os.RemoveAll(task.Worktree); err != nil {
		t.Fatal(err)
	}
	if err = os.RemoveAll(os.Getenv("CODEX_HOME")); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	s.Store, err = store.Open(ctx, filepath.Join(filepath.Dir(s.Config.Worktree.Root), "maestro.db"))
	if err != nil {
		t.Fatal(err)
	}
	h, err = s.History(ctx, task.Slug)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(h)
	if string(before) != string(after) {
		t.Fatal("history depended on worktree/source files")
	}
}

func TestSwitchPreflightAndPendingRecovery(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	s.Config.Agents["missing"] = config.Agent{Cmd: []string{filepath.Join(t.TempDir(), "absent")}}
	if _, err = r.Switch(ctx, task, "missing", 80, 24, false); err == nil {
		t.Fatal("missing executable accepted")
	}
	select {
	case <-p.Done():
		t.Fatal("preflight stopped outgoing process")
	default:
	}
	// A publication failure must leave the outgoing conversation selected and alive.
	dir := filepath.Join(task.Worktree, ".maestro", "local")
	if err = os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(dir, "handoff.md")
	if err = os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Switch(ctx, task, "agy", 80, 24, false); err == nil {
		t.Fatal("invalid handoff destination accepted")
	}
	pending, err := s.Store.PendingHandoff(ctx, task.ID)
	if err != nil || pending.ID != 0 {
		t.Fatal(pending, err)
	}
	if err = os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Done():
		t.Fatal("publication failure stopped outgoing agent")
	default:
	}
	current, err := s.Find(ctx, task.Slug)
	if err != nil || current.Agent != task.Agent {
		t.Fatal("failed publication changed agent", current, err)
	}
	p, err = r.Switch(ctx, task, "agy", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
	if !strings.Contains(strings.ReplaceAll(strings.Join(p.Scrollback(), ""), "\n", ""), "handoff.md first") {
		t.Fatal("retry lost handoff prompt")
	}
	sendLine(p, "work") // Native targets acknowledge delivery with a new turn.
	pending, err = s.Store.PendingHandoff(ctx, task.ID)
	deadline := time.Now().Add(4 * time.Second)
	for err == nil && pending.ID != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		pending, err = s.Store.PendingHandoff(ctx, task.ID)
	}
	if err != nil || pending.ID != 0 {
		t.Fatal(pending, err)
	}
}

func TestConcurrentStopSwitchAndClose(t *testing.T) {
	_, r, task := contextRuntime(t)
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	var wg sync.WaitGroup
	wg.Go(func() { r.Stop(task.ID) })
	wg.Go(func() { _, _ = r.Switch(contextTestContext(t), task, "agy", 80, 24, true) })
	wg.Go(func() { _ = r.Close() })
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(12 * time.Second):
		t.Fatal("concurrent lifecycle operations deadlocked")
	}
}

func TestManualPromptSwitchAndFreshRestart(t *testing.T) {
	s, r, task := contextRuntime(t)
	preset := s.Config.Agents["agy"]
	preset.ManualPrompt = true
	s.Config.Agents["agy"] = preset
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	p, err = r.Switch(contextTestContext(t), task, "agy", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
	if strings.Contains(strings.Join(p.Scrollback(), "\n"), "prompt:") {
		t.Fatal("manual agent received injected prompt")
	}
	p, err = r.Start(task, 80, 24, true)
	if err != nil {
		t.Fatal("fresh manual restart inherited original agent prompt", err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
}

func TestSwitchFreshRecoversSelectedTarget(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	target := task
	target.Agent = "agy"
	// A historical target launch for which identity discovery never succeeded.
	if _, err := s.Store.StartSession(ctx, target, "", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	if _, err = r.Switch(ctx, task, "agy", 80, 24, false); !errors.Is(err, core.ErrFreshStartRequired) {
		t.Fatal(err)
	}
	current, err := s.Find(ctx, task.Slug)
	if err != nil || current.Agent != "codex" {
		t.Fatal(current, err)
	}
	if pending, err := s.Store.PendingHandoff(ctx, task.ID); err != nil || pending.ID != 0 {
		t.Fatal(pending, err)
	}
	sendLine(p, "work")
	time.Sleep(1200 * time.Millisecond)
	waitCtx, cancelWait := context.WithTimeout(ctx, 300*time.Millisecond)
	if _, err = r.SwitchFresh(waitCtx, task, "agy", 80, 24, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	cancelWait()
	sendLine(p, "done")
	awaitPane(t, p, term.Done, "complete")
	fresh, err := r.SwitchFresh(ctx, task, "agy", 80, 24, true)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, fresh, term.Done, "ready agy new")
	current, err = s.Find(ctx, task.Slug)
	if err != nil || current.Agent != "agy" {
		t.Fatal(current, err)
	}
	if !strings.Contains(strings.ReplaceAll(strings.Join(fresh.Scrollback(), ""), "\n", ""), "handoff.md first") {
		t.Fatalf("fresh target did not receive handoff. Got: %s", strings.Join(fresh.Scrollback(), "\n"))
	}
}

func TestFreshRestartPreservesPendingContext(t *testing.T) {
	for _, mode := range []string{"switch", "restart"} {
		t.Run(mode, func(t *testing.T) {
			s, r, task := contextRuntime(t)
			ctx := contextTestContext(t)
			p, err := r.Start(task, 80, 24, false)
			if err != nil {
				t.Fatal(err)
			}
			awaitPane(t, p, term.Done, "ready codex new")
			p, err = r.Switch(ctx, task, "agy", 80, 24, true)
			if err != nil {
				t.Fatal(err)
			}
			awaitPane(t, p, term.Done, "ready agy new")
			pending, err := s.Store.PendingHandoff(ctx, task.ID)
			if err != nil || pending.ID == 0 {
				t.Fatal("expected unacknowledged handoff", pending, err)
			}
			// Save progress without starting a new turn, so the incoming handoff
			// remains unacknowledged. Do not depend on a shutdown signal handler.
			const progress = "Progress persisted before restart."
			sendLine(p, "progress")
			awaitPane(t, p, term.Done, progress)
			for {
				history, e := s.History(ctx, task.Slug)
				if e != nil {
					t.Fatal(e)
				}
				saved := false
				for _, turn := range history.Turns {
					if strings.Contains(turn.Content, progress) {
						saved = true
						break
					}
				}
				if saved {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("progress was not persisted", ctx.Err())
				case <-time.After(20 * time.Millisecond):
				}
			}

			if mode == "switch" {
				p, err = r.SwitchFresh(ctx, task, "agy", 80, 24, true)
			} else {
				p, err = r.Start(task, 80, 24, true)
			}
			if err != nil {
				t.Fatal(err)
			}
			awaitPane(t, p, term.Done, "ready agy new")
			if !strings.Contains(strings.ReplaceAll(strings.Join(p.Scrollback(), ""), "\n", ""), "handoff.md first") {
				t.Fatal("fresh agent did not receive handoff instruction")
			}
			content, err := os.ReadFile(filepath.Join(task.Worktree, ".maestro", "local", "handoff.md"))
			if err != nil || !strings.Contains(string(content), progress) {
				t.Fatal("fresh handoff lost persisted progress", string(content), err)
			}
			history, err := s.History(ctx, task.Slug)
			if err != nil || len(history.Handoffs) != 2 || history.Handoffs[0].DeliveredAt == nil || history.Handoffs[1].DeliveredAt != nil {
				t.Fatal("fresh launch did not retain the old and new handoffs", history.Handoffs, err)
			}
		})
	}
}

func TestSwitchSessionCreationFailureRetainsHandoff(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	original := s.Config.Agents["agy"]
	broken := original
	broken.GenerateSessionID = false
	broken.SessionCreate = []string{"-test.run=^TestContextAgentProcess$", "--", "agy", "new", "failed-session"}
	s.Config.Agents["agy"] = broken
	t.Setenv("MAESTRO_FAIL_STARTUP_AGENT", "agy")
	if _, err = r.Switch(ctx, task, "agy", 80, 24, true); err == nil {
		t.Fatal("expected session creation failure")
	}
	pending, err := s.Store.PendingHandoff(ctx, task.ID)
	if err != nil || pending.ID == 0 || pending.Agent != "agy" {
		t.Fatal("session creation failure lost pending context", pending, err)
	}
	current, err := s.Find(ctx, task.Slug)
	if err != nil || current.Agent != "agy" {
		t.Fatal("session creation failure lost selected target", current, err)
	}
	s.Config.Agents["agy"] = original
	t.Setenv("MAESTRO_FAIL_STARTUP_AGENT", "")
	p, err = r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
	if !strings.Contains(strings.ReplaceAll(strings.Join(p.Scrollback(), ""), "\n", ""), "handoff.md first") {
		t.Fatal("session creation retry lost handoff instruction")
	}
}

func TestNativeActivityRecoversSnapshot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows locking semantics prevent file replacement")
	}
	for _, failure := range []bool{false, true} {
		t.Run(fmt.Sprintf("readFailure=%t", failure), func(t *testing.T) {
			s, r, task := contextRuntime(t)
			p, err := r.Start(task, 80, 24, false)
			if err != nil {
				t.Fatal(err)
			}
			awaitPane(t, p, term.Done, "ready codex new")
			sendLine(p, "work")
			time.Sleep(1200 * time.Millisecond)
			awaitPane(t, p, term.Working, "working")
			session, err := s.Store.LatestAgentSession(context.Background(), task.ID, "codex")
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "rollout-"+session.NativeID+".jsonl")
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if failure {
				if err = os.Remove(path); err != nil {
					t.Fatal(err)
				}
				deadline := time.After(5 * time.Second)
			waitError:
				for {
					select {
					case e := <-r.Events:
						if e.Err != nil && strings.Contains(e.Err.Error(), "native transcript unavailable") {
							break waitError
						}
					case <-deadline:
						t.Fatal("read failure not observed")
					}
				}
			}
			replacement := path + ".replacement"
			if err = os.WriteFile(replacement, b, 0o600); err != nil {
				t.Fatal(err)
			}
			if err = os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
			time.Sleep(1500 * time.Millisecond)
			awaitPane(t, p, term.Working, "working")
		})
	}
}

func TestMalformedHistoryStillAllowsAgentWrittenHandoff(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	sendLine(p, "done")
	awaitPane(t, p, term.Done, "complete")
	session, err := s.Store.LatestAgentSession(ctx, task.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "rollout-"+session.NativeID+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("malformed\n"); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	sendLine(p, "work")
	awaitPane(t, p, term.Done, "working")
	if _, err = r.Switch(ctx, task, "agy", 80, 24, true); err != nil {
		t.Fatal(err)
	}
	h, err := s.History(ctx, task.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if h.Sessions[0].NativeComplete {
		t.Fatal("partial import marked complete")
	}
	b, err := os.ReadFile(filepath.Join(task.Worktree, ".maestro", "local", "handoff.md"))
	if err != nil || !strings.Contains(string(b), "Agent-written handoff.") {
		t.Fatal(string(b), err)
	}
}

func TestSwitchRejectsUndeliverableHandoff(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(fmt.Sprintf("resume=%t", resume), func(t *testing.T) {
			s, r, task := contextRuntime(t)
			ctx := contextTestContext(t)
			if resume {
				target := task
				target.Agent = "agy"
				if _, err := s.Store.StartSession(ctx, target, "saved-target", time.Now().Add(-time.Hour)); err != nil {
					t.Fatal(err)
				}
			}
			p, err := r.Start(task, 80, 24, false)
			if err != nil {
				t.Fatal(err)
			}
			awaitPane(t, p, term.Done, "ready codex new")
			original := s.Config.Agents["agy"]
			broken := original
			if resume {
				broken.Resume = broken.Resume[:len(broken.Resume)-1]
			} else {
				broken.New = broken.New[:len(broken.New)-1]
			}
			s.Config.Agents["agy"] = broken
			if _, err = r.Switch(ctx, task, "agy", 80, 24, true); err == nil || !strings.Contains(err.Error(), "cannot deliver the prompt") {
				t.Fatal(err)
			}
			select {
			case <-p.Done():
				t.Fatal("validation stopped outgoing agent")
			default:
			}
			current, err := s.Find(ctx, task.Slug)
			if err != nil || current.Agent != "codex" {
				t.Fatal(current, err)
			}
			h, err := s.History(ctx, task.Slug)
			if err != nil || len(h.Handoffs) != 0 {
				t.Fatal("undelivered handoff recorded", h.Handoffs, err)
			}
			s.Config.Agents["agy"] = original
			p, err = r.Switch(ctx, task, "agy", 80, 24, true)
			if err != nil {
				t.Fatal(err)
			}
			mode := "new"
			if resume {
				mode = "resume"
			}
			awaitPane(t, p, term.Done, "ready agy "+mode)
			if !strings.Contains(strings.ReplaceAll(strings.Join(p.Scrollback(), ""), "\n", ""), "handoff.md first") {
				t.Fatal("handoff instruction not delivered")
			}
		})
	}
}

func TestStartupCrashRetainsHandoffAcrossRestart(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	t.Setenv("MAESTRO_FAIL_STARTUP_AGENT", "agy")
	t.Setenv("MAESTRO_FAIL_STARTUP_DELAY", "2500ms") // Outlast the generic startup fallback.
	p, err = r.Switch(ctx, task, "agy", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Crashed, "startup failed")
	r.Stop(task.ID) // Join final persistence, not only the process.
	pending, err := s.Store.PendingHandoff(ctx, task.ID)
	if err != nil || pending.ID == 0 {
		t.Fatal("startup crash consumed handoff", pending, err)
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	s.Store, err = store.Open(ctx, filepath.Join(filepath.Dir(s.Config.Worktree.Root), "maestro.db"))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Store.PendingHandoff(ctx, task.ID)
	if err != nil || saved.ID != pending.ID || saved.Content != pending.Content {
		t.Fatal("restart lost pending context", saved, err)
	}
	t.Setenv("MAESTRO_FAIL_STARTUP_AGENT", "")
	r, err = s.OpenRuntime()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// Recovery explicitly starts fresh because the failed target never created
	// the generated native ID. Even this path must retain the original handoff.
	p, err = r.Start(task, 80, 24, true)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
	if !strings.Contains(strings.ReplaceAll(strings.Join(p.Scrollback(), ""), "\n", ""), "handoff.md first") {
		t.Fatal("recovery lost handoff instruction")
	}
	sendLine(p, "work")
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		saved, err = s.Store.PendingHandoff(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.ID == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("initialized agent never acknowledged handoff")
}

func TestNotesPersistAndReachNextAgent(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	notes := "Keep API compatibility.\nTODO: cover session expiry."
	if err := s.SetNotes(ctx, task.Slug, "outside writer"); err == nil {
		t.Fatal("CLI notes bypassed runtime lock")
	}
	if err := r.SetNotes(ctx, task, notes); err != nil {
		t.Fatal(err)
	}
	task, err := s.Find(ctx, task.Slug)
	if err != nil || task.Notes != notes {
		t.Fatal(task, err)
	}
	p, err := r.Switch(ctx, task, "agy", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
	content, err := os.ReadFile(filepath.Join(task.Worktree, ".maestro", "local", "handoff.md"))
	if err != nil || !strings.Contains(string(content), notes) {
		t.Fatal("notes missing from handoff", string(content), err)
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	if err = s.SetNotes(ctx, task.Slug, ""); err != nil {
		t.Fatal(err)
	}
	h, err := s.History(ctx, task.Slug)
	if err != nil || h.Task.Notes != "" {
		t.Fatal(h.Task, err)
	}
	count := 0
	for _, e := range h.Events {
		if e.Kind == "notes_updated" {
			count++
		}
	}
	if count != 2 {
		t.Fatal("missing notes timeline events", count)
	}
}

func TestGenericHandoffAcknowledgesLiveStartup(t *testing.T) {
	s, r, task := contextRuntime(t)
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s.Config.Agents["fake"] = config.Agent{Cmd: []string{exe}, GenerateSessionID: true, New: []string{"-test.run=^TestAgentProcess$", "--", "new", "{{.SessionID}}", "{{.Prompt}}"}, Resume: []string{"-test.run=^TestAgentProcess$", "--", "resume", "{{.SessionID}}", "{{.Prompt}}"}}
	p, err := r.Switch(contextTestContext(t), task, "fake", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready new")
	pending, err := s.Store.PendingHandoff(context.Background(), task.ID)
	if err != nil || pending.ID == 0 {
		t.Fatal("generic handoff consumed before startup window", pending, err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		pending, err = s.Store.PendingHandoff(context.Background(), task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if pending.ID == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("generic handoff not acknowledged after live startup")
}

func TestPendingHandoffRetargetPreservesContent(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	const content = "Agent-authored decisions and next steps."
	if err := s.Store.PrepareHandoff(ctx, task.ID, 0, "agy", content); err != nil {
		t.Fatal(err)
	}
	p, err := r.Switch(ctx, task, "codex", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	latest, err := s.Find(ctx, task.Slug)
	if err != nil || latest.Agent != "codex" {
		t.Fatal("retarget did not persist task agent", latest, err)
	}
	h, err := s.Store.History(ctx, latest)
	if err != nil || len(h.Handoffs) != 1 || h.Handoffs[0].Agent != "codex" || h.Handoffs[0].Content != content || h.Handoffs[0].ToSession == 0 {
		t.Fatal("retarget lost handoff association or content", h.Handoffs, err)
	}
}

func TestSwitchReportsHandoffFailureWhenTurnEndsWithoutFile(t *testing.T) {
	t.Setenv("MAESTRO_NO_CREDITS_AGENT", "codex")
	core.SetHandoffDoneGrace(t, 500*time.Millisecond)
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	started := time.Now()
	if _, err = r.Switch(ctx, task, "agy", 80, 24, false); !errors.Is(err, core.ErrHandoffFailed) {
		t.Fatalf("expected ErrHandoffFailed, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 8*time.Second {
		t.Fatalf("handoff failure took %s to report", elapsed)
	}
	current, err := s.Find(ctx, task.Slug)
	if err != nil || current.Agent != "codex" {
		t.Fatal("failed handoff changed the task agent", current, err)
	}
	if p.Snapshot(false).State == term.Exited {
		t.Fatal("failed handoff stopped the outgoing agent")
	}
	if pending, err := s.Store.PendingHandoff(ctx, task.ID); err != nil || pending.ID != 0 {
		t.Fatal("failed handoff left a pending handoff", pending, err)
	}
	// The stuck user can now force the switch.
	switched, err := r.SwitchForce(ctx, task, "agy", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, switched, term.Done, "ready agy new")
	if current, err = s.Find(ctx, task.Slug); err != nil || current.Agent != "agy" {
		t.Fatal(current, err)
	}
}

func TestSwitchForceSkipsAgentHandoff(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	p, err := r.Start(task, 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready codex new")
	sendLine(p, "work")
	time.Sleep(300 * time.Millisecond)

	switched, err := r.SwitchForce(ctx, task, "agy", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, switched, term.Done, "ready agy new")
	current, err := s.Find(ctx, task.Slug)
	if err != nil || current.Agent != "agy" {
		t.Fatal(current, err)
	}
	if !strings.Contains(strings.ReplaceAll(strings.Join(switched.Scrollback(), ""), "\n", ""), "handoff.md first") {
		t.Fatalf("target did not receive handoff. Got: %s", strings.Join(switched.Scrollback(), "\n"))
	}
	h, err := s.Store.History(ctx, current)
	if err != nil || len(h.Handoffs) != 1 || h.Handoffs[0].Agent != "agy" {
		t.Fatal("expected recorded handoff for agy", h.Handoffs, err)
	}
	if p.Snapshot(false).State != term.Exited {
		t.Fatalf("expected outgoing pane to exit, got %v", p.Snapshot(false).State)
	}
}

func TestSwitchForceWhenOutgoingCannotResume(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	if _, err := s.Store.StartSession(ctx, task, "", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Switch(ctx, task, "agy", 80, 24, false); !errors.Is(err, core.ErrHandoffFailed) {
		t.Fatalf("expected ErrHandoffFailed, got %v", err)
	}
	p, err := r.SwitchForce(ctx, task, "agy", 80, 24, false)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
	current, err := s.Find(ctx, task.Slug)
	if err != nil || current.Agent != "agy" {
		t.Fatal(current, err)
	}
}

func TestSwitchForceStillRequiresFreshConfirmation(t *testing.T) {
	s, r, task := contextRuntime(t)
	ctx := contextTestContext(t)
	target := task
	target.Agent = "agy"
	if _, err := s.Store.StartSession(ctx, target, "", time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SwitchForce(ctx, task, "agy", 80, 24, false); !errors.Is(err, core.ErrFreshStartRequired) {
		t.Fatalf("expected ErrFreshStartRequired, got %v", err)
	}
	p, err := r.SwitchForce(ctx, task, "agy", 80, 24, true)
	if err != nil {
		t.Fatal(err)
	}
	awaitPane(t, p, term.Done, "ready agy new")
}

func contextTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}
