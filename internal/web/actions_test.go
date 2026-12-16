package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/testutil"
)

// decodeJSON parses a JSON response body into a generic map.
func decodeJSON(t *testing.T, body string) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return value
}

// taskPrefix builds the API prefix for one task.
func taskPrefix(projectID, taskID int64) string {
	return "/api/projects/" + strconv.FormatInt(projectID, 10) +
		"/tasks/" + strconv.FormatInt(taskID, 10)
}

func TestWebPRDraft(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	projectID, taskID := setupTask(t, ts.URL, testutil.Repo(t))
	prefix := ts.URL + taskPrefix(projectID, taskID)
	c := client(t)
	status, body := request(t, c, http.MethodGet, prefix+"/pr-draft", "")
	if status != http.StatusOK {
		t.Fatalf("draft: %d %s", status, body)
	}
	draft := decodeJSON(t, body)
	if draft["title"] != "Web check" || draft["base"] != "main" || draft["head"] == "" || draft["head_sha"] == "" ||
		!strings.Contains(fmt.Sprint(draft["body"]), "## Goal\n\nhello") {
		t.Fatalf("unexpected draft: %v", draft)
	}
}

func TestWebSwitchAgentFresh(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	base := ts.URL
	repo := testutil.Repo(t)
	projectID, taskID := setupTask(t, base, repo)
	prefix := base + taskPrefix(projectID, taskID)

	// The first session is running before the switch replaces it.
	eventually(t, 10*time.Second, func() bool {
		_, out := request(t, c, http.MethodGet, prefix+"/output", "")
		return strings.Contains(out, `"attached":true`) && strings.Contains(out, "ready new")
	}, "agent never started")

	status, body := request(t, c, http.MethodPost, prefix+"/switch",
		encodeBody(t, map[string]any{"target": "fake", "fresh": true, "confirmed": true}))
	if status != http.StatusOK {
		t.Fatalf("fresh switch: %d %s", status, body)
	}
	task := decodeJSON(t, body)
	if task["agent"] != "fake" {
		t.Fatalf("switched task agent: %v", task["agent"])
	}

	// A fresh switch starts a new agent session, so the pane generation moves.
	eventually(t, 10*time.Second, func() bool {
		_, out := request(t, c, http.MethodGet, prefix+"/history", "")
		var history struct {
			Sessions []struct {
				ID int64 `json:"id"`
			} `json:"sessions"`
		}
		if err := json.Unmarshal([]byte(out), &history); err != nil {
			return false
		}
		return len(history.Sessions) >= 2
	}, "fresh switch did not start a second session")

	// Switching without a target is rejected.
	status, _ = request(t, c, http.MethodPost, prefix+"/switch", `{}`)
	if status != http.StatusBadRequest {
		t.Fatalf("switch without target: %d", status)
	}
}

func TestWebSwitchAgentForceReportsHandoff(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	base := ts.URL
	repo := testutil.Repo(t)
	projectID, taskID := setupTask(t, base, repo)
	prefix := base + taskPrefix(projectID, taskID)

	// A forced switch never asks the outgoing agent for a handoff, so it
	// succeeds even when the agent cannot write one.
	status, body := request(t, c, http.MethodPost, prefix+"/switch",
		encodeBody(t, map[string]any{"target": "fake", "force": true, "confirmed": true}))
	if status != http.StatusOK {
		t.Fatalf("force switch: %d %s", status, body)
	}
}

