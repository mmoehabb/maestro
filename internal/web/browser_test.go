package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/mmoehabb/maestro/internal/store"
	"github.com/mmoehabb/maestro/internal/testutil"
)

func TestBrowserSessionCIStatus(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_CHROMIUM") == "" {
		t.Skip("set MAESTRO_TEST_CHROMIUM to exercise session CI badges")
	}
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := New(ctx, writeFakeAgentConfig(t, t.TempDir()), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	projectID, taskID := setupTask(t, ts.URL, testutil.Repo(t))
	tasks, err := s.projectTasks(ctx, projectID, false)
	if err != nil {
		t.Fatal(err)
	}
	task, err := findTaskByID(tasks, taskID)
	if err != nil {
		t.Fatal(err)
	}
	task.PRNumber, task.PRState, task.Lifecycle = 45, "open", "pr_open"
	save := func(task store.Task) {
		t.Helper()
		if err := s.store.SaveWorkflow(ctx, task, ""); err != nil {
			t.Fatal(err)
		}
	}
	task.CIState = "pending"
	save(task)

	alloc, release := chromedp.NewExecAllocator(ctx, chromedp.Headless, chromedp.Flag("no-sandbox", false))
	defer release()
	tab, closeTab := chromedp.NewContext(alloc)
	defer closeTab()
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(tab, actions...); err != nil {
			t.Fatal(err)
		}
	}
	badge := func(container, label string) chromedp.Action {
		return chromedp.Poll(`(document.querySelector(`+strconv.Quote(container+" .session-pr-status")+`)?.textContent.trim() || "") === `+strconv.Quote(label), nil)
	}
	run(chromedp.EmulateViewport(390, 844), chromedp.Navigate(ts.URL), badge("#overview", "CI pending"))
	for _, status := range []struct{ state, label string }{
		{"pending", "CI pending"}, {"success", "CI passed"}, {"failure", "CI failed"}, {"none", "No checks"}, {"", ""}, {"failure", "CI failed"},
	} {
		task.CIState = status.state
		save(task)
		run(chromedp.Evaluate(`void loadTasks(true)`, nil), badge("#overview", status.label),
			chromedp.Click("#boardModeBtn"), badge("#boardLanes", status.label),
			chromedp.Click("[data-board-session]"), badge("#taskList", status.label),
			chromedp.Click("#returnBoardBtn"), chromedp.Click("#listModeBtn"))
	}
	task.PRState, task.Lifecycle = "closed", "closed"
	save(task)
	run(chromedp.Evaluate(`void loadTasks(true)`, nil),
		chromedp.Poll(`document.querySelector("#overview details [data-overview]")?.textContent.includes("closed")`, nil),
		badge("#overview", ""), chromedp.Click("#boardModeBtn"),
		chromedp.Poll(`document.querySelector('[data-lane="completed"] .board-card')?.textContent.includes("closed")`, nil),
		badge("#boardLanes", ""), chromedp.Click("[data-board-session]"),
		chromedp.Poll(`document.querySelector("#completed [data-session]")?.textContent.includes("closed")`, nil),
		badge("#completed", ""))
	task.Lifecycle = "archived"
	save(task)
	run(chromedp.Evaluate(`void loadTasks(true)`, nil), badge("#completed", "Closed"))
}

