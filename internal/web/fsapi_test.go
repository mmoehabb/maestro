package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mmoehabb/maestro/internal/testutil"
)

func TestListDirs(t *testing.T) {
	ts := newTestServer(t, AuthOptions{})
	base := ts.URL
	c := client(t)

	// Without a path the server starts somewhere readable.
	status, body := request(t, c, http.MethodGet, base+"/api/fs/dirs", "")
	if status != http.StatusOK || !strings.Contains(body, "dirs") || !strings.Contains(body, "path") {
		t.Fatalf("default listing: %d %s", status, body)
	}

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "projects", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, body = request(t, c, http.MethodGet, base+"/api/fs/dirs?path="+url.QueryEscape(root), "")
	if status != http.StatusOK {
		t.Fatalf("listing: %d %s", status, body)
	}
	if !strings.Contains(body, "projects") {
		t.Fatalf("subdirectory missing from listing: %s", body)
	}
	if strings.Contains(body, "notes.txt") {
		t.Fatalf("files must not be listed: %s", body)
	}

	status, body = request(t, c, http.MethodGet, base+"/api/fs/dirs?path="+url.QueryEscape(filepath.Join(root, "does-not-exist")), "")
	if status != http.StatusBadRequest {
		t.Fatalf("missing directory: %d %s", status, body)
	}
}

func TestRemoveProjectHidesOnly(t *testing.T) {
	ts := newTestServer(t, AuthOptions{})
	base := ts.URL
	c := client(t)
	repo := testutil.Repo(t)

	status, body := request(t, c, http.MethodPost, base+"/api/projects", encodeBody(t, map[string]string{"path": repo}))
	if status != http.StatusCreated {
		t.Fatalf("add project: %d %s", status, body)
	}
	added := decodeProject(t, body)
	id := added.ID

	status, _ = request(t, c, http.MethodDelete, base+"/api/projects/"+strconv.FormatInt(id, 10), "")
	if status != http.StatusNoContent {
		t.Fatalf("remove project: %d", status)
	}
	status, body = request(t, c, http.MethodGet, base+"/api/projects", "")
	if status != http.StatusOK || body != "[]\n" {
		t.Fatalf("project still listed after removal: %d %s", status, body)
	}
	status, body = request(t, c, http.MethodDelete, base+"/api/projects/"+strconv.FormatInt(id, 10), "")
	if status != http.StatusNotFound {
		t.Fatalf("removing a hidden project: %d %s", status, body)
	}

	// Re-adding the same directory unhides it with the same identity.
	status, body = request(t, c, http.MethodPost, base+"/api/projects", encodeBody(t, map[string]string{"path": repo}))
	if status != http.StatusCreated {
		t.Fatalf("re-add project: %d %s", status, body)
	}
	if again := decodeProject(t, body); again.ID != id || again.Root != added.Root {
		t.Fatalf("re-added project changed identity: %+v != %+v", again, added)
	}
	status, body = request(t, c, http.MethodGet, base+"/api/projects", "")
	if status != http.StatusOK {
		t.Fatalf("list projects: %d %s", status, body)
	}
	// Decode instead of substring matching: JSON escapes the backslashes in
	// Windows paths. Compare against the root the server itself reported,
	// because it resolves the repository (macOS /var is a symlink to
	// /private/var, and Windows temp paths can differ in form).
	var listed []projectRef
	if err := json.Unmarshal([]byte(body), &listed); err != nil {
		t.Fatalf("decode project list %s: %v", body, err)
	}
	found := false
	for _, p := range listed {
		if p.ID == id && p.Root == added.Root {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("re-added project not listed: %d %s", status, body)
	}
}

func TestRemoveProjectWithMissingDirectory(t *testing.T) {
	for _, mode := range []struct {
		name       string
		noWorktree bool
	}{
		{name: "git"},
		{name: "directory", noWorktree: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			ts := newTestServer(t, AuthOptions{})
			c := client(t)
			root := t.TempDir()
			if !mode.noWorktree {
				root = testutil.Repo(t)
			}
			status, body := request(t, c, http.MethodPost, ts.URL+"/api/projects", encodeBody(t, map[string]any{
				"path": root, "no_worktree": mode.noWorktree,
			}))
			if status != http.StatusCreated {
				t.Fatalf("add project: %d %s", status, body)
			}
			project := decodeProject(t, body)
			if err := os.Rename(root, filepath.Join(t.TempDir(), "moved")); err != nil {
				t.Fatal(err)
			}
			path := ts.URL + "/api/projects/" + strconv.FormatInt(project.ID, 10)
			if status, body := request(t, c, http.MethodGet, path, ""); status != http.StatusBadRequest {
				t.Fatalf("open missing project: %d %s", status, body)
			}
			if status, body := request(t, c, http.MethodDelete, path, ""); status != http.StatusNoContent {
				t.Fatalf("remove missing project: %d %s", status, body)
			}
			if status, body := request(t, c, http.MethodGet, ts.URL+"/api/projects", ""); status != http.StatusOK || body != "[]\n" {
				t.Fatalf("list after removal: %d %s", status, body)
			}
		})
	}
}

// projectRef is the identity fields shared by every project API response.
type projectRef struct {
	ID   int64  `json:"id"`
	Root string `json:"root"`
}

func decodeProject(t *testing.T, body string) projectRef {
	t.Helper()
	var p projectRef
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("decode project %s: %v", body, err)
	}
	return p
}