// TestSwitchErrorCode verifies the retry classification the browser relies on.
func TestSwitchErrorCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{core.ErrFreshStartRequired, "fresh"},
		{core.ErrInterruptRequired, "busy"},
		{core.ErrHandoffFailed, "handoff"},
		{errors.New("unknown agent"), ""},
	}
	for _, tc := range cases {
		if got := switchErrorCode(tc.err); got != tc.want {
			t.Fatalf("switchErrorCode(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	// Wrapped errors keep their classification.
	wrapped := fmt.Errorf("no native session ID: %w", core.ErrFreshStartRequired)
	if got := switchErrorCode(wrapped); got != "fresh" {
		t.Fatalf("wrapped fresh switch code = %q", got)
	}
}

func TestWebStopAgent(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	base := ts.URL
	repo := testutil.Repo(t)
	projectID, taskID := setupTask(t, base, repo)
	prefix := base + taskPrefix(projectID, taskID)

	eventually(t, 10*time.Second, func() bool {
		_, out := request(t, c, http.MethodGet, prefix+"/output", "")
		return strings.Contains(out, `"attached":true`)
	}, "agent never started")

	status, body := request(t, c, http.MethodPost, prefix+"/stop", "{}")
	if status != http.StatusNoContent {
		t.Fatalf("stop: %d %s", status, body)
	}

	// The agent is gone: the pane reports a terminal state. A stop that had to
	// kill the process reports "crashed" with a negative exit code.
	eventually(t, 10*time.Second, func() bool {
		_, out := request(t, c, http.MethodGet, prefix+"/output", "")
		return strings.Contains(out, `"state":"exited"`) || strings.Contains(out, `"state":"crashed"`)
	}, "agent kept running after stop")

	// The final output is saved to the session history.
	status, body = request(t, c, http.MethodGet, prefix+"/history", "")
	if status != http.StatusOK || !strings.Contains(body, `"sessions"`) {
		t.Fatalf("history after stop: %d %s", status, body)
	}
}

func TestWebTaskDiff(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	base := ts.URL
	repo := testutil.Repo(t)
	projectID, taskID := setupTask(t, base, repo)
	prefix := base + taskPrefix(projectID, taskID)

	status, body := request(t, c, http.MethodGet, prefix+"/diff", "")
	if status != http.StatusOK {
		t.Fatalf("diff: %d %s", status, body)
	}
	diff := decodeJSON(t, body)
	if _, ok := diff["patch"]; !ok {
		t.Fatalf("diff response has no patch: %s", body)
	}
	if diff["base"] == "" {
		t.Fatalf("diff response has no base branch: %s", body)
	}

	// A change in the worktree shows up in the patch.
	worktree := taskWorktree(t, c, base, projectID, taskID)
	if err := os.WriteFile(filepath.Join(worktree, "diff-check.txt"), []byte("hello diff\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, body = request(t, c, http.MethodGet, prefix+"/diff", "")
	if status != http.StatusOK {
		t.Fatalf("diff after change: %d %s", status, body)
	}
	diff = decodeJSON(t, body)
	// A new file is untracked, so it is reported separately from the patch.
	if !strings.Contains(diff["untracked"].(string), "diff-check.txt") {
		t.Fatalf("diff missed the new file: %s", body)
	}

	// A tracked change shows up in the patch itself.
	testutil.Git(t, worktree, "add", "diff-check.txt")
	status, body = request(t, c, http.MethodGet, prefix+"/diff", "")
	if status != http.StatusOK {
		t.Fatalf("diff after staging: %d %s", status, body)
	}
	diff = decodeJSON(t, body)
	if !strings.Contains(diff["patch"].(string), "diff-check.txt") {
		t.Fatalf("diff missed the staged file: %s", body)
	}
}

// taskWorktree reads the worktree path of a task from the task list.
func taskWorktree(t *testing.T, c *http.Client, base string, projectID, taskID int64) string {
	t.Helper()
	status, body := request(t, c, http.MethodGet,
		base+"/api/projects/"+strconv.FormatInt(projectID, 10)+"/tasks", "")
	if status != http.StatusOK {
		t.Fatalf("list tasks: %d %s", status, body)
	}
	var tasks []struct {
		ID       int64  `json:"id"`
		Worktree string `json:"worktree"`
	}
	if err := json.Unmarshal([]byte(body), &tasks); err != nil {
		t.Fatalf("decode tasks: %v", err)
	}
	for _, task := range tasks {
		if task.ID == taskID {
			return task.Worktree
		}
	}
	t.Fatalf("task %d not found in %s", taskID, body)
	return ""
}

func TestWebWorkflowArchiveUnchanged(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	base := ts.URL
	repo := testutil.Repo(t)
	projectID, taskID := setupTask(t, base, repo)
	prefix := base + taskPrefix(projectID, taskID)

	// Archiving still stops the agent and archives the session.
	status, body := request(t, c, http.MethodPost, prefix+"/workflow",
		encodeBody(t, map[string]any{"action": "archive", "stop_agent": true}))
	if status != http.StatusOK {
		t.Fatalf("archive: %d %s", status, body)
	}
	task := decodeJSON(t, body)
	if task["lifecycle"] != "archived" {
		t.Fatalf("archived lifecycle: %v", task["lifecycle"])
	}

	// An archived task is hidden from the default listing.
	status, body = request(t, c, http.MethodGet, base+"/api/projects/"+strconv.FormatInt(projectID, 10)+"/tasks", "")
	if status != http.StatusOK || strings.Contains(body, `"id":`+strconv.FormatInt(taskID, 10)) {
		t.Fatalf("archived task still listed: %d %s", status, body)
	}
}

func TestWebRestartAgentFresh(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	base := ts.URL
	repo := testutil.Repo(t)
	projectID, taskID := setupTask(t, base, repo)
	prefix := base + taskPrefix(projectID, taskID)

	eventually(t, 10*time.Second, func() bool {
		_, out := request(t, c, http.MethodGet, prefix+"/output", "")
		return strings.Contains(out, `"attached":true`) && strings.Contains(out, "ready new")
	}, "agent never started")

	status, body := request(t, c, http.MethodPost, prefix+"/restart", "{}")
	if status != http.StatusOK {
		t.Fatalf("restart: %d %s", status, body)
	}

	// A restart starts a new agent session, so the pane generation moves.
	eventually(t, 10*time.Second, func() bool {
		_, out := request(t, c, http.MethodGet, prefix+"/history", "")
		var history struct {
			Sessions []struct {
				ID int64 `json:"id"`
			} `json:"sessions"`
		}
		if err := json.Unmarshal([]byte(out), &history); err != nil {
			return false
		}
		return len(history.Sessions) >= 2
	}, "restart did not start a second session")
}

func TestWebTaskActionsRejectUnknownTask(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	base := ts.URL
	repo := testutil.Repo(t)
	projectID, _ := setupTask(t, base, repo)
	prefix := base + "/api/projects/" + strconv.FormatInt(projectID, 10) + "/tasks/999999"

	status, _ := request(t, c, http.MethodPost, prefix+"/switch", `{"target":"fake"}`)
	if status != http.StatusNotFound {
		t.Fatalf("switch on unknown task: %d", status)
	}
	status, _ = request(t, c, http.MethodPost, prefix+"/stop", "{}")
	if status != http.StatusNotFound {
		t.Fatalf("stop on unknown task: %d", status)
	}
	status, _ = request(t, c, http.MethodPost, prefix+"/restart", "{}")
	if status != http.StatusNotFound {
		t.Fatalf("restart on unknown task: %d", status)
	}
	status, _ = request(t, c, http.MethodGet, prefix+"/diff", "")
	if status != http.StatusNotFound {
		t.Fatalf("diff on unknown task: %d", status)
	}
}
