package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type commandRunner func(context.Context, ...string) ([]byte, error)

func runTailscale(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

const manualUp = "Run sudo tailscale up in a terminal, then retry"

func authorize(ctx context.Context, run commandRunner) error {
	// Never use a PATH lookup or form values for privileged commands.
	_, err := run(ctx, "/usr/bin/pkexec", "--disable-internal-agent", "/usr/bin/tailscale", "up")
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 126 {
		return errors.New("authorization for Tailscale canceled")
	}
	return errors.New("could not start Tailscale with administrator privileges. " + manualUp)
}

func connectTailscale(ctx context.Context, run commandRunner) error {
	if runtime.GOOS == "linux" {
		out, err := run(ctx, "tailscale", "status", "--json")
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return err
			}
			return errors.New("cannot check Tailscale status. Check that tailscaled is running and run tailscale status in a terminal")
		}
		var status struct{ BackendState string }
		if json.Unmarshal(out, &status) == nil {
			switch status.BackendState {
			case "Running":
				return nil
			case "NeedsLogin":
				return errors.New("sign in to Tailscale in a terminal with tailscale login, then retry")
			case "NeedsMachineAuth":
				return errors.New("have your Tailscale administrator approve this device, then retry")
			}
		}
	}
	_, err := run(ctx, "tailscale", "up")
	if err == nil || errors.Is(err, exec.ErrNotFound) || ctx.Err() != nil {
		return err
	}
	// Output stores stderr on ExitError. Never expose raw CLI output to the page.
	var exit *exec.ExitError
	if runtime.GOOS == "linux" && errors.As(err, &exit) {
		msg := strings.ToLower(string(exit.Stderr))
		if strings.Contains(msg, "access denied:") || strings.Contains(msg, "permission denied") || strings.Contains(msg, "sudo tailscale up") {
			return authorize(ctx, run)
		}
	}
	return errors.New("tailscale up failed. Check the Tailscale service and sign-in with tailscale up in a terminal")
}

func resolve(ctx context.Context, run commandRunner) (string, error) {
	err := connectTailscale(ctx, run)
	var out []byte
	if err == nil && ctx.Err() == nil {
		out, err = run(ctx, "tailscale", "ip", "-4")
		if err != nil && !errors.Is(err, exec.ErrNotFound) {
			err = errors.New("could not get a Tailscale address. Check tailscale ip -4 in a terminal")
		}
	}
	if ctx.Err() != nil {
		return "", errors.New("connection to Tailscale interrupted or timed out. Run tailscale up in a terminal and retry")
	}
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("install Tailscale and make sure tailscale is on PATH")
	}
	if err != nil {
		return "", err
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(string(out)))
	if err == nil && ip.Is4() && ip.IsGlobalUnicast() {
		return ip.String(), nil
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
	timeout := 30 * time.Second
	if runtime.GOOS == "linux" {
		timeout = 120 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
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
