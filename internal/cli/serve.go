package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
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
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	server, password, err := web.Listen(ctx, paths, host, port, terminalEnabled, desktopEnabled)
	if err != nil {
		return err
	}
	if cwd, err := os.Getwd(); err == nil {
		_, _ = server.AddDirectory(ctx, cwd) // best effort; the UI can add any project
	}
	fmt.Fprintf(out, "Maestro web app: %s\n", server.URL)
	if password != "" {
		fmt.Fprintf(out, "Password: %s\n", password)
		fmt.Fprintln(out, "This password is printed once; store it now. Sign-in is required for this server.")
	}
	return server.Serve(ctx)
}
