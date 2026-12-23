//go:build desktop

package main

import (
	"net/http/httptest"
	"testing"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/launcher"
)

func TestPrivateLauncher(t *testing.T) {
	const addr = "127.0.0.1:12345"
	const origin = "http://" + addr
	screen := launcher.New(config.Paths{DataDir: t.TempDir()})
	handler := privateLauncher(screen, addr, "/secret")
	for _, tc := range []struct {
		method, url, origin string
		want                int
	}{
		{"GET", origin + "/secret", "", 200},
		{"GET", origin + "/", "", 404},
		{"GET", "http://other.test/secret", "", 404},
		{"GET", origin + "/launcher.js", "", 200},
		{"POST", origin + "/launch", "http://other.test", 404},
		{"POST", origin + "/launch", "", 404},
		{"POST", origin + "/launch", origin, 403}, // still requires the launch token
		{"POST", origin + "/tailscale", "http://other.test", 404},
		{"POST", origin + "/tailscale", "", 404},
		{"POST", origin + "/tailscale", origin, 403},
		{"POST", origin + "/disable", "http://other.test", 404},
		{"POST", origin + "/disable", "", 404},
		{"POST", origin + "/disable", origin, 403},
		{"POST", origin + "/unknown", origin, 404},
	} {
		req := httptest.NewRequest(tc.method, tc.url, nil)
		req.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
	}
}
