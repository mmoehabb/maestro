package web

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"time"

	"github.com/mmoehabb/maestro/internal/app"
	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/store"
)

type projectView struct {
	store.Project
	Open bool `json:"open"`
}

type projectDetailView struct {
	store.Project
	Open         bool         `json:"open"`
	Notice       string       `json:"notice,omitempty"`
	Agents       []string     `json:"agents"`
	DefaultAgent string       `json:"default_agent"`
	Tasks        []store.Task `json:"tasks"`
}

type outputView struct {
	Attached   bool   `json:"attached"`
	Error      string `json:"error,omitempty"`
	Screen     string `json:"screen,omitempty"`
	State      string `json:"state,omitempty"`
	Revision   uint64 `json:"revision,omitempty"`
	Title      string `json:"title,omitempty"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	Cursor     bool   `json:"cursor"`
	ExitCode   int    `json:"exit_code"`
	InputError string `json:"input_error,omitempty"`
	HasOutput  bool   `json:"has_output"`
}

func (s *Server) projectRow(ctx context.Context, id int64) (store.Project, error) {
	projects, err := s.store.Projects(ctx)
	if err != nil {
		return store.Project{}, err
	}
	for _, p := range projects {
		if p.ID == id {
			return p, nil
		}
	}
	return store.Project{}, fmt.Errorf("project %d not found", id)
}

func (s *Server) openProject(r *http.Request, id int64) (*Project, error) {
	project, err := s.projectRow(r.Context(), id)
	if err != nil {
		return nil, err
	}
	ctx := s.context()
	if project.NoWorktree {
		ctx = app.WithNoWorktree(ctx)
	}
	return s.projects.open(ctx, project.ID, project.Root)
}

func findTaskByID(tasks []store.Task, id int64) (store.Task, error) {
	for _, t := range tasks {
		if t.ID == id {
			return t, nil
		}
	}
	return store.Task{}, fmt.Errorf("task %d not found", id)
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.Projects(r.Context())
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]projectView, 0, len(projects))
	for _, p := range projects {
		_, open := s.projects.get(p.ID)
		views = append(views, projectView{Project: p, Open: open})
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) addProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path       string `json:"path"`
		NoWorktree bool   `json:"no_worktree"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Path == "" {
		httpError(w, http.StatusBadRequest, "path is required")
		return
	}
	ctx := r.Context()
	if body.NoWorktree {
		ctx = app.WithNoWorktree(ctx)
	}
	project, err := s.AddDirectory(ctx, body.Path)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, project)
}

func (s *Server) projectDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		httpError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	handle, err := s.openProject(r, id)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	row, err := s.projectRow(r.Context(), id)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tasks, err := handle.service.List(r.Context(), false)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	agents, fallback := handle.Agents()
	writeJSON(w, http.StatusOK, projectDetailView{
		Project: row, Open: handle.Live(), Notice: handle.Notice(),
		Agents: agents, DefaultAgent: fallback, Tasks: tasks,
	})
}

func (s *Server) sessionOptions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		httpError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	handle, err := s.openProject(r, id)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	options := struct {
		Agents       []string     `json:"agents"`
		DefaultAgent string       `json:"default_agent"`
		NoWorktree   bool         `json:"no_worktree"`
		DefaultBase  string       `json:"default_branch"`
		Branches     git.Branches `json:"branches"`
		BranchError  string       `json:"branch_error,omitempty"`
	}{}
	options.Agents, options.DefaultAgent = handle.Agents()
	options.NoWorktree = handle.service.NoWorktree
	if !options.NoWorktree {
		options.DefaultBase = handle.service.Repo.DefaultBranch
		options.Branches, err = handle.service.Repo.Branches(r.Context())
		if err != nil {
			options.BranchError = err.Error()
		}
	}
	writeJSON(w, http.StatusOK, options)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		httpError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	all := r.URL.Query().Get("archived") == "1"
	tasks, err := s.projectTasks(r.Context(), id, all)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) projectTasks(ctx context.Context, id int64, all bool) ([]store.Task, error) {
	project, err := s.projectRow(ctx, id)
	if err != nil {
		return nil, err
	}
	if !project.NoWorktree {
		return s.store.Tasks(ctx, id, all)
	}
	db, err := store.Open(ctx, filepath.Join(s.paths.DataDir, app.DirectoryDatabase))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	projects, err := db.Projects(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range projects {
		if row.Root == project.Root {
			return db.Tasks(ctx, row.ID, all)
		}
	}
	return []store.Task{}, nil
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	projectID, ok := pathID(r, "id")
	if !ok {
		httpError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	handle, err := s.openProject(r, projectID)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	var body struct {
		Title, Agent, Base, Prompt string
	}
	if !readJSON(w, r, &body) {
		return
	}
	task, err := handle.Create(r.Context(), core.NewTask{Title: body.Title, Agent: body.Agent, Base: body.Base, Prompt: body.Prompt})
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	warning := ""
	if _, err := handle.EnsureStarted(task); err != nil {
		warning = err.Error()
	}
	writeJSON(w, http.StatusCreated, struct {
		store.Task
		Warning string `json:"warning,omitempty"`
	}{task, warning})
}

func (s *Server) taskByID(w http.ResponseWriter, r *http.Request) (*Project, store.Task, bool) {
	projectID, ok := pathID(r, "id")
	if !ok {
		httpError(w, http.StatusBadRequest, "invalid project id")
		return nil, store.Task{}, false
	}
	taskID, ok := pathID(r, "task")
	if !ok {
		httpError(w, http.StatusBadRequest, "invalid task id")
		return nil, store.Task{}, false
	}
	handle, err := s.openProject(r, projectID)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return nil, store.Task{}, false
	}
	tasks, err := handle.service.List(r.Context(), true)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return nil, store.Task{}, false
	}
	task, err := findTaskByID(tasks, taskID)
	if err != nil {
		httpError(w, http.StatusNotFound, err.Error())
		return nil, store.Task{}, false
	}
	return handle, task, true
}