func TestBrowserControls(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_CHROMIUM") == "" {
		t.Skip("set MAESTRO_TEST_CHROMIUM to exercise the browser controls")
	}
	s, err := New(context.Background(), writeFakeAgentConfig(t, t.TempDir()), Options{Auth: AuthOptions{Password: "test"}, DesktopEnabled: true, TerminalEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	root := filepath.Join(t.TempDir(), "example project")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.EnsureProject(t.Context(), store.Project{Root: root, NoWorktree: true}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	alloc, release := chromedp.NewExecAllocator(ctx, chromedp.Headless, chromedp.Flag("no-sandbox", false))
	defer release()
	tab, closeTab := chromedp.NewContext(alloc)
	defer closeTab()
	actions := []chromedp.Action{
		chromedp.EmulateViewport(1366, 768),
		chromedp.Navigate(ts.URL),
		chromedp.SendKeys("#password", "test"),
		chromedp.Click("#loginForm button"),
		chromedp.Click(`[aria-controls="hostDesktop"]`),
		chromedp.WaitVisible("#desktopStart"),
		chromedp.Click(`[aria-controls="shell"]`),
		chromedp.Click(`[aria-controls="hostDesktop"]`),
		chromedp.Click(`[aria-label="Terminal layout"]`),
		chromedp.Click("#viewMenu button:first-child"),
		chromedp.WaitVisible(`#shellTabs [data-state="ready"]`),
		chromedp.Evaluate(`returnKey.value = "Ctrl+Esc"`, nil),
		chromedp.KeyEvent(kb.Escape, chromedp.KeyModifiers(input.ModifierCtrl)),
		chromedp.Poll(`document.activeElement.matches('#shellTabs [role=tab]')`, nil),
		chromedp.KeyEvent("c"),
		chromedp.WaitVisible(`#shellTabs > div:nth-child(2)[data-state="ready"]`),
		chromedp.Click("#shellTabs > div:first-child button:last-child"),
		chromedp.Click("#confirmOk"),
		chromedp.Poll(`shellTabs.children.length === 1 && shellTabs.innerText.includes("Shell 2")`, nil),
		chromedp.Poll(`shellScreens.contains(document.activeElement) && document.activeElement.tagName === "TEXTAREA"`, nil),
		chromedp.KeyEvent(kb.Escape, chromedp.KeyModifiers(input.ModifierCtrl)),
		input.DispatchKeyEvent(input.KeyDown).WithKey("d").WithCode("KeyD"),
		chromedp.WaitVisible("#confirmDialog"),
		chromedp.Click("#confirmOk"),
		chromedp.Poll(`document.activeElement === startShell`, nil),
		chromedp.Click(`[aria-label="Maestro layout"]`),
		chromedp.Click("#viewMenu button:first-child"),
		chromedp.Poll(`shell.offsetWidth >= 320 && hostPanel.offsetWidth >= 320 && hostDesktop.offsetWidth >= 320`, nil),
		chromedp.EmulateViewport(390, 844),
		chromedp.Poll(`shell.offsetWidth === 390 && !hostPanel.offsetWidth && !hostDesktop.offsetWidth`, nil),
		chromedp.Click(`[aria-controls="hostDesktop"]`),
		chromedp.Poll(`hostDesktop.offsetWidth === 390 && !hostPanel.offsetWidth && !shell.offsetWidth`, nil),
		chromedp.EmulateViewport(1366, 768),
		chromedp.Poll(`shell.offsetWidth > 0 && hostPanel.offsetWidth > 0 && hostDesktop.offsetWidth > 0`, nil),
		chromedp.Evaluate(`void fetch('/api/logout', {method:'POST'})`, nil),
		chromedp.WaitVisible("#desktopStart"),
		chromedp.Evaluate(`desktopScreen.focus()`, nil),
		chromedp.Poll(`desktopScreen.inert && document.activeElement !== desktopScreen`, nil),
		// Repeat sign-in and open a split with the Popover API unavailable.
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(`delete HTMLElement.prototype.showPopover; delete HTMLElement.prototype.hidePopover`).Do(ctx)
			return err
		}),
		chromedp.Navigate(ts.URL),
		chromedp.SendKeys("#password", "test"),
		chromedp.Click("#loginForm button"),
		chromedp.Click(`[aria-label="Terminal layout"]`),
		chromedp.Click("#viewMenu button:first-child"),
		chromedp.Poll(`viewMenu.hidden && shell.offsetWidth > 0 && hostPanel.offsetWidth > 0`, nil),
		chromedp.Evaluate(`if (menuBtn.offsetWidth) menuBtn.click()`, nil),
		chromedp.Click(`#projectLinks [aria-label="Open example project in terminal"]`),
		chromedp.Poll(`projectList.value === "" && [...shellTabs.querySelectorAll('[data-state="ready"] [role="tab"]')].some(tab => tab.textContent === "example project" && tab.getAttribute("aria-selected") === "true")`, nil),
	}
	for i, action := range actions {
		if err := chromedp.Run(tab, action); err != nil {
			t.Fatalf("browser action %d: %v", i, err)
		}
	}
}

