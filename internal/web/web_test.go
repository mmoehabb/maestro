package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mmoehabb/maestro/internal/testutil"
)

func TestWebAuthFlow(t *testing.T) {
	ts := newTestServer(t, AuthOptions{Required: true, Password: "sekret"})
	c := client(t)
	base := ts.URL

	status, _ := request(t, c, http.MethodGet, base+"/api/health", "")
	if status != http.StatusOK {
		t.Fatalf("health blocked: %d", status)
	}
	status, _ = request(t, c, http.MethodGet, base+"/api/projects", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("protected endpoint without login: %d", status)
	}
	status, body := request(t, c, http.MethodPost, base+"/api/login", `{"password":"wrong"}`)
	if status != http.StatusUnauthorized || !strings.Contains(body, "invalid password") {
		t.Fatalf("wrong password: %d %s", status, body)
	}
	status, _ = request(t, c, http.MethodPost, base+"/api/login", `{"password":"sekret"}`)
	if status != http.StatusNoContent {
		t.Fatalf("login: %d", status)
	}
	status, body = request(t, c, http.MethodGet, base+"/api/projects", "")
	if status != http.StatusOK || body != "[]\n" {
		t.Fatalf("projects after login: %d %q", status, body)
	}
	status, _ = request(t, c, http.MethodPost, base+"/api/logout", "")
	if status != http.StatusNoContent {
		t.Fatalf("logout: %d", status)
	}
	status, _ = request(t, c, http.MethodGet, base+"/api/projects", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("protected endpoint after logout: %d", status)
	}
}

