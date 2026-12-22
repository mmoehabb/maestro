//go:build desktop && !linux

package main

import (
	"log"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/mmoehabb/maestro/internal/launcher"
)

func run(screen *launcher.Launcher, icon []byte, stop func()) {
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

	returnToLauncher := func(application.Window) {
		show := func() { window.SetURL("/") }
		if screen.Shared() {
			confirmStop(show)
			return
		}
		stop()
		show()
	}
	if runtime.GOOS == "darwin" {
		menu := app.NewMenu()
		menu.AddRole(application.AppMenu)
		menu.AddRole(application.EditMenu)
		app.Menu.Set(menu)
	}
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Maestro", Width: 1200, Height: 800, MinWidth: 420, MinHeight: 480,
		KeyBindings: map[string]func(application.Window){"CmdOrCtrl+Shift+L": returnToLauncher},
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
