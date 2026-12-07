package main

import (
	_ "embed"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"

	"dep_service/frontend"
	"dep_service/internal/desktop"
	"dep_service/internal/service/inspector"
	"dep_service/internal/service/keymanager"
	"dep_service/internal/service/preview"
	"dep_service/internal/service/processor"
	"dep_service/internal/service/restorer"
	"dep_service/pkg/workload"
)

//go:embed icon.png
var appIcon []byte

func main() {
	workload.ApplyMemoryLimit()

	insp := inspector.New()
	prev := preview.New()
	km := keymanager.New()
	proc := processor.New(km, insp)
	rest := restorer.New(km)
	app := desktop.New(insp, prev, proc, rest, km)

	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	winOpts := windowsOptions(exeDir)

	err := wails.Run(&options.App{
		Title:  "Деперсонализация ПД",
		Width:  1200,
		Height: 850,
		AssetServer: &assetserver.Options{
			Assets: frontend.Assets,
		},
		OnStartup:  app.Startup,
		OnShutdown: app.Shutdown,
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop: true,
		},
		Mac: &mac.Options{
			Appearance: mac.NSAppearanceNameAqua,
			About: &mac.AboutInfo{
				Title:   "Деперсонализация ПД",
				Message: "Автономное приложение для деперсонализации и обратного восстановления ПДн",
				Icon:    appIcon,
			},
		},
		Windows: winOpts,
		Linux: &linux.Options{
			Icon: appIcon,
		},
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		// Об отсутствии WebView2 Wails уже сообщил своим окном — второе не нужно.
		if err.Error() != winOpts.Messages.Webview2NotInstalled {
			showFatalError("Не удалось запустить программу:\n\n" + err.Error())
		}
		log.Fatalf("Ошибка запуска Wails приложения: %v", err)
	}
}
