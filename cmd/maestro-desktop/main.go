//go:build desktop

// Command maestro-desktop opens the Maestro web app in a native window.
package main

import (
	"log"
	"os"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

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
	var app *application.App
	var window *application.WebviewWindow
	confirmStop := func(next func()) {
		dialog := app.Dialog.Warning().AttachToWindow(window).
			SetTitle("Stop sharing Maestro?").
			SetMessage("Stopping this server will disconnect all remote clients and close its sessions.")
		dialog.AddButton("Keep hosting").SetAsCancel().SetAsDefault()
		dialog.AddButton("Stop server").OnClick(func() {
			stop()
			next()
		})
		dialog.Show()
	}
	shouldQuit := func() bool {
		if !screen.Shared() {
			return true
		}
		confirmStop(app.Quit)
		return false
	}
	app = application.New(application.Options{
		Name:       "Maestro",
		Icon:       icon,
		Assets:     application.AssetOptions{Handler: screen},
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		ShouldQuit: shouldQuit,
		OnShutdown: stop,
	})

	menu := app.NewMenu()
	if runtime.GOOS == "darwin" {
		menu.AddRole(application.AppMenu)
	}
	connection := menu.AddSubmenu("Connection")
	connection.Add("Return to launcher").SetAccelerator("CmdOrCtrl+Shift+L").OnClick(func(*application.Context) {
		show := func() { window.SetURL("/") }
		if screen.Shared() {
			confirmStop(show)
			return
		}
		stop()
		show()
	})
	if runtime.GOOS == "darwin" {
		menu.AddRole(application.EditMenu)
	}
	app.Menu.Set(menu)
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Maestro", Width: 1200, Height: 800, MinWidth: 420, MinHeight: 480,
		UseApplicationMenu: true,
		Linux:              application.LinuxWindow{Icon: icon},
	})
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if !shouldQuit() {
			event.Cancel()
		}
	})
	if err := app.Run(); err != nil {
		stop()
		log.Fatal(err)
	}
}
