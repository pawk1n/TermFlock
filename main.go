// TermFlock — SSH-терминал для Windows.
package main

import (
	"embed"
	"io/fs"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// Корень встроенного frontend-бандла: index.html в корне FS.
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatal(err)
	}

	profiles := &Library{}
	options := application.Options{
		Name:        "TermFlock",
		Description: "TermFlock — SSH-терминал",
		Services: []application.Service{
			application.NewService(profiles),
		},
		Assets: application.AssetOptions{
			Handler:        application.BundledAssetFileServer(dist),
			DisableLogging: true,
		},
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	}
	title := "TermFlock"
	if portable {
		if err := configurePortable(&options); err != nil {
			log.Fatal(err)
		}
		title += " Portable"
	}
	app := application.New(options)
	app.HandleStream("terminal", profiles.handleTerminal)
	app.HandleStream("saveProfile", profiles.saveProfile)

	// Единственное окно TermFlock.
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            title,
		Width:            1240,
		Height:           800,
		MinWidth:         640,
		MinHeight:        480,
		BackgroundColour: application.NewRGB(11, 16, 21),
		URL:              "/",
	})

	// Закрытие окна (крестик, Alt+F4, Close) при живых передачах SFTP
	// требует согласия: хук WindowClosing считает передачи всех вкладок
	// (guard.go) и отменяет закрытие, пока пользователь не подтвердит выход.
	// Пока приложение завершается само, вопрос не задаётся.
	appGuard = newExitGuard(confirmExit(window), func() bool { return app.Context().Err() != nil })
	window.RegisterHook(events.Common.WindowClosing, appGuard.windowClosing)

	// Run блокируется до закрытия окна; после — освобождение ресурсов приложения.
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
