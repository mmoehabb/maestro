package launcher

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"

	"github.com/mmoehabb/maestro/internal/web"
)

func (l *Launcher) settingsFile() string {
	return filepath.Join(l.paths.DataDir, "desktop.json")
}

func (l *Launcher) loadSettings() settings {
	var p settings
	body, err := os.ReadFile(l.settingsFile())
	if err != nil || json.Unmarshal(body, &p) != nil || web.ValidatePort(p.Port) != nil {
		return settings{Mode: "connect", URL: "http://127.0.0.1:3484", Host: "127.0.0.1", Port: "3484"}
	}
	return p
}

// Each desktop instance has its own cached preferences. Serialize read-modify-write
// across instances and publish a complete file for readers opening the launcher.
func (l *Launcher) updateSettings(edit func(*settings)) bool {
	if os.MkdirAll(l.paths.DataDir, 0o700) != nil {
		return false
	}
	lock := flock.New(l.settingsFile() + ".lock")
	if lock.Lock() != nil {
		return false
	}
	defer lock.Close()

	p := l.loadSettings()
	edit(&p)
	file, err := os.CreateTemp(l.paths.DataDir, ".desktop-*.json")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(p)
	if file.Close() != nil || err != nil || os.Rename(file.Name(), l.settingsFile()) != nil {
		return false
	}
	l.prefs = p
	return true
}
