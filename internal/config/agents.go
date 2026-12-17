package config

import (
	_ "embed"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

//go:embed agents.toml
var defaultAgentCatalog string

func DefaultAgentCatalog() string { return defaultAgentCatalog }

// AgentsFile is the optional global catalog next to the global config file.
func (p Paths) AgentsFile() string {
	if p.ConfigFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p.ConfigFile), "agents.toml")
}

func loadAgentCatalog(values map[string]any, path string) (map[string]any, error) {
	var shipped map[string]any
	if err := toml.Unmarshal([]byte(defaultAgentCatalog), &shipped); err != nil {
		return nil, fmt.Errorf("shipped agent catalog: %w", err)
	}
	presets, _ := shipped["agents"].(map[string]any)
	values["default_agent"] = shipped["default_agent"]
	if path != "" {
		b, err := os.ReadFile(path)
		if err == nil {
			var catalog map[string]any
			if err := toml.Unmarshal(b, &catalog); err != nil {
				return nil, fmt.Errorf("agent catalog %s: %w", path, err)
			}
			for key := range catalog {
				if key != "agents" && key != "default_agent" {
					return nil, fmt.Errorf("agent catalog %s: unknown setting %q", path, key)
				}
			}
			if v, ok := catalog["default_agent"]; ok {
				values["default_agent"] = v
			}
			values["agents"] = catalog["agents"]
			if values["agents"] == nil {
				values["agents"] = map[string]any{}
			}
			return presets, nil
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read agent catalog %s: %w", path, err)
		}
	}

	// Resolve all inheritance after applying overlays, so changing a preset
	// also changes the fields that were never explicitly overridden.
	active := make(map[string]any, len(presets))
	for name := range presets {
		active[name] = map[string]any{"preset": name}
	}
	values["agents"] = active
	return presets, nil
}

func resolveAgentPresets(values, presets map[string]any) error {
	agents, _ := values["agents"].(map[string]any)
	for name, raw := range agents {
		fields, _ := raw.(map[string]any)
		preset, _ := fields["preset"].(string)
		if preset == "" {
			continue
		}
		base, ok := presets[preset].(map[string]any)
		if !ok {
			return fmt.Errorf("agent %q: unknown preset %q", name, preset)
		}
		resolved := maps.Clone(base)
		maps.Copy(resolved, fields)
		agents[name] = resolved
	}
	return nil
}

func normalizeAgentCommands(values map[string]any) {
	agents, _ := values["agents"].(map[string]any)
	for _, raw := range agents {
		fields, _ := raw.(map[string]any)
		if command, ok := fields["cmd"].(string); ok {
			fields["cmd"] = []string{command}
		}
	}
}
