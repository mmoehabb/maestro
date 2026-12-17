package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestLayers(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{ConfigFile: filepath.Join(dir, "global.toml"), DataDir: dir}
	if err := os.WriteFile(paths.ConfigFile, []byte("default_agent = 'custom'\neditor = 'nvim'\n[agents.custom]\ncmd = 'custom-agent'\nnew = ['{{.Prompt}}']\n[agents.codex]\ncmd = 'global-codex'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".maestro.toml"), []byte("[agents.codex]\ncmd = 'local-codex'\n[worktree]\ncopy = []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(paths, dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultAgent != "custom" || c.Editor != "nvim" || c.Agents["codex"].Executable() != "local-codex" || len(c.Agents["codex"].Resume) != 3 {
		t.Fatalf("bad merge: %+v", c)
	}
	if len(c.Worktree.Copy) != 0 || c.Worktree.Root != filepath.Join(dir, "worktrees") {
		t.Fatalf("bad worktree defaults: %+v", c.Worktree)
	}
}

func TestExternalAgentCatalog(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{ConfigFile: filepath.Join(dir, "global.toml"), DataDir: dir}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(paths.AgentsFile(), `
default_agent = "work"
[agents.work]
preset = "codex"
cmd = ["catalog-codex", "--catalog"]
[agents.personal]
preset = "codex"
`)
	c, err := Load(paths, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Agents) != 2 || c.DefaultAgent != "work" || !reflect.DeepEqual(c.Agents["work"].Cmd, []string{"catalog-codex", "--catalog"}) || c.Agents["personal"].Executable() != "codex" {
		t.Fatalf("unexpected replacement catalog: %+v", c.Agents)
	}
	write(paths.ConfigFile, `
[agents.work]
cmd = ["global-codex", "--global"]
input_hints = []
[agents.wrapper]
preset = "aider"
manual_prompt = false
`)
	c, err = Load(paths, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Agents["work"].Cmd; !reflect.DeepEqual(got, []string{"global-codex", "--global"}) {
		t.Fatalf("global command = %q", got)
	}
	write(filepath.Join(dir, ".maestro.toml"), `
default_agent = "work"
[agents.work]
cmd = "local-codex"
[agents.local]
cmd = ["local-agent", "two words", ""]
`)
	c, err = Load(paths, dir)
	if err != nil {
		t.Fatal(err)
	}
	work, wrapper, local := c.Agents["work"], c.Agents["wrapper"], c.Agents["local"]
	if len(c.Agents) != 4 || work.Preset != "codex" || !reflect.DeepEqual(work.Cmd, []string{"local-codex"}) || len(work.Resume) != 3 ||
		work.InputHints == nil || len(work.InputHints) != 0 || wrapper.ManualPrompt || !wrapper.GenerateSessionID ||
		local.Preset != "" || !reflect.DeepEqual(local.Cmd, []string{"local-agent", "two words", ""}) {
		t.Fatalf("unexpected layered catalog: %+v", c.Agents)
	}
}

func TestEffectiveAgentCommandRoundTrip(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{ConfigFile: filepath.Join(dir, "config.toml"), DataDir: dir}
	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(paths.ConfigFile, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write([]byte("[agents.custom]\ncmd = ['opencode', 'mini']"))
	cfg, err := Load(paths, "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := toml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(data)
	reloaded, err := Load(paths, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Agents["custom"].Cmd; !reflect.DeepEqual(got, []string{"opencode", "mini"}) {
		t.Fatalf("reloaded cmd = %q", got)
	}
}

func TestInvalidAgentCommands(t *testing.T) {
	for _, command := range []string{"[]", "[' ']", "42", "['opencode', 42]", "{ executable = 'opencode' }"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			paths := Paths{ConfigFile: filepath.Join(dir, "config.toml"), DataDir: dir}
			if err := os.WriteFile(paths.ConfigFile, []byte("[agents.custom]\ncmd = "+command), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(paths, ""); err == nil {
				t.Fatalf("accepted cmd = %s", command)
			}
		})
	}
}

func TestExportedAgentCatalogMatchesDefaults(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{ConfigFile: filepath.Join(dir, "config.toml"), DataDir: dir}
	builtin, err := Load(paths, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.AgentsFile(), []byte(DefaultAgentCatalog()), 0o600); err != nil {
		t.Fatal(err)
	}
	external, err := Load(paths, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(builtin.Agents) != 20 || !reflect.DeepEqual(builtin, external) {
		t.Fatalf("exported catalog differs from defaults: %+v", external.Agents)
	}
}

func TestInvalidExternalAgentCatalog(t *testing.T) {
	for _, tc := range []struct{ name, data, want string }{
		{"syntax", "[agents.", "agents.toml"},
		{"root setting", "editor = 'vim'", "unknown setting"},
		{"missing default", "[agents.other]\ncmd = 'other'", `default_agent "codex" is not configured`},
		{"unknown preset", "[agents.codex]\npreset = 'missing'", `unknown preset "missing"`},
		{"unknown field", "[agents.codex]\ncmd = 'codex'\nunknown = true", "strict mode"},
		{"invalid template", "[agents.codex]\npreset = 'codex'\nnew = ['{{']", "template:"},
		{"conflicting session settings", "[agents.codex]\npreset = 'cursor-agent'\ngenerate_session_id = true", "cannot be combined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			paths := Paths{ConfigFile: filepath.Join(dir, "config.toml"), DataDir: dir}
			if err := os.WriteFile(paths.AgentsFile(), []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(paths, ""); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, data := range []string{
		"default_agent = 'missing'", "prefix_fallback = 'ctrl+m'", "prefix_fallback = 'ctrl+j'", "prefix = 'enter'", "icons = 'typo'", "unknown = true",
		"[activity]\nidle_after = '0s'", "[worktree]\ncopy = ['../secret']", "[worktree]\ncopy = ['.git/config']",
		"[agents.codex]\nnew = ['{{']", "[git]\ncleanup = 'force'", "[worktree]\nroot = 'relative'",
		"[agents.custom]\ncmd = 'custom'\nsession_create = ['create']",
		"[agents.claude]\nsession_create = ['create']",
		"[agents.cursor-agent]\nsession_file = 'session-id'",
	} {
		t.Run(data, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(Paths{path, dir}, ""); err == nil {
				t.Fatal("expected invalid config")
			}
		})
	}
}

func TestMissingConfigUsesDefaults(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(Paths{filepath.Join(dir, "missing"), dir}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultAgent != "codex" || c.Activity.IdleAfter != "2s" || c.Worktree.BranchPrefix != "" {
		t.Fatalf("bad defaults: %+v", c)
	}
}
