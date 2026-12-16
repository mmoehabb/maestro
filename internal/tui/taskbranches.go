package tui

import (
	"context"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/git"
)

type taskBranchPicker struct {
	branches git.Branches
	filter   textinput.Model
	selected int
	loaded   bool
	err      error
}

type taskBranchesMsg struct {
	dialog   *newTaskDialog
	picker   *taskBranchPicker
	branches git.Branches
	err      error
}

type taskBranchOption struct {
	label, ref string
}

func (d *newTaskDialog) openBranches(repo git.Repo) tea.Cmd {
	p := &taskBranchPicker{filter: textinput.New()}
	p.filter.Placeholder = "Filter branches"
	p.filter.SetVirtualCursor(true)
	d.fields[1].Blur()
	d.branchPicker = p
	focus := inputCommand(&p.filter, p.filter.Focus())
	return tea.Batch(focus, func() tea.Msg {
		branches, err := repo.Branches(context.Background())
		return taskBranchesMsg{dialog: d, picker: p, branches: branches, err: err}
	})
}

func (p *taskBranchPicker) matches() []taskBranchOption {
	var matches []taskBranchOption
	query := strings.ToLower(p.filter.Value())
	for _, group := range []struct {
		names         []string
		prefix, label string
	}{
		{p.branches.Local, "refs/heads/", " (local)"},
		{p.branches.Remote, "refs/remotes/", " (remote)"},
	} {
		for _, name := range group.names {
			if strings.Contains(strings.ToLower(name), query) {
				matches = append(matches, taskBranchOption{name + group.label, group.prefix + name})
			}
		}
	}
	return matches
}

func (p *taskBranchPicker) input(msg tea.Msg) tea.Cmd {
	before := p.filter.Value()
	var cmd tea.Cmd
	p.filter, cmd = p.filter.Update(msg)
	if before != p.filter.Value() {
		p.selected = 0
	}
	return inputCommand(&p.filter, cmd)
}

func (d *newTaskDialog) branchKey(msg tea.KeyPressMsg) tea.Cmd {
	p := d.branchPicker
	switch msg.String() {
	case "esc", "f2":
		d.branchPicker = nil
		return d.focus(1)
	case "up":
		p.selected = max(0, p.selected-1)
	case "down":
		p.selected = min(max(0, len(p.matches())-1), p.selected+1)
	case "enter":
		if options := p.matches(); p.selected < len(options) {
			d.fields[1].SetValue(options[p.selected].ref)
			d.branchPicker = nil
			return d.focus(1)
		}
	default:
		return p.input(msg)
	}
	return nil
}

func (p *taskBranchPicker) view(width, height int, palette config.Palette) string {
	contentWidth := max(1, min(56, width-12))
	p.filter.SetWidth(contentWidth)
	p.filter.SetStyles(inputStyles(palette))
	accent := colored(palette.Accent)
	lines := []string{accent.Bold(true).Render("Choose base branch"), p.filter.View()}
	options := p.matches()
	switch {
	case !p.loaded:
		lines = append(lines, "Loading branches…")
	case p.err != nil:
		lines = append(lines, "Could not load branches. Press Esc to enter a ref.")
	case len(options) == 0:
		lines = append(lines, "No matching branches")
	default:
		count := max(1, min(6, height-9))
		start := max(0, p.selected-count+1)
		for i := start; i < min(start+count, len(options)); i++ {
			label := ansi.Truncate(options[i].label, contentWidth, "…")
			if i == p.selected {
				lines = append(lines, accent.Render("› "+label))
			} else {
				lines = append(lines, "  "+label)
			}
		}
	}
	return strings.Join(append(lines, "↑/↓ move · Enter select · Esc back"), "\n")
}
