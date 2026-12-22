//go:build desktop

// Command maestro-desktop opens the Maestro web app in a native window.
package main

import (
	"log"
	"os"

	"github.com/mmoehabb/maestro/internal/config"
	"github.com/mmoehabb/maestro/internal/git"
	"github.com/mmoehabb/maestro/internal/launcher"
	"github.com/mmoehabb/maestro/internal/web"
)

func main() {
	if handled, code := git.RunAskpass(os.Args[1:], os.Stdout); handled {
		os.Exit(code)
	}

	screen := launcher.New(config.DefaultPaths())
	icon := web.AppIcon()
	stop := func() {
		if err := screen.Reset(); err != nil {
			log.Printf("stop Maestro server: %v", err)
		}
	}
	run(screen, icon, stop)
}
