package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
)

func TestBrowserNavigation(t *testing.T) {
	for _, raw := range []string{"file:///etc/passwd", "javascript:alert(1)", "https:///"} {
		if (browserCommand{Type: "navigate", URL: raw}).action() != nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if (browserCommand{Type: "navigate", URL: "http://localhost:3000"}).action() == nil {
		t.Fatal("rejected host preview")
	}
}

func TestBrowserChromium(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_CHROMIUM") == "" {
		t.Skip("set MAESTRO_TEST_CHROMIUM to run with installed Chromium")
	}
	s, err := New(context.Background(), writeFakeAgentConfig(t, t.TempDir()), Options{Auth: AuthOptions{Password: "test"}, BrowserEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	c := client(t)
	if status, _ := request(t, c, http.MethodPost, ts.URL+"/api/login", `{"password":"test"}`); status != 204 {
		t.Fatal(status)
	}
	base, _ := url.Parse(ts.URL)
	headers := http.Header{"Origin": {ts.URL}}
	for _, cookie := range c.Jar.Cookies(base) {
		headers.Add("Cookie", cookie.String())
	}
	ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/api/browser/stream", headers)
	if response != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	if err := ws.WriteJSON(browserCommand{Type: "navigate", URL: ts.URL + "/api/health"}); err != nil {
		t.Fatal(err)
	}
	var frame, location bool
	for !frame || !location {
		kind, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case kind == websocket.BinaryMessage:
			frame = len(data) > 0
		case strings.Contains(string(data), ts.URL+"/api/health"):
			location = true
		case strings.Contains(string(data), `"error"`):
			t.Fatal(string(data))
		}
	}
}

func TestBrowserControls(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_CHROMIUM") == "" {
		t.Skip("set MAESTRO_TEST_CHROMIUM to exercise the browser controls")
	}
	s, err := New(context.Background(), writeFakeAgentConfig(t, t.TempDir()), Options{Auth: AuthOptions{Password: "test"}, BrowserEnabled: true, TerminalEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	preview := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/preview", http.StatusFound)
			return
		}
		if r.URL.Path == "/pending" {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte(`<body style="background:green">
    <form action="/submitted"><input name="value" autofocus oninput="history.pushState({}, '', '/typed#'+this.value)"></form>
    <img src="/pending"></body>`))
	}))
	defer preview.Close()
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
		chromedp.Click(`[aria-controls="hostBrowser"]`),
		chromedp.WaitVisible("#browserAddress"),
		chromedp.Poll(`document.querySelector("#browserStatus").textContent === ""`, nil),
		chromedp.SetValue("#browserAddress", preview.URL),
		chromedp.Click("#browserNav button:not([type])"),
		chromedp.Poll(`document.querySelector("#browserAddress").value.endsWith("/preview")`, nil),
		chromedp.Poll(`document.querySelector("#browserScreen").getContext("2d").getImageData(10,90,1,1).data[1] > 100 && document.querySelector("#browserScreen").getContext("2d").getImageData(10,90,1,1).data[0] < 50`, nil),
		chromedp.Focus("#browserScreen"),
		chromedp.KeyEvent("a"),
		chromedp.Poll(`document.querySelector("#browserAddress").value.endsWith("/typed#a")`, nil),
		chromedp.Click(`[data-browser="back"]`),
		chromedp.Poll(`browserAddress.value.endsWith("/preview")`, nil),
		chromedp.Click(`[data-browser="forward"]`),
		chromedp.Poll(`browserAddress.value.endsWith("/typed#a")`, nil),
		chromedp.Evaluate(`browserTyping.dispatchEvent(new InputEvent("beforeinput", {inputType:"deleteContentBackward", cancelable:true}))`, nil),
		chromedp.Poll(`browserAddress.value.endsWith("/typed#")`, nil),
		chromedp.Evaluate(`browserTyping.dispatchEvent(new KeyboardEvent("keydown", {key:"Enter"}))`, nil),
		chromedp.Poll(`browserAddress.value.endsWith("/submitted?value=")`, nil),
		chromedp.Click(`[aria-controls="shell"]`),
		chromedp.Click(`[aria-controls="hostBrowser"]`),
		chromedp.Poll(`browserAddress.value.endsWith("/submitted?value=")`, nil),
		chromedp.Click(`[aria-label="Terminal layout"]`),
		chromedp.Click("#viewMenu button:first-child"),
		chromedp.WaitVisible(`#shellTabs [data-state="ready"]`),
		chromedp.Click("#addShell"),
		chromedp.WaitVisible(`#shellTabs > div:nth-child(2)[data-state="ready"]`),
		chromedp.Click("#shellTabs > div:first-child button:last-child"),
		chromedp.Click("#confirmOk"),
		chromedp.Poll(`shellTabs.children.length === 1 && shellTabs.innerText.includes("Shell 2")`, nil),
		chromedp.Poll(`shellScreens.contains(document.activeElement) && document.activeElement.tagName === "TEXTAREA"`, nil),
		chromedp.Click("#shellTabs button:last-child"),
		chromedp.Click("#confirmOk"),
		chromedp.Poll(`document.activeElement === startShell`, nil),
		chromedp.Click(`[aria-label="Maestro layout"]`),
		chromedp.Click("#viewMenu button:first-child"),
		chromedp.Poll(`shell.offsetWidth >= 320 && hostPanel.offsetWidth >= 320 && hostBrowser.offsetWidth >= 320`, nil),
		chromedp.EmulateViewport(390, 844),
		chromedp.Poll(`shell.offsetWidth === 390 && !hostPanel.offsetWidth && !hostBrowser.offsetWidth`, nil),
		chromedp.Click(`[aria-controls="hostBrowser"]`),
		chromedp.Poll(`hostBrowser.offsetWidth === 390 && !hostPanel.offsetWidth && !shell.offsetWidth`, nil),
		chromedp.EmulateViewport(1366, 768),
		chromedp.Poll(`shell.offsetWidth > 0 && hostPanel.offsetWidth > 0 && hostBrowser.offsetWidth > 0`, nil),
		chromedp.Evaluate(`void fetch('/api/logout', {method:'POST'})`, nil),
		chromedp.Poll(`browserAddress.value === "" && browserScreen.getContext("2d").getImageData(10,90,1,1).data[3] === 0 && browserStatus.textContent.includes("Disconnected")`, nil),
		chromedp.WaitVisible("#browserStart"),
		chromedp.Evaluate(`browserScreen.focus()`, nil),
		chromedp.Poll(`browserScreen.inert && document.activeElement !== browserScreen`, nil),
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
