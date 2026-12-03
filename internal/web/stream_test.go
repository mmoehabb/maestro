package web

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/mmoehabb/maestro/internal/testutil"
)

// setupTask adds the repo as a project and creates one fake-agent session.
func setupTask(t *testing.T, base, repo string) (projectID, taskID int64) {
	t.Helper()
	c := client(t)
	status, body := request(t, c, http.MethodPost, base+"/api/projects", encodeBody(t, map[string]string{"path": repo}))
	if status != http.StatusCreated {
		t.Fatalf("add project: %d %s", status, body)
	}
	pid := extractID(t, body)
	idText := strconv.FormatInt(pid, 10)
	status, body = request(t, c, http.MethodPost, base+"/api/projects/"+idText+"/tasks",
		encodeBody(t, map[string]string{"title": "Web check", "agent": "fake", "prompt": "hello"}))
	if status != http.StatusCreated {
		t.Fatalf("create task: %d %s", status, body)
	}
	return pid, extractID(t, body)
}

func readFrame(t *testing.T, conn *websocket.Conn, timeout time.Duration, want func(string) bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(time.Until(deadline)))
		var msg streamMessage
		if err := conn.ReadJSON(&msg); err != nil {
			t.Fatalf("read frame: %v", err)
		}
		if msg.Frame == nil {
			continue
		}
		text := msg.Frame.Screen + "\n" + strings.Join(msg.Frame.Lines, "\n") + "\n" + msg.Frame.Bottom
		if want(text) {
			return
		}
	}
}

func TestWebTerminalStream(t *testing.T) {
	t.Setenv("MAESTRO_TEST_HELPER", "1")
	configureFakeAgentRace(t)
	ts := newTestServer(t, AuthOptions{})
	base := ts.URL
	repo := testutil.Repo(t)
	projectID, taskID := setupTask(t, base, repo)

	dialURL := "ws" + strings.TrimPrefix(base, "http") +
		"/api/projects/" + strconv.FormatInt(projectID, 10) +
		"/tasks/" + strconv.FormatInt(taskID, 10) + "/stream"
	conn, resp, err := websocket.DefaultDialer.Dial(dialURL, nil)
	if err != nil {
		t.Fatalf("dial stream: %v", err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello streamMessage
	if err := conn.ReadJSON(&hello); err != nil {
		t.Fatalf("read hello: %v", err)
	}
	if hello.Type != "hello" || !hello.Interactive {
		t.Fatalf("expected interactive hello, got %+v", hello)
	}

	// The initial frame renders the freshly started agent's banner.
	readFrame(t, conn, 10*time.Second, func(text string) bool {
		return strings.Contains(text, "ready new")
	})

	// Raw keystrokes flow straight to the agent: typing a line and Enter
	// produces the agent's reply on the next frames.
	if err := conn.WriteJSON(clientMessage{Type: "input", Data: "ping\r"}); err != nil {
		t.Fatalf("send input: %v", err)
	}
	readFrame(t, conn, 10*time.Second, func(text string) bool {
		return strings.Contains(text, "working: ping")
	})

	// Resizes are accepted; the stream keeps working afterwards.
	if err := conn.WriteJSON(clientMessage{Type: "resize", Cols: 100, Rows: 30}); err != nil {
		t.Fatalf("send resize: %v", err)
	}
	if err := conn.WriteJSON(clientMessage{Type: "input", Data: "second\r"}); err != nil {
		t.Fatalf("send input after resize: %v", err)
	}
	readFrame(t, conn, 10*time.Second, func(text string) bool {
		return strings.Contains(text, "working: second")
	})
}
