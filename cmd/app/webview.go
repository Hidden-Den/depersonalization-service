package main

import (
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

// webview2DirName — папка рядом с .exe, куда кладётся распакованный
// WebView2 Fixed Version Runtime. Она нужна там, где пользователь не может
// установить WebView2 в систему (нет прав администратора, закрытый контур).
const webview2DirName = "webview2"

// webview2Exe — исполняемый файл, по которому распознаётся папка WebView2.
const webview2Exe = "msedgewebview2.exe"

// findFixedWebview2 ищет распакованный WebView2 Fixed Version Runtime в папке
// webview2 рядом с программой. Файлы рантайма могут лежать в самой папке или
// во вложенной папке, как они распаковываются из .cab
// (webview2\Microsoft.WebView2.FixedVersionRuntime.<версия>.x64\).
// Возвращает пустую строку, если рантайм не найден или папка программы
// неизвестна (тогда используется WebView2, установленный в системе, а не
// папка webview2 в текущем рабочем каталоге).
func findFixedWebview2(exeDir string) string {
	if exeDir == "" {
		return ""
	}
	root := filepath.Join(exeDir, webview2DirName)
	if isFile(filepath.Join(root, webview2Exe)) {
		return root
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if isFile(filepath.Join(dir, webview2Exe)) {
			return dir
		}
	}
	return ""
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// windowsOptions собирает настройки окна для Windows. Если рядом с программой
// лежит WebView2 Fixed Version Runtime, используется он; иначе — WebView2,
// установленный в системе. Скачивание WebView2 из интернета отключено
// build-тегом wv2runtime.error (см. Makefile).
func windowsOptions(exeDir string) *windows.Options {
	return &windows.Options{
		Theme:              windows.Light,
		WebviewBrowserPath: findFixedWebview2(exeDir),
		Messages:           webview2Messages(),
	}
}

// webview2Messages — тексты окон об ошибках WebView2 на русском языке.
func webview2Messages() *windows.Messages {
	m := windows.DefaultMessages()
	m.MissingRequirements = "Не хватает компонентов"
	m.Error = "Ошибка"
	m.Webview2NotInstalled = "Не найден WebView2 Runtime"
	m.ContactAdmin = "Для работы программы нужен Microsoft Edge WebView2 Runtime, но он не установлен в системе.\n\n" +
		"Положите распакованный WebView2 Fixed Version Runtime (x64) в папку «" + webview2DirName + "» рядом с программой " +
		"или попросите администратора установить WebView2 Runtime."
	m.InvalidFixedWebview2 = "Папка «" + webview2DirName + "» рядом с программой содержит WebView2 Runtime, " +
		"но его не удалось запустить. Нужна 64-битная (x64) версия не ниже 94."
	m.WebView2ProcessCrash = "Процесс WebView2 завершился с ошибкой. Перезапустите программу."
	return m
}
