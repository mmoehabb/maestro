// Package launcher serves the private startup screen inside the desktop app.
// Its routes are never registered with the Maestro web server.
package launcher

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/web"
)

//go:embed index.html launcher.css launcher.js
var files embed.FS

var page = template.Must(template.ParseFS(files, "index.html"))

type settings struct {
	Mode, URL, Host, Port               string
	AutoHost, AutoTerminal, AutoDesktop bool
}

type Launcher struct {
	paths    config.Paths
	mux      *http.ServeMux
	mu       sync.Mutex
	prefs    settings
	token    string
	cancel   context.CancelFunc
	done     chan error
	shared   bool
	startup  bool
	pending  context.CancelFunc
	resolved string
	run      commandRunner
}

func New(paths config.Paths) *Launcher {
	l := &Launcher{paths: paths, mux: http.NewServeMux(), token: rand.Text()}
	l.prefs = l.loadSettings()
	l.startup = l.prefs.AutoHost
	l.run = runTailscale
	l.mux.HandleFunc("POST /tailscale", l.tailscale)
	l.mux.HandleFunc("POST /disable", l.disable)
	l.mux.HandleFunc("GET /{$}", l.index)
	l.mux.HandleFunc("POST /launch", l.launch)
	l.mux.Handle("GET /launcher.css", http.FileServerFS(files))
	l.mux.Handle("GET /launcher.js", http.FileServerFS(files))
	l.mux.Handle("GET /assets/", web.Assets())
	return l
}

func (l *Launcher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	l.mux.ServeHTTP(w, r)
}

func (l *Launcher) index(w http.ResponseWriter, _ *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	startup := l.startup
	l.startup = false
	prefs := l.prefs
	if startup {
		prefs.Mode = "host"
	}
	_ = page.Execute(w, struct {
		settings
		Token        string
		Addresses    []string
		X11, Startup bool
	}{prefs, l.token, addresses(), hasX11(), startup})
}

func hasX11() bool {
	return runtime.GOOS == "linux" && os.Getenv("XDG_SESSION_TYPE") != "wayland" && os.Getenv("DISPLAY") != ""
}

// addresses lists usable LAN and VPN addresses for binding and sharing.
func addresses() []string {
	var result []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().IsGlobalUnicast() {
			result = append(result, p.Addr().String())
		}
	}
	return result
}

type destination struct {
	URL          string
	Password     string
	AuthRequired bool
	Addresses    []string
	Warning      string
}

func (l *Launcher) launch(w http.ResponseWriter, r *http.Request) {
	// Window close and return-to-launcher callbacks need the mutex even if
	// a client stalls halfway through sending the form.
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid launcher form", http.StatusBadRequest)
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// Only the local form receives a capability. Revoke it before navigating
	// away so remote content and browser history cannot start a second host.
	if l.pending != nil || l.token == "" || r.PostFormValue("token") != l.token {
		http.Error(w, "Return to the launcher and try again.", http.StatusForbidden)
		return
	}
	p := l.prefs
	p.Mode = r.PostFormValue("mode")
	auto := r.PostFormValue("auto") == "on"
	terminal, desktop := r.PostFormValue("terminal") == "on", r.PostFormValue("desktop") == "on"
	var dest destination
	var err error
	switch p.Mode {
	case "connect":
		dest.URL, err = connect(r.Context(), strings.TrimSpace(r.PostForm.Get("url")))
		p.URL = dest.URL
	case "host":
		p.Host, p.Port = r.PostFormValue("host"), r.PostFormValue("port")
		if auto {
			if l.resolved == "" {
				http.Error(w, "Connect to Tailscale first.", http.StatusBadRequest)
				return
			}
			p.Host = l.resolved
			l.resolved = ""
			desktop = hasX11() && desktop
		}
		dest, err = l.host(p, terminal, desktop)
		if auto && p.AutoDesktop && !hasX11() {
			dest.Warning = "Desktop sharing skipped because X11 is unavailable."
		}
	default:
		err = errors.New("choose Connect or Host")
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	l.token = ""
	if !l.updateSettings(func(current *settings) {
		current.Mode = p.Mode
		if p.Mode == "connect" {
			current.URL = p.URL
			return
		}
		current.Port = p.Port
		if !auto {
			current.Host = p.Host
			return
		}
		current.AutoHost, current.AutoTerminal = true, terminal
		if hasX11() {
			current.AutoDesktop = desktop
		}
	}) {
		dest.Warning += " Could not save launcher settings."
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(dest)
}

func connect(ctx context.Context, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("enter a server address such as https://maestro.example.com without credentials, paths or query parameters")
	}
	base := u.Scheme + "://" + u.Host
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/health", nil)
	if err != nil {
		return "", err
	}
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot reach Maestro: %w", err)
	}
	defer resp.Body.Close()
	var health struct {
		OK      bool
		Version string
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health) != nil || !health.OK || health.Version == "" {
		return "", errors.New("expected a healthy Maestro server at this address. Check the URL and protocol")
	}
	return base, nil
}

func (l *Launcher) host(p settings, terminal, desktop bool) (destination, error) {
	ip, err := netip.ParseAddr(p.Host)
	if err != nil {
		return destination{}, errors.New("select a valid local IP address")
	}
	// The server outlives the launcher page and its request.
	ctx, cancel := context.WithCancel(context.Background())
	server, password, err := web.Listen(ctx, l.paths, p.Host, p.Port, terminal, desktop)
	if err != nil {
		cancel()
		return destination{}, fmt.Errorf("cannot start server: %w", err)
	}
	localURL, err := server.DesktopURL()
	if err != nil {
		cancel()
		return destination{}, fmt.Errorf("cannot open local desktop connection: %w", err)
	}
	done := make(chan error, 1)
	l.cancel, l.done, l.shared = cancel, done, server.Remote
	go func() { done <- server.Serve(ctx) }()
	dest := destination{URL: localURL, Password: password, AuthRequired: server.AuthRequired()}
	if ip.IsUnspecified() {
		for _, address := range addresses() {
			if ip.Is4() && net.ParseIP(address).To4() == nil {
				continue
			}
			dest.Addresses = append(dest.Addresses, web.DisplayURL(address, p.Port))
		}
	} else if server.Remote {
		dest.Addresses = []string{server.URL}
	}
	return dest, nil
}

func (l *Launcher) Shared() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.shared
}

// Reset stops only a server launched by this application and waits for its
// projects and listeners to close before allowing another launch.
func (l *Launcher) Reset() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.startup = false
	if l.pending != nil {
		l.pending()
		l.pending = nil
	}
	l.resolved = ""
	l.token = rand.Text()
	if l.cancel == nil {
		return nil
	}
	l.cancel()
	err := <-l.done
	l.cancel, l.done, l.shared = nil, nil, false
	return err
}