func TestBrowserRemoveProjectWithMissingDirectory(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_CHROMIUM") == "" {
		t.Skip("set MAESTRO_TEST_CHROMIUM to exercise the browser controls")
	}
	ts := newTestServer(t, AuthOptions{})
	c := client(t)
	parent := t.TempDir()
	add := func(name string) string {
		t.Helper()
		root := filepath.Join(parent, name)
		if err := os.Mkdir(root, 0o755); err != nil {
			t.Fatal(err)
		}
		status, body := request(t, c, http.MethodPost, ts.URL+"/api/projects", encodeBody(t, map[string]any{
			"path": root, "no_worktree": true,
		}))
		if status != http.StatusCreated {
			t.Fatalf("add project: %d %s", status, body)
		}
		return strconv.FormatInt(decodeProject(t, body).ID, 10)
	}
	missing := add("missing")
	healthy := add("healthy")
	if err := os.Rename(filepath.Join(parent, "missing"), filepath.Join(parent, "moved")); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	alloc, release := chromedp.NewExecAllocator(ctx, chromedp.Headless, chromedp.Flag("no-sandbox", false))
	defer release()
	tab, closeTab := chromedp.NewContext(alloc)
	defer closeTab()
	selectProject := func(id string) chromedp.Action {
		return chromedp.Evaluate(`document.querySelector("#projectList").value = `+strconv.Quote(id)+`;
			document.querySelector("#projectList").dispatchEvent(new Event("change"))`, nil)
	}
	actions := []chromedp.Action{
		chromedp.EmulateViewport(1366, 768),
		chromedp.Navigate(ts.URL),
		chromedp.WaitVisible("#unavailableProjectView"),
		chromedp.Click("#removeUnavailableProjectBtn"),
		chromedp.Poll(`document.querySelector("#removeName").textContent === "missing"`, nil),
		chromedp.Click("#removeCancel"),
		selectProject(healthy),
		chromedp.WaitVisible("#projectView"),
		chromedp.Poll(`!projectLinks.querySelector(".icon-btn")`, nil),
		chromedp.Focus("#boardNewSession"),
		input.DispatchKeyEvent(input.KeyDown).WithKey(":").WithCode("Semicolon"),
		chromedp.WaitVisible("#commandQuery"),
		chromedp.KeyEvent("crtsess"),
		chromedp.Poll(`commandResults.firstElementChild?.innerText.includes("Create session")`, nil),
		input.DispatchKeyEvent(input.KeyDown).WithKey("Enter").WithCode("Enter"),
		chromedp.WaitVisible("#newSessionDialog"),
		chromedp.KeyEvent(kb.Escape),
		chromedp.Poll(`!newSessionDialog.open`, nil),
		chromedp.Focus("#search"),
		chromedp.KeyEvent("cd"),
		chromedp.Poll(`document.querySelector("#search").value === "cd" && !newSessionDialog.open`, nil),
		selectProject(missing),
		chromedp.WaitVisible("#unavailableProjectView"),
		chromedp.Click("#removeUnavailableProjectBtn"),
		chromedp.Poll(`document.querySelector("#removeName").textContent === "missing"`, nil),
		chromedp.SendKeys("#removeConfirmInput", "missing"),
		chromedp.Click("#removeConfirmBtn"),
		chromedp.WaitNotPresent(`#projectList option[value="` + missing + `"]`),
		chromedp.WaitVisible("#projectView"),
		selectProject(healthy),
		chromedp.Click("#removeProjectBtn"),
		chromedp.SendKeys("#removeConfirmInput", "healthy"),
		chromedp.Click("#removeConfirmBtn"),
		chromedp.WaitVisible("#projectsView"),
	}
	for i, action := range actions {
		if err := chromedp.Run(tab, action); err != nil {
			t.Fatalf("browser action %d: %v", i, err)
		}
	}
}

