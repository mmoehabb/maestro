package agent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CreateSession asks agents such as Cursor to allocate an ID before launch.
// Arguments are passed directly to the configured executable, without a shell.
func (g Generic) CreateSession(ctx context.Context, dir string) (string, error) {
	if len(g.Config.SessionCreate) == 0 {
		return "", errors.New("no session creation command configured")
	}
	cmd := exec.CommandContext(ctx, g.Config.Executable(), g.Config.SessionCreate...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("agent %s: %w", g.Name, err)
	}
	id := strings.TrimSpace(string(b))
	if id == "" || len(id) > 512 || strings.ContainsAny(id, " \t\r\n\x00\x1b") {
		return "", fmt.Errorf("agent %s returned an invalid session ID", g.Name)
	}
	return id, nil
}

// DiscoveryWindow bounds native metadata to one launch. Before is exclusive.
type DiscoveryWindow struct {
	Start, Before time.Time
	StrictStart   bool
}

func (w DiscoveryWindow) lowerBound() time.Time {
	if w.StrictStart {
		return w.Start
	}
	return w.Start.Add(-time.Second)
}

func (w DiscoveryWindow) contains(ts time.Time) bool {
	return !ts.IsZero() && !ts.Before(w.lowerBound()) && (w.Before.IsZero() || ts.Before(w.Before))
}

// DiscoverSession matches identity metadata to a unique task worktree.
func (g Generic) DiscoverSession(ctx context.Context, dir string, window DiscoveryWindow) (string, error) {
	if g.Config.SessionFile != "" {
		f, err := os.Open(filepath.Join(dir, g.Config.SessionFile))
		if os.IsNotExist(err) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return "", err
		}
		fileWindow := window
		fileWindow.StrictStart = true
		if !fileWindow.contains(info.ModTime()) {
			return "", nil
		}
		b, err := io.ReadAll(io.LimitReader(f, 513))
		if err != nil {
			return "", err
		}
		id := strings.TrimSpace(string(b))
		if len(id) > 512 || strings.ContainsAny(id, "\r\n\x00") {
			return "", errors.New("invalid session ID file")
		}
		return id, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch g.Config.Preset {
	case "crush", "kilo":
		args := []string{"session", "list", "--format", "json"}
		if g.Config.Preset == "crush" {
			args = []string{"session", "list", "--json"}
		}
		cmd := exec.CommandContext(ctx, g.Config.Executable(), args...)
		cmd.Dir = dir
		cmd.WaitDelay = time.Second
		var out limitedBuffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return "", err
		}
		var entries []struct {
			ID, UUID, Directory string
			Created             json.RawMessage
		}
		if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
			return "", err
		}
		var id string
		var latest time.Time
		for _, e := range entries {
			if e.Directory != "" && !sameDirectory(e.Directory, dir) {
				continue
			}
			var created time.Time
			var text string
			if json.Unmarshal(e.Created, &text) == nil {
				created, _ = time.Parse(time.RFC3339Nano, text)
			} else {
				var millis int64
				if json.Unmarshal(e.Created, &millis) == nil {
					created = time.UnixMilli(millis)
				}
			}
			if window.contains(created) && created.After(latest) {
				id, latest = e.ID, created
				if e.UUID != "" {
					id = e.UUID
				}
			}
		}
		return id, nil
	case "gemini":
		if override := os.Getenv("GEMINI_CLI_HOME"); override != "" {
			home = override
		}
		expected := fmt.Sprintf("%x", sha256.Sum256([]byte(dir)))
		var id string
		var latest time.Time
		err := filepath.WalkDir(filepath.Join(home, ".gemini", "tmp"), func(path string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Base(filepath.Dir(path)) != "chats" || !strings.HasPrefix(entry.Name(), "session-") {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return nil
			}
			defer f.Close()
			var meta struct {
				SessionID, ProjectHash, Kind string
				StartTime                    time.Time
			}
			if json.NewDecoder(io.LimitReader(f, 2<<20)).Decode(&meta) != nil {
				return nil
			}
			if meta.ProjectHash == expected && meta.Kind != "subagent" && meta.SessionID != "" && window.contains(meta.StartTime) && meta.StartTime.After(latest) {
				id, latest = meta.SessionID, meta.StartTime
			}
			return nil
		})
		return id, err
	case "kimi":
		return discoverKimi(ctx, filepath.Join(home, ".kimi-code", "sessions"), dir, window)
	case "codex":
		root := os.Getenv("CODEX_HOME")
		if root == "" {
			root = filepath.Join(home, ".codex")
		}
		return discoverCodex(ctx, filepath.Join(root, "sessions"), dir, window)
	case "agy":
		b, err := os.ReadFile(filepath.Join(home, ".gemini", "antigravity-cli", "cache", "last_conversations.json"))
		if os.IsNotExist(err) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		var entries map[string]string
		if err := json.Unmarshal(b, &entries); err != nil {
			return "", err
		}
		for path, id := range entries {
			if sameDirectory(path, dir) {
				if filepath.Base(id) != id || strings.ContainsAny(id, "/\\") {
					continue
				}
				if err := ctx.Err(); err != nil {
					return "", err
				}
				created, e := agyCreatedAt(ctx, filepath.Join(home, ".gemini", "antigravity-cli", "brain", id, ".system_generated", "logs", "transcript.jsonl"))
				if e != nil {
					continue
				}
				// A stale cache entry must never attach a fresh launch to an old session.
				if window.contains(created) {
					return id, nil
				}

			}
		}
	case "opencode":
		cmd := exec.CommandContext(ctx, g.Config.Executable(), "session", "list", "--format", "json")
		cmd.Dir = dir
		cmd.WaitDelay = time.Second
		var out limitedBuffer
		cmd.Stdout = &out
		err := cmd.Run()
		b := out.Bytes()
		if err != nil {
			id, fallbackErr := discoverOpenCodeDB(ctx, dir, window)
			if fallbackErr == nil {
				return id, nil
			}
			return "", errors.Join(err, fallbackErr)
		}
		var entries []struct {
			ID, Directory string
			Created       int64
		}
		if err := json.Unmarshal(b, &entries); err != nil {
			id, fallbackErr := discoverOpenCodeDB(ctx, dir, window)
			if fallbackErr == nil {
				return id, nil
			}
			return "", errors.Join(err, fallbackErr)
		}
		var id string
		var latest int64
		for _, e := range entries {
			if sameDirectory(e.Directory, dir) && window.contains(time.UnixMilli(e.Created)) && e.Created >= latest {
				latest, id = e.Created, e.ID
			}
		}
		return id, nil
	case "cline":
		return discoverCline(ctx, home, dir, window)
	case "qwen":
		return discoverQwen(ctx, home, dir, window)
	case "pi":
		return discoverPi(ctx, home, dir, window)
	case "vibe":
		return discoverVibe(ctx, home, dir, window)
	case "goose":
		return discoverGoose(ctx, g.Config.Executable(), home, dir, window)
	case "kiro":
		return discoverKiro(ctx, home, dir, window)
	case "droid":
		return discoverDroid(ctx, home, dir, window)
	case "auggie":
		return discoverAuggie(ctx, g.Config.Executable(), dir, window)
	}
	return "", nil
}

