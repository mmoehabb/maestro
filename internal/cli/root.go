// Package cli defines Maestro's command-line interface.
package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/mmoehabb/maestro/internal/app"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/version"
)

// NewRootCmd builds the full command tree. Exposed for tests.
func NewRootCmd(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:   "maestro",
		Short: "tmux for coding agents",
		Long: "Maestro orchestrates coding agents (codex, agy, opencode, ...) in tabs.\n" +
			"Each tab is a task with its own git worktree that becomes a PR.",
		Version:       version.Get().String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE:          func(cmd *cobra.Command, _ []string) error { return app.Run(cmd.Context(), ".", "", cmd.OutOrStdout()) },
	}
	var noWorktree bool
	root.PersistentFlags().BoolVar(&noWorktree, "no-worktree", false, "Use the current directory without Git worktrees")
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if !noWorktree {
			return nil
		}
		cmd.SetContext(app.WithNoWorktree(cmd.Context()))
		switch cmd.Name() {
		case "push", "pr", "merge", "checkpoint", "restore":
			return fmt.Errorf("%s is unavailable in no-worktree mode", cmd.Name())
		}
		if cmd.Name() == "auth" || (cmd.Parent() != nil && cmd.Parent().Name() == "auth") {
			return fmt.Errorf("forge authentication is unavailable in no-worktree mode")
		}
		return nil
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetVersionTemplate("{{.Version}}\n")

	root.AddCommand(
		newVersionCmd(),
		newDaemonCmd(),
		newServeCmd(),
		newServiceCmd(),
		newRenameCmd(),
		newStopCmd(),
		&cobra.Command{Use: "attach", Short: "Attach to project agents", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return app.Run(cmd.Context(), ".", "", cmd.OutOrStdout()) }},
		newTaskCmd(),
		newListCmd(),
		&cobra.Command{Use: "open <task>", Short: "Open the TUI focused on a task", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			return app.Run(cmd.Context(), ".", args[0], cmd.OutOrStdout())
		}},
		newSwitchCmd(),
		newHistoryCmd(),
		newNotesCmd(),
		newCheckpointCmd(),
		newRestoreCmd(),
		newForgeCmd("push"),
		newForgeCmd("pr"),
		newForgeCmd("merge"),
		newLifecycleCmd("archive"),
		newLifecycleCmd("reopen"),
		newLifecycleCmd("rm"),
		newDoctorCmd(),
		newAuthCmd(),
		newConfigCmd(),
		newThemeCmd(),
	)
	return root
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintln(cmd.OutOrStdout(), version.Get().String())
		},
	}
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	if handled, code := git.RunAskpass(os.Args[1:], os.Stdout); handled {
		return code
	}
	root := NewRootCmd(os.Stdout, os.Stderr)
	args := append([]string(nil), os.Args[1:]...)
	// Support the single-dash spelling as a leading option. Leave subcommand
	// arguments to Cobra so a task title or prompt can contain the same text.
	if len(args) > 0 && args[0] == "-no-worktree" {
		args[0] = "--no-worktree"
	}
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "maestro:", err)
		return 1
	}
	return 0
}
