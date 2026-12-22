// Command hiby-sync is a small desktop app that copies a Pinchflat-managed
// YouTube Music playlist onto a HiBy R1 (or any USB music player).
package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"hiby-sync/internal/app"
)

// version is set at build time with -ldflags "-X main.version=..."
var version = "dev"

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	svc, loadErr := app.New("")
	if svc == nil {
		log.Fatal(loadErr)
	}
	gui := newGUI(svc, loadErr)

	err := wails.Run(&options.App{
		Title:     "Music Sync",
		Width:     760,
		Height:    680,
		MinWidth:  560,
		MinHeight: 520,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 250, G: 247, B: 255, A: 255},
		OnStartup:        gui.startup,
		OnBeforeClose:    gui.beforeClose,
		Bind:             []any{gui},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "hiby-sync-3f9e1c2a",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				if gui.ctx != nil {
					showWindow(gui)
				}
			},
		},
		Windows: &windows.Options{
			Theme: windows.SystemDefault,
		},
		Linux: &linux.Options{
			ProgramName: "hiby-sync",
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