func TestBrowserSessionShortcuts(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_CHROMIUM") == "" {
		t.Skip("set MAESTRO_TEST_CHROMIUM to exercise session shortcuts")
	}
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	first, _ := setupTask(t, ts.URL, testutil.Repo(t))
	second, _ := setupTask(t, ts.URL, testutil.Repo(t))

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	alloc, release := chromedp.NewExecAllocator(ctx, chromedp.Headless, chromedp.Flag("no-sandbox", false))
	defer release()
	tab, closeTab := chromedp.NewContext(alloc)
	defer closeTab()
	id := strconv.FormatInt(first, 10)
	actions := []chromedp.Action{
		chromedp.Navigate(ts.URL),
		chromedp.WaitVisible("[data-overview]"),
		chromedp.Evaluate(`projectList.value = "`+id+`"; projectList.dispatchEvent(new Event("change"))`, nil),
		chromedp.Poll(`state.project.id === `+id+` && document.querySelectorAll("[data-overview]").length === 1`, nil),
		chromedp.ActionFunc(func(context.Context) error {
			status, body := request(t, client(t), http.MethodPost, ts.URL+"/api/projects/"+strconv.FormatInt(second, 10)+"/tasks",
				encodeBody(t, map[string]string{"title": "Other project", "agent": "fake"}))
			if status != http.StatusCreated {
				t.Fatalf("create task: %d %s", status, body)
			}
			return nil
		}),
		// Trigger a full polling cycle and a project metadata refresh while filtered.
		chromedp.Evaluate(`void loadTasks(true).then(loadProjects).then(() => window.refreshed = true)`, nil),
		chromedp.Poll(`window.refreshed === true`, nil),
		chromedp.Focus("[data-overview]"),
		input.DispatchKeyEvent(input.KeyDown).WithKey("w").WithCode("KeyW"),
		chromedp.Poll(`commandResults.innerText.includes("Other project")`, nil),
		chromedp.KeyEvent(kb.Escape),
		chromedp.Click("[data-overview]"),
		chromedp.Poll(`document.activeElement.matches("#terminal textarea")`, nil),
		chromedp.Evaluate(`returnKey.value = "Ctrl+Esc"`, nil),
		chromedp.KeyEvent(kb.Escape, chromedp.KeyModifiers(input.ModifierCtrl)),
		chromedp.Poll(`document.activeElement === taskTitle`, nil),
		chromedp.KeyEvent("f"),
		chromedp.Poll(`isFullscreen() && document.activeElement.matches("#terminal textarea")`, nil),
		chromedp.Poll(`returnHint.hidden`, nil),
		chromedp.KeyEvent(kb.Escape, chromedp.KeyModifiers(input.ModifierCtrl)),
		// Simulate Caps Lock without restarting a real agent.
		chromedp.Evaluate(`window.restarts = 0; restartFresh = () => window.restarts++`, nil),
		input.DispatchKeyEvent(input.KeyDown).WithKey("R").WithCode("KeyR"),
		chromedp.Poll(`window.restarts === 0`, nil),
		input.DispatchKeyEvent(input.KeyDown).WithKey("r").WithCode("KeyR").WithModifiers(input.ModifierShift),
		chromedp.Poll(`window.restarts === 1`, nil),
		input.DispatchKeyEvent(input.KeyDown).WithKey(":").WithCode("Semicolon"),
		chromedp.KeyEvent("session actions"),
		input.DispatchKeyEvent(input.KeyDown).WithKey("Enter").WithCode("Enter"),
		chromedp.Poll(`!actionsMenu.hidden && actionsMenu.contains(document.activeElement)`, nil),
	}
	for i, action := range actions {
		if err := chromedp.Run(tab, action); err != nil {
			t.Fatalf("session shortcut action %d: %v", i, err)
		}
	}
}
