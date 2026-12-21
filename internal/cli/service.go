package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/web"
)

func newServiceCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "service", Short: "Manage the Maestro web service"}
	cmd.AddCommand(newServiceStartCmd(), newServiceStopCmd(), newServiceStatusCmd())
	return cmd
}

func newServiceStartCmd() *cobra.Command {
	var host, port string
	var terminalEnabled, desktopEnabled bool
	var legacy bool
	paths := config.DefaultPaths()
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the web service in the background",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if legacy {
				return fmt.Errorf("--enable-browser was removed. Use --enable-desktop only for full host control")
			}
			return runServiceStart(cmd.Context(), cmd.OutOrStdout(), host, port, paths, terminalEnabled, desktopEnabled)
		},
	}
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "address to bind; non-local addresses require a password")
	cmd.Flags().StringVar(&port, "port", "3484", "TCP port to listen on")
	cmd.Flags().BoolVar(&legacy, "enable-browser", false, "removed")
	_ = cmd.Flags().MarkHidden("enable-browser")
	cmd.Flags().BoolVar(&desktopEnabled, "enable-desktop", false, "enable full X11 desktop control and require web sign-in")
	cmd.Flags().BoolVar(&terminalEnabled, "enable-terminal", false, "enable the host shell and require web sign-in")
	cmd.Flags().StringVar(&paths.DataDir, "data-dir", paths.DataDir, "Maestro data directory")
	cmd.Flags().StringVar(&paths.ConfigFile, "config-file", paths.ConfigFile, "Global configuration file")
	return cmd
}

func newServiceStopCmd() *cobra.Command {
	paths := config.DefaultPaths()
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the background web service; agents save their history first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServiceStop(cmd.OutOrStdout(), paths)
		},
	}
	cmd.Flags().StringVar(&paths.DataDir, "data-dir", paths.DataDir, "Maestro data directory")
	cmd.Flags().StringVar(&paths.ConfigFile, "config-file", paths.ConfigFile, "Global configuration file")
	return cmd
}

func newServiceStatusCmd() *cobra.Command {
	paths := config.DefaultPaths()
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show whether the web service is running",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runServiceStatus(cmd.OutOrStdout(), paths)
		},
	}
	cmd.Flags().StringVar(&paths.DataDir, "data-dir", paths.DataDir, "Maestro data directory")
	cmd.Flags().StringVar(&paths.ConfigFile, "config-file", paths.ConfigFile, "Global configuration file")
	return cmd
}

type serviceState struct {
	PID  int    `json:"pid"`
	Host string `json:"host"`
	Port string `json:"port"`
}

func statePath(dataDir string) string { return filepath.Join(dataDir, "web.json") }
func logPath(dataDir string) string   { return filepath.Join(dataDir, "web.log") }

// readState returns the recorded service state when that process is still
// alive; stale state files are removed.
func readState(dataDir string) (serviceState, bool) {
	body, err := os.ReadFile(statePath(dataDir))
	if err != nil {
		return serviceState{}, false
	}
	var state serviceState
	if err := json.Unmarshal(body, &state); err != nil || state.PID <= 0 {
		_ = os.Remove(statePath(dataDir))
		return serviceState{}, false
	}
	if !processAlive(state.PID) {
		_ = os.Remove(statePath(dataDir))
		return serviceState{}, false
	}
	return state, true
}

// serviceExecutable resolves the binary that runs the web server. Tests
// override it to point at a freshly built maestro binary.
var serviceExecutable = os.Executable

func runServiceStart(ctx context.Context, out io.Writer, host, port string, paths config.Paths, terminalEnabled, desktopEnabled bool) error {
	if err := validatePort(port); err != nil {
		return err
	}
	if err := os.MkdirAll(paths.DataDir, 0o700); err != nil {
		return err
	}
	if state, ok := readState(paths.DataDir); ok {
		return fmt.Errorf("the web service is already running (pid %d) at %s", state.PID, displayURL(state.Host, state.Port))
	}
	password := ""
	if terminalEnabled || desktopEnabled || !web.IsLoopbackHost(host) {
		var err error
		if password, err = web.GeneratePassword(); err != nil {
			return err
		}
	}
	executable, err := serviceExecutable()
	if err != nil {
		return err
	}
	args := []string{
		"serve",
		"--host", host, "--port", port,
		"--data-dir", paths.DataDir, "--config-file", paths.ConfigFile,
	}
	if desktopEnabled {
		args = append(args, "--enable-desktop")
	}
	if terminalEnabled {
		args = append(args, "--enable-terminal")
	}
	child := exec.Command(executable, args...)
	if password != "" {
		child.Env = append(os.Environ(), webPasswordEnv+"="+password)
	}
	log, err := os.OpenFile(logPath(paths.DataDir), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	child.Stdout, child.Stderr = log, log
	backgroundProcess(child)
	if err := child.Start(); err != nil {
		return fmt.Errorf("start web service: %w", err)
	}
	state := serviceState{PID: child.Process.Pid, Host: host, Port: port}
	body, _ := json.Marshal(state)
	if err := os.WriteFile(statePath(paths.DataDir), body, 0o600); err != nil {
		_ = stopProcess(state.PID)
		return err
	}
	if err := probeWeb(ctx, probeBase(host, port), 15*time.Second); err != nil {
		_ = stopProcess(state.PID)
		_ = os.Remove(statePath(paths.DataDir))
		return fmt.Errorf("web service did not become ready; inspect %s: %w", logPath(paths.DataDir), err)
	}
	fmt.Fprintf(out, "Maestro web app: %s\n", displayURL(host, port))
	if password != "" {
		fmt.Fprintf(out, "Password: %s\n", password)
		fmt.Fprintln(out, "This password is printed once; store it now. Sign-in is required for this server.")
	}
	return nil
}

func runServiceStop(out io.Writer, paths config.Paths) error {
	state, ok := readState(paths.DataDir)
	if !ok {
		fmt.Fprintln(out, "the web service is not running")
		return nil
	}
	if err := stopProcess(state.PID); err != nil {
		return fmt.Errorf("stop web service: %w", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for processAlive(state.PID) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if processAlive(state.PID) {
		_ = stopForce(state.PID)
		deadline = time.Now().Add(3 * time.Second)
		for processAlive(state.PID) && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if processAlive(state.PID) {
		return fmt.Errorf("the web service (pid %d) did not stop; inspect the log", state.PID)
	}
	_ = os.Remove(statePath(paths.DataDir))
	fmt.Fprintf(out, "stopped the web service (pid %d)\n", state.PID)
	return nil
}

func runServiceStatus(out io.Writer, paths config.Paths) error {
	state, ok := readState(paths.DataDir)
	if !ok {
		fmt.Fprintln(out, "the web service is stopped")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := probeWeb(ctx, probeBase(state.Host, state.Port), time.Second); err != nil {
		fmt.Fprintf(out, "the web service (pid %d) is not responding\n", state.PID)
		return nil
	}
	fmt.Fprintf(out, "the web service is running (pid %d) at %s\n", state.PID, displayURL(state.Host, state.Port))
	return nil
}

// probeBase returns the health endpoint base for the bound host; unspecified
// addresses are reachable on the loopback interface.
func probeBase(host, port string) string {
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func probeWeb(ctx context.Context, base string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 750 * time.Millisecond}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/health", nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("health check timed out")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