func (s *Server) taskOutput(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	out := outputView{}
	if handle.runtime == nil {
		out.Error = handle.Notice()
	} else if pane := handle.pane(task.ID); pane == nil {
		out.Error = "agent is not running"
	} else {
		snap := pane.Snapshot(true)
		out.Attached = true
		out.Screen = snap.Screen
		out.State = string(snap.State)
		out.Revision = snap.Revision
		out.Title = snap.Title
		out.X, out.Y = snap.X, snap.Y
		out.Cursor = snap.CursorVisible
		out.ExitCode = snap.ExitCode
		out.HasOutput = snap.HasOutput
		if snap.InputError != nil {
			out.InputError = snap.InputError.Error()
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) taskScrollback(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	if handle.runtime == nil {
		httpError(w, http.StatusConflict, handle.Notice())
		return
	}
	pane := handle.pane(task.ID)
	if pane == nil {
		httpError(w, http.StatusConflict, "agent is not running")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": pane.Scrollback()})
}

func (s *Server) taskHistory(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	history, err := handle.History(r.Context(), task.Slug)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func (s *Server) taskInput(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	if handle.runtime == nil {
		httpError(w, http.StatusConflict, handle.Notice())
		return
	}
	pane := handle.pane(task.ID)
	if pane == nil {
		httpError(w, http.StatusConflict, "agent is not running")
		return
	}
	var body struct {
		Text   string `json:"text"`
		Submit bool   `json:"submit"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Text != "" {
		pane.Paste(body.Text)
	}
	if body.Submit {
		pane.Key(uvKeyEnter, false)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) taskResize(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	if handle.runtime == nil {
		httpError(w, http.StatusConflict, handle.Notice())
		return
	}
	pane := handle.pane(task.ID)
	if pane == nil {
		httpError(w, http.StatusConflict, "agent is not running")
		return
	}
	var body struct {
		Cols, Rows int
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Cols < 1 || body.Rows < 1 || body.Cols > 1000 || body.Rows > 500 {
		httpError(w, http.StatusBadRequest, "invalid terminal dimensions")
		return
	}
	if err := pane.Resize(body.Cols, body.Rows); err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) taskPRDraft(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	if handle.service.Repo.Remote != "" {
		current, err := handle.Workflow(r.Context(), task.Slug, "refresh", core.WorkflowOptions{})
		if err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		task = current
	}
	if task.PRNumber != 0 {
		writeJSON(w, http.StatusOK, map[string]store.Task{"existing": task})
		return
	}
	draft, err := handle.service.PRDescription(r.Context(), task, "")
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"title": draft.Title, "body": draft.Body, "head": draft.Head, "base": draft.Base, "head_sha": draft.HeadSHA,
	})
}

func (s *Server) taskWorkflow(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action       string `json:"action"`
		Title        string `json:"title"`
		Body         string `json:"body"`
		BodySet      bool   `json:"body_set"`
		Base         string `json:"base"`
		ExpectedHead string `json:"expected_head"`
		Force        bool   `json:"force"`
		StopAgent    bool   `json:"stop_agent"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	if body.Action == "pr" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	handle, task, ok := s.taskByID(w, r.WithContext(ctx))
	if !ok {
		return
	}
	if body.Action == "pr" && body.ExpectedHead == "" {
		httpError(w, http.StatusBadRequest, "open Create PR to review the latest draft")
		return
	}
	opts := core.WorkflowOptions{
		Title: body.Title, Body: body.Body, BodySet: body.BodySet, Base: body.Base,
		ExpectedHead: body.ExpectedHead, Force: body.Force, StopAgent: body.StopAgent,
	}
	switch body.Action {
	case "push", "pr", "merge", "archive", "reopen", "cleanup":
		if body.Action == "pr" || body.Action == "push" {
			key, err := s.identity(handle)
			if err != nil {
				httpError(w, 500, "Could not load Git settings.")
				return
			}
			opts.SSHIdentity = key
			// Route Git and SSH through the cancellable askpass process group.
			ctx = git.WithCredentialPrompt(ctx, func(context.Context, string) (string, error) {
				return "", fmt.Errorf("authentication required. Open Maestro over HTTPS or localhost to enter them")
			})
		}
		result, err := handle.Workflow(ctx, task.Slug, body.Action, opts)
		if body.Action == "pr" && ctx.Err() == context.DeadlineExceeded {
			httpError(w, http.StatusGatewayTimeout, "PR submission timed out. Check the branch for an existing PR before retrying.")
			return
		}
		if err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, result)
	case "checkpoint":
		path, err := handle.Checkpoint(r.Context(), task.Slug)
		if err != nil {
			httpError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"checkpoint_path": path})
	default:
		httpError(w, http.StatusBadRequest, "unknown workflow action "+body.Action)
	}
}

func (s *Server) taskNotes(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	var body struct {
		Notes string `json:"notes"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := handle.SetNotes(r.Context(), task.Slug, body.Notes); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) taskRename(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	var body struct {
		Title string `json:"title"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := handle.Rename(r.Context(), task.Slug, body.Title); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// taskSwitch replaces the task's agent. On failure the response carries the
// handoff message and a retry code so the dialog can offer a fresh or forced
// retry.
func (s *Server) taskSwitch(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	var body struct {
		Target    string `json:"target"`
		Fresh     bool   `json:"fresh"`
		Force     bool   `json:"force"`
		Confirmed bool   `json:"confirmed"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Target == "" {
		httpError(w, http.StatusBadRequest, "target agent is required")
		return
	}
	updated, code, message, err := handle.Switch(r.Context(), task, SwitchOptions{
		Target: body.Target, Fresh: body.Fresh, Force: body.Force, Confirmed: body.Confirmed,
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, struct {
			Error   string `json:"error"`
			Message string `json:"message,omitempty"`
			Code    string `json:"code,omitempty"`
		}{err.Error(), message, code})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// taskStop ends the task's agent and saves its final history.
func (s *Server) taskStop(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	if err := handle.Stop(r.Context(), task); err != nil {
		httpError(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// taskRestart starts the task's agent again from scratch.
func (s *Server) taskRestart(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	updated, err := handle.Restart(r.Context(), task)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// taskDiff returns the worktree diff against the task's base branch.
func (s *Server) taskDiff(w http.ResponseWriter, r *http.Request) {
	handle, task, ok := s.taskByID(w, r)
	if !ok {
		return
	}
	result, err := handle.Diff(r.Context(), task)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"patch":          result.Patch,
		"untracked":      result.Untracked,
		"truncated":      result.Truncated,
		"base":           task.BaseBranch,
		"truncated_note": "the diff was truncated because it is too large",
	})
}

// activity reports only projects with an existing runtime or daemon lease.
// A missing project means unknown activity, an empty map means no panes.
func (s *Server) activity(w http.ResponseWriter, _ *http.Request) {
	s.projects.mu.Lock()
	projects := maps.Clone(s.projects.items)
	s.projects.mu.Unlock()
	result := make(map[int64]map[int64]string)
	for id, project := range projects {
		project.mu.Lock()
		runtime := project.runtime
		available := !project.closed && (runtime != nil || project.client != nil)
		panes := maps.Clone(project.clientPanes)
		project.mu.Unlock()
		if !available {
			continue
		}
		states := make(map[int64]string)
		if runtime != nil {
			for _, info := range runtime.Panes() {
				states[info.TaskID] = string(info.Pane.Snapshot(false).State)
			}
		} else {
			for taskID, pane := range panes {
				states[taskID] = string(pane.Snapshot(false).State)
			}
		}
		result[id] = states
	}
	writeJSON(w, http.StatusOK, result)
}