func TestWebProjectLifecycle(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	base := ts.URL
	repo := testutil.Repo(t)

	status, body := request(t, c, http.MethodPost, base+"/api/projects", encodeBody(t, map[string]string{"path": repo}))
	if status != http.StatusCreated {
		t.Fatalf("add project: %d %s", status, body)
	}
	id := extractID(t, body)
	idText := strconv.FormatInt(id, 10)
	testutil.Git(t, repo, "switch", "-c", "feature/base")
	testutil.Git(t, repo, "commit", "--allow-empty", "-m", "Feature base")
	wantBase := strings.TrimSpace(testutil.Git(t, repo, "rev-parse", "HEAD"))
	testutil.Git(t, repo, "update-ref", "refs/remotes/origin/feature/base", wantBase)
	testutil.Git(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	testutil.Git(t, repo, "switch", "main")

	status, body = request(t, c, http.MethodGet, base+"/api/projects/"+idText, "")
	if status != http.StatusOK || !strings.Contains(body, `"fake"`) || !strings.Contains(body, `"default_agent":"fake"`) {
		t.Fatalf("project detail: %d %s", status, body)
	}

	status, body = request(t, c, http.MethodGet, base+"/api/projects/"+idText+"/branches", "")
	if status != http.StatusOK || !strings.Contains(body, `"local":["feature/base","main"]`) ||
		!strings.Contains(body, `"remote":["origin/feature/base"]`) ||
		!strings.Contains(body, `"default_agent":"fake"`) {
		t.Fatalf("session options: %d %s", status, body)
	}

	status, body = request(t, c, http.MethodPost, base+"/api/projects/"+idText+"/tasks",
		`{"title":"Web check","agent":"fake","base":"refs/heads/feature/base","prompt":"hello"}`)
	if status != http.StatusCreated || strings.Contains(body, "warning") {
		t.Fatalf("create task: %d %s", status, body)
	}
	var task struct {
		Worktree string `json:"worktree"`
	}
	if err := json.Unmarshal([]byte(body), &task); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(testutil.Git(t, task.Worktree, "rev-parse", "HEAD")); got != wantBase {
		t.Fatalf("worktree HEAD = %s, want %s", got, wantBase)
	}
	taskID := extractID(t, body)
	prefix := base + "/api/projects/" + idText + "/tasks/" + strconv.FormatInt(taskID, 10)

	// The agent session comes up and prints its banner on the rendered screen.
	eventually(t, 10*time.Second, func() bool {
		_, out := request(t, c, http.MethodGet, prefix+"/output", "")
		return strings.Contains(out, `"attached":true`) && strings.Contains(out, "ready new")
	}, "agent output never showed the ready banner")

	status, body = request(t, c, http.MethodGet, base+"/api/activity", "")
	var activity map[int64]map[int64]string
	if status != http.StatusOK || json.Unmarshal([]byte(body), &activity) != nil || activity[id][taskID] == "" {
		t.Fatalf("activity summary: %d %s", status, body)
	}

	// Sending a prompt reaches the agent and the reply shows up.
	status, _ = request(t, c, http.MethodPost, prefix+"/input", `{"text":"ping","submit":true}`)
	if status != http.StatusNoContent {
		t.Fatalf("input: %d", status)
	}
	eventually(t, 8*time.Second, func() bool {
		_, out := request(t, c, http.MethodGet, prefix+"/output", "")
		return strings.Contains(out, "working: ping")
	}, "agent never echoed the prompt")

	status, body = request(t, c, http.MethodGet, prefix+"/history", "")
	if status != http.StatusOK || !strings.Contains(body, `"sessions"`) {
		t.Fatalf("history: %d %s", status, body)
	}

	status, _ = request(t, c, http.MethodPost, prefix+"/rename", `{"title":"Renamed session"}`)
	if status != http.StatusNoContent {
		t.Fatalf("rename: %d", status)
	}
	status, body = request(t, c, http.MethodGet, prefix+"/history", "")
	if status != http.StatusOK || !strings.Contains(body, "Renamed session") {
		t.Fatalf("history after rename: %d %s", status, body)
	}

	status, _ = request(t, c, http.MethodPost, prefix+"/workflow", `{"action":"bogus"}`)
	if status != http.StatusBadRequest {
		t.Fatalf("unknown action: %d", status)
	}

	// Push fails cleanly when the repository has no remote configured.
	status, body = request(t, c, http.MethodPost, prefix+"/workflow", `{"action":"push"}`)
	if status != http.StatusBadRequest || body == "" {
		t.Fatalf("push without remote: %d %s", status, body)
	}
}

// extractID pulls the top-level numeric id out of a small JSON body.
func extractID(t *testing.T, body string) int64 {
	t.Helper()
	marker := `"id":`
	at := strings.Index(body, marker)
	if at < 0 {
		t.Fatalf("id missing in %s", body)
	}
	rest := body[at+len(marker):]
	end := 0
	for end < len(rest) && (rest[end] >= '0' && rest[end] <= '9' || (end == 0 && rest[end] == '-')) {
		end++
	}
	value, err := strconv.ParseInt(rest[:end], 10, 64)
	if err != nil {
		t.Fatalf("id in %s: %v", body, err)
	}
	return value
}

func TestWebNoWorktreeProject(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	dir := t.TempDir()
	projects := ts.URL + "/api/projects"
	status, body := request(t, c, http.MethodPost, projects, encodeBody(t, map[string]any{
		"path": dir, "no_worktree": true,
	}))
	if status != http.StatusCreated || !strings.Contains(body, `"no_worktree":true`) {
		t.Fatalf("register directory: %d %s", status, body)
	}
	project := projects + "/" + strconv.FormatInt(extractID(t, body), 10)
	status, body = request(t, c, http.MethodGet, project+"/branches", "")
	if status != http.StatusOK || !strings.Contains(body, `"no_worktree":true`) ||
		!strings.Contains(body, `"default_agent":"fake"`) || strings.Contains(body, "branch_error") {
		t.Fatalf("directory session options: %d %s", status, body)
	}
	status, body = request(t, c, http.MethodGet, project+"/tasks", "")
	if status != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Fatalf("list empty directory sessions: %d %s", status, body)
	}
	status, body = request(t, c, http.MethodPost, project+"/tasks", `{"title":"Directory session","agent":"fake"}`)
	if status != http.StatusCreated || !strings.Contains(body, `"branch":""`) {
		t.Fatalf("create directory session: %d %s", status, body)
	}
	for _, path := range []string{project, project + "/tasks"} {
		status, body = request(t, c, http.MethodGet, path, "")
		if status != http.StatusOK || !strings.Contains(body, "Directory session") {
			t.Fatalf("list directory session at %s: %d %s", path, status, body)
		}
	}
}
