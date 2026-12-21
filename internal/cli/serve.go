package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/web"
)

const webPasswordEnv = web.PasswordEnv

func newServeCmd() *cobra.Command {
	var host, port string
	var terminalEnabled, desktopEnabled bool
	var legacy bool
	paths := config.DefaultPaths()
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve the Maestro web app for browsers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if legacy {
				return fmt.Errorf("--enable-browser was removed. Use --enable-desktop only for full host control")
			}
			return runServe(cmd.Context(), cmd.OutOrStdout(), host, port, paths, terminalEnabled, desktopEnabled)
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

func runServe(ctx context.Context, out io.Writer, host, port string, paths config.Paths, terminalEnabled, desktopEnabled bool) error {
	if err := validatePort(port); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	required := terminalEnabled || desktopEnabled || !web.IsLoopbackHost(host)
	inherited := os.Getenv(webPasswordEnv)
	password := inherited
	if !required {
		password = ""
	} else if password == "" {
		var err error
		if password, err = web.GeneratePassword(); err != nil {
			return err
		}
	}
	server, err := web.New(ctx, paths, web.Options{
		Auth: web.AuthOptions{Required: required, Password: password}, TerminalEnabled: terminalEnabled, DesktopEnabled: desktopEnabled,
	})
	if err != nil {
		return err
	}
	defer server.Close()
	if cwd, err := os.Getwd(); err == nil {
		_, _ = server.AddDirectory(ctx, cwd) // best effort; the UI can add any project
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	defer listener.Close()
	fmt.Fprintf(out, "Maestro web app: %s\n", displayURL(host, port))
	if required && !inheritedSet(inherited) {
		fmt.Fprintf(out, "Password: %s\n", password)
		fmt.Fprintln(out, "This password is printed once; store it now. Sign-in is required for this server.")
	}
	return server.Serve(ctx, listener)
}

func inheritedSet(value string) bool { return value != "" }

func validatePort(port string) error {
	value, err := strconv.Atoi(port)
	if err != nil || value < 1 || value > 65535 {
		return fmt.Errorf("invalid port %q", port)
	}
	return nil
}

// displayURL renders a clickable URL, mapping unspecified bind addresses to
// the loopback address they expose locally.
func displayURL(host, port string) string {
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}
