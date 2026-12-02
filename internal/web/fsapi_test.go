package web

import (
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
	id := extractID(t, body)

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
	if again := extractID(t, body); again != id {
		t.Fatalf("re-added project changed identity: %d != %d", again, id)
	}
	status, body = request(t, c, http.MethodGet, base+"/api/projects", "")
	if status != http.StatusOK || !strings.Contains(body, repo) {
		t.Fatalf("re-added project not listed: %d %s", status, body)
	}
}
