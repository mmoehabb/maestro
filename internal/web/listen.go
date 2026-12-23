package web

import (
	"context"
	"fmt"
	"net"
	"os"
	"strconv"

	"github.com/mmoehabb/maestro/internal/config"
)

// Host owns a bound web server. Call Serve once to run it until cancellation.
type Host struct {
	*Server
	listener net.Listener
	local    net.Listener
	URL      string
	Remote   bool
}

func (h *Host) AuthRequired() bool {
	return h.auth.required
}

func ValidatePort(port string) error {
	value, err := strconv.Atoi(port)
	if err != nil || value < 1 || value > 65535 {
		return fmt.Errorf("invalid port %q", port)
	}
	return nil
}

func DisplayURL(host, port string) string {
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// Listen applies the same authentication policy to CLI and desktop hosts.
// Only a newly generated password is returned for one-time display.
func Listen(ctx context.Context, paths config.Paths, host, port string, terminal, desktop bool) (*Host, string, error) {
	if err := ValidatePort(port); err != nil {
		return nil, "", err
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, "", err
	}
	addr := listener.Addr().(*net.TCPAddr)
	remote := !addr.IP.IsLoopback()
	required := remote || terminal || desktop || !IsLoopbackHost(host)
	var generated, password string
	if required {
		password = os.Getenv(PasswordEnv)
		if password == "" {
			generated, err = GeneratePassword()
			if err != nil {
				_ = listener.Close()
				return nil, "", err
			}
			password = generated
		}
	}
	server, err := New(ctx, paths, Options{
		Auth:            AuthOptions{Required: required, Password: password},
		TerminalEnabled: terminal, DesktopEnabled: desktop,
	})
	if err != nil {
		_ = listener.Close()
		return nil, "", err
	}
	return &Host{Server: server, listener: listener, URL: DisplayURL(host, port), Remote: remote}, generated, nil
}

// DesktopURL lets the native window use loopback while sharing over a specific
// network interface. Both listeners serve the same authenticated application.
func (h *Host) DesktopURL() (string, error) {
	if !h.Remote || h.listener.Addr().(*net.TCPAddr).IP.IsUnspecified() {
		return h.URL, nil
	}
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		_ = h.listener.Close()
		h.Close()
		return "", err
	}
	h.local = local
	return "http://" + local.Addr().String(), nil
}

func (h *Host) Serve(ctx context.Context) error {
	if h.local != nil {
		return h.serve(ctx, h.listener, h.local)
	}
	return h.Server.Serve(ctx, h.listener)
}
