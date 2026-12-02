package web

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
)

// listDirs serves a directory-only listing for the browser folder picker.
// Beyond server sign-in it is unrestricted: an authenticated operator already
// controls the server process, so every directory it can read is fair game.
func (s *Server) listDirs(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("path")
	if target == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			home = string(filepath.Separator)
		}
		target = home
	}
	abs, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		httpError(w, http.StatusBadRequest, "cannot read directory "+abs+": "+err.Error())
		return
	}
	dirs := []string{}
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, entry.Name())
			continue
		}
		// Symlinks to directories are also navigable.
		info, err := os.Stat(filepath.Join(abs, entry.Name()))
		if err == nil && info.IsDir() {
			dirs = append(dirs, entry.Name())
		}
	}
	sort.Strings(dirs)
	writeJSON(w, http.StatusOK, map[string]any{
		"path":   abs,
		"parent": filepath.Dir(abs),
		"dirs":   dirs,
	})
}

// removeProject hides a project from listings. Tasks, sessions, history and
// worktrees are untouched; adding the same directory unhides it again.
func (s *Server) removeProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		httpError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	// Resolve against visible projects only: hidden ones are already "removed".
	if _, err := s.projectRow(r.Context(), id); err != nil {
		httpError(w, http.StatusNotFound, err.Error())
		return
	}
	if err := s.store.HideProject(r.Context(), id); err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// The in-memory handle stays alive so running agents keep working.
	w.WriteHeader(http.StatusNoContent)
}
