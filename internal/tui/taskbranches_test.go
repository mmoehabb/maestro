package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/mmoehabb/maestro/internal/git"
)

func TestNewTaskBranchPicker(t *testing.T) {
	m := testModel(t)
	m.dispatch("c")
	m.dialogKey(tea.KeyPressMsg{Code: tea.KeyTab})
	m.dialogKey(tea.KeyPressMsg{Code: tea.KeyF2})
	d := m.dialog
	picker := d.branchPicker
	if picker == nil {
		t.Fatal("F2 did not open the branch picker")
	}
	m.Update(taskBranchesMsg{dialog: d, picker: picker, branches: git.Branches{
		Local: []string{"feature/release", "main"}, Remote: []string{"origin/feature/release"},
	}})
	m.Update(tea.PasteMsg{Content: "RELEASE"})
	m.dialogKey(tea.KeyPressMsg{Code: tea.KeyDown})
	m.dialogKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := d.fields[1].Value(); got != "refs/remotes/origin/feature/release" {
		t.Fatalf("selected base = %q", got)
	}
	if d.branchPicker != nil || !d.fields[1].Focused() {
		t.Fatal("selection did not return focus to the editable base field")
	}
	m.dialogKey(tea.KeyPressMsg{Code: tea.KeyF2})
	m.dialogKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if d.branchPicker != nil || m.dialog != d || d.fields[1].Value() != "refs/remotes/origin/feature/release" {
		t.Fatal("cancel did not preserve the base field")
	}
}
