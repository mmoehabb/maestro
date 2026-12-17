package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	xterm "github.com/charmbracelet/x/term"

	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"

	"github.com/mmoehabb/maestro/internal/agent"
	"github.com/mmoehabb/maestro/internal/app"
	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/core"
	"github.com/mmoehabb/maestro/internal/term"
	"github.com/mmoehabb/maestro/internal/tui"
)

func newTaskCmd() *cobra.Command {
	var in core.NewTask
	cmd := &cobra.Command{
		Use: "new <title>", Short: "Create a task and worktree; launch with maestro open", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := app.Open(cmd.Context(), ".", config.DefaultPaths())
			if err != nil {
				return err
			}
			defer s.Store.Close()
			in.Title = args[0]
			t, err := s.Create(cmd.Context(), in)
			if err != nil {
				return err
			}
			if s.NoWorktree {
				fmt.Fprintf(cmd.OutOrStdout(), "Created %s\nDirectory: %s\nAgent: %s\nLaunch: maestro -no-worktree open %s\n", t.Slug, t.Worktree, t.Agent, t.Slug)
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created %s\nBranch: %s\nWorktree: %s\nAgent: %s\nLaunch: maestro open %s\n", t.Slug, t.Branch, t.Worktree, t.Agent, t.Slug)
			return nil
		},
	}
	cmd.Flags().StringVarP(&in.Agent, "agent", "a", "", "Configured agent (defaults to default_agent)")
	cmd.Flags().StringVarP(&in.Base, "base", "b", "", "Base branch or commit")
	cmd.Flags().StringVarP(&in.Prompt, "prompt", "p", "", "First prompt, saved for agent launch")
	return cmd
}

func newListCmd() *cobra.Command {
	var all, archived, asJSON bool
	cmd := &cobra.Command{
		Use: "ls", Aliases: []string{"list", "tabs"}, Short: "List task tabs", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := app.Open(cmd.Context(), ".", config.DefaultPaths())
			if err != nil {
				return err
			}
			defer s.Store.Close()
			tasks, err := s.List(cmd.Context(), all || archived)
			if err != nil {
				return err
			}
			if archived {
				filtered := tasks[:0]
				for _, task := range tasks {
					if task.Lifecycle == "archived" {
						filtered = append(filtered, task)
					}
				}
				tasks = filtered
			}
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(tasks)
			}
			if len(tasks) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No tasks. Create one with: maestro new <title>")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			if s.NoWorktree {
				fmt.Fprintln(w, "TASK\tTITLE\tSTATE\tAGENT")
				for _, t := range tasks {
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.Slug, t.Title, t.Lifecycle, t.Agent)
				}
				return w.Flush()
			}
			fmt.Fprintln(w, "TASK\tTITLE\tSTATE\tAGENT\tBRANCH\tPR\tCI\tREVIEW")
			for _, t := range tasks {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", t.Slug, t.Title, t.Lifecycle, t.Agent, t.Branch, t.PRURL, t.CIState, t.ReviewState)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include archived tasks")
	cmd.Flags().BoolVar(&archived, "archived", false, "List only archived tasks")
	cmd.MarkFlagsMutuallyExclusive("all", "archived")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

func effectiveConfig(cmd *cobra.Command) (config.Config, error) {
	repo, _ := app.Workspace(cmd.Context(), ".")
	return config.Load(config.DefaultPaths(), repo.Root)
}

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use: "config", Short: "Print effective configuration", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := effectiveConfig(cmd)
			if err != nil {
				return err
			}
			if cfg.GitLab.Token != "" {
				cfg.GitLab.Token = "[redacted]"
			}
			if cfg.GitHub.Token != "" {
				cfg.GitHub.Token = "[redacted]"
			}
			return toml.NewEncoder(cmd.OutOrStdout()).Encode(cfg)
		},
	}
	var agentsPath bool
	pathCmd := &cobra.Command{
		Use: "path", Short: "Print the global configuration path", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			paths := config.DefaultPaths()
			if agentsPath {
				fmt.Fprintln(cmd.OutOrStdout(), paths.AgentsFile())
				return
			}
			fmt.Fprintln(cmd.OutOrStdout(), paths.ConfigFile)
		},
	}
	pathCmd.Flags().BoolVar(&agentsPath, "agents", false, "Print the global agent catalog path")
	agentsCmd := &cobra.Command{
		Use: "agents --defaults", Short: "Print the shipped agent catalog as TOML", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if defaults, _ := cmd.Flags().GetBool("defaults"); !defaults {
				return fmt.Errorf("use --defaults to print the shipped agent catalog")
			}
			_, err := fmt.Fprint(cmd.OutOrStdout(), config.DefaultAgentCatalog())
			return err
		},
	}
	agentsCmd.Flags().Bool("defaults", false, "Print the shipped agent catalog")
	cmd.AddCommand(pathCmd, agentsCmd)
	return cmd
}

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use: "doctor", Short: "Report installed commands and configuration", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := effectiveConfig(cmd)
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			enhanced := false
			probeStatus := "not probed (non-interactive input/output)"
			if output, ok := w.(*os.File); ok && xterm.IsTerminal(output.Fd()) && xterm.IsTerminal(os.Stdin.Fd()) {
				enhanced, err = tui.ProbeKeyboard(cmd.Context(), os.Stdin, w)
				if err != nil {
					return err
				}
				probeStatus = "unsupported"
				if enhanced {
					probeStatus = "supported"
				}
			}
			path, err := exec.LookPath("git")
			if err != nil {
				fmt.Fprintln(w, "git: not found")
			} else {
				fmt.Fprintln(w, "git:", path, commandVersion(cmd.Context(), path))
			}
			names := make([]string, 0, len(cfg.Agents))
			for name := range cfg.Agents {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				path, err := (agent.Generic{Name: name, Config: cfg.Agents[name]}).Detect()
				if err != nil {
					fmt.Fprintf(w, "%s: not found (%s)\n", name, cfg.Agents[name].Executable())
				} else {
					fmt.Fprintf(w, "%s: %s %s\n", name, path, commandVersion(cmd.Context(), path))
				}
			}
			authCtx, stopAuth := context.WithTimeout(cmd.Context(), 10*time.Second)
			host := repositoryAuthHost(authCtx, cfg)
			source, authErr := checkAuth(authCtx, cfg, host)
			stopAuth()
			if authErr != nil {
				fmt.Fprintf(w, "%s: %v\n", host, authErr)
			} else {
				fmt.Fprintf(w, "%s: authenticated (%s)\n", host, source)
			}
			fmt.Fprintf(w, "config: %s\nworktrees: %s\n", config.DefaultPaths().ConfigFile, cfg.Worktree.Root)
			fmt.Fprintf(w, "keyboard disambiguation: %s\nactive prefix: %s (preferred: %s)\n", probeStatus, term.ActivePrefix(cfg.Prefix, cfg.PrefixFallback, enhanced), cfg.Prefix)
			if cfg.Icons == "nerd" {
				fmt.Fprintln(w, "icons: Unicode fallback (Nerd Font availability cannot be reliably queried)")
			} else {
				fmt.Fprintln(w, "icons:", cfg.Icons)
			}
			return nil
		},
	}
}

func commandVersion(ctx context.Context, command string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, command, "--version").Output()
	if err != nil {
		return "(version unavailable)"
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line
}