// Kimi Code writes state.json under sessions/<workDirKey>/<sessionId>/.
// Only identity metadata is read; conversation content stays with the agent.
func discoverKimi(ctx context.Context, root, dir string, window DiscoveryWindow) (string, error) {
	var id string
	var latest time.Time
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "state.json" {
			return nil
		}
		f, err := os.Open(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		defer f.Close()
		var state struct {
			WorkDir   string
			CreatedAt time.Time
		}
		// A file can be observed mid-write; retry on the next discovery tick.
		if json.NewDecoder(io.LimitReader(f, 2<<20)).Decode(&state) != nil {
			return nil
		}
		if state.WorkDir != "" && sameDirectory(state.WorkDir, dir) && window.contains(state.CreatedAt) && state.CreatedAt.After(latest) {
			id, latest = filepath.Base(filepath.Dir(path)), state.CreatedAt
		}
		return nil
	})
	return id, err
}

func sameDirectory(a, b string) bool {
	aa, errA := filepath.EvalSymlinks(a)
	bb, errB := filepath.EvalSymlinks(b)
	if errA == nil && errB == nil {
		return aa == bb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func discoverCodex(ctx context.Context, root, dir string, window DiscoveryWindow) (string, error) {
	var id string
	var latest time.Time
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || filepath.Ext(path) != ".jsonl" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// Filesystem timestamps can lag the clock used for session metadata.
		if info.ModTime().Before(window.Start.Add(-time.Second)) {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 4096), 2<<20)
		var record struct {
			Type    string
			Payload struct{ ID, Cwd, Timestamp string }
		}
		if scanner.Scan() {
			_ = json.Unmarshal(scanner.Bytes(), &record)
		}
		_ = f.Close()
		if record.Type != "session_meta" || !sameDirectory(record.Payload.Cwd, dir) {
			return nil
		}
		created, err := time.Parse(time.RFC3339Nano, record.Payload.Timestamp)
		if err != nil {
			created = info.ModTime()
		}
		if window.contains(created) && created.After(latest) {
			id, latest = record.Payload.ID, created
		}
		return nil
	})
	return id, err
}

func (g Generic) Hints() []string {
	if g.Config.InputHints != nil {
		return g.Config.InputHints
	}
	if g.UsesNativePrompts() {
		// Codex redraws approval dialogs; inspect their current screen instead
		// of matching conversation text or stale terminal output.
		return nil
	}
	return []string{"allow command?", "approve?", "do you want to proceed?", "allow this command", "permission required"}
}

// Identity needs only the first timestamp, not a healthy conversation parser.
func agyCreatedAt(ctx context.Context, path string) (time.Time, error) {
	if err := ctx.Err(); err != nil {
		return time.Time{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, err
	}
	defer f.Close()
	var first map[string]json.RawMessage
	err = json.NewDecoder(io.LimitReader(f, 8<<20)).Decode(&first)
	if err != nil {
		return time.Time{}, err
	}
	if err := ctx.Err(); err != nil {
		return time.Time{}, err
	}
	return stamp(first["created_at"]), nil
}
