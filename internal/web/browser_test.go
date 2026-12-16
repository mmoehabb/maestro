package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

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
	s, err := New(context.Background(), writeFakeAgentConfig(t, t.TempDir()), Options{Auth: AuthOptions{Password: "test"}, BrowserEnabled: true})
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
		chromedp.Navigate(ts.URL),
		chromedp.SendKeys("#password", "test"),
		chromedp.Click("#loginForm button"),
		chromedp.Click("#openBrowser"),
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
		chromedp.Click("#browserHide"),
		chromedp.Click("#openBrowser"),
		chromedp.Evaluate(`void fetch('/api/logout', {method:'POST'})`, nil),
		chromedp.Poll(`browserAddress.value === "" && browserScreen.getContext("2d").getImageData(10,90,1,1).data[3] === 0 && browserStatus.textContent.includes("Disconnected")`, nil),
		chromedp.Click("#browserEnd"),
	}
	for i, action := range actions {
		if err := chromedp.Run(tab, action); err != nil {
			t.Fatalf("browser action %d: %v", i, err)
		}
	}
}
