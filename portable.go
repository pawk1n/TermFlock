package main

import (
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Настройки процесса задаются до запуска WebView2 и открытия библиотеки.
// Недоступность Data не должна переключать Portable на обычную базу.
func configurePortable(options *application.Options) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	data := filepath.Join(filepath.Dir(exe), "Data")
	webview := filepath.Join(data, "WebView2")
	if err := os.MkdirAll(webview, 0700); err != nil {
		return err
	}
	if err := os.Setenv("APPDATA", data); err != nil {
		return err
	}
	if err := os.Setenv("WEBVIEW2_USER_DATA_FOLDER", webview); err != nil {
		return err
	}
	options.Windows.WebviewUserDataPath = webview
	return nil
}
