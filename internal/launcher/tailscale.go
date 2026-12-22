package launcher

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"os/exec"
	"strings"
	"time"
)

type commandRunner func(context.Context, ...string) ([]byte, error)

func runTailscale(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "tailscale", args...).Output()
}

func resolve(ctx context.Context, run commandRunner) (string, error) {
	for _, args := range [][]string{{"up"}, {"ip", "-4"}} {
		out, err := run(ctx, args...)
		if ctx.Err() != nil {
			return "", errors.New("connection to Tailscale interrupted or timed out. Run tailscale up in a terminal and retry")
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("install Tailscale and make sure tailscale is on PATH")
		}
		if err != nil {
			return "", errors.New("tailscale " + strings.Join(args, " ") + " failed. Check the Tailscale service, sign-in and permissions in a terminal")
		}
		if args[0] == "ip" {
			ip, err := netip.ParseAddr(strings.TrimSpace(string(out)))
			if err == nil && ip.Is4() && ip.IsGlobalUnicast() {
				return ip.String(), nil
			}
		}
	}
	return "", errors.New("could not get a usable IPv4 address from Tailscale. Check tailscale ip -4")
}

func (l *Launcher) disable(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.token == "" || l.token != r.PostFormValue("token") || l.pending != nil {
		http.Error(w, "Return to the launcher.", http.StatusForbidden)
		return
	}
	if !l.updateSettings(func(p *settings) {
		p.AutoHost, p.AutoTerminal, p.AutoDesktop = false, false, false
	}) {
		http.Error(w, "Could not disable automatic hosting.", http.StatusInternalServerError)
		return
	}
	l.resolved = ""
	w.WriteHeader(http.StatusOK)
}

func (l *Launcher) tailscale(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	token := r.PostFormValue("token")
	l.mu.Lock()
	if token == "" || token != l.token || l.pending != nil {
		l.mu.Unlock()
		http.Error(w, "Return to the launcher.", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	l.pending = cancel
	l.resolved = ""
	l.mu.Unlock()
	ip, err := resolve(ctx, l.run)
	l.mu.Lock()
	defer l.mu.Unlock()
	if token != l.token {
		http.Error(w, "Startup canceled.", http.StatusConflict)
		return
	}
	l.pending = nil
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	l.resolved = ip
	w.WriteHeader(http.StatusOK)
}
