package desktop

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// demoFileName — имя демо-файла, которое пользователь видит во время онбординг-тура.
const demoFileName = "Демо_база_клиентов.csv"

// demoClientsCSV — небольшая таблица с заведомо вымышленными персональными данными
// для онбординг-тура. Встроена в бинарник: тур работает без сети и без внешних файлов.
//
//go:embed demo/demo_clients.csv
var demoClientsCSV []byte

// demoState хранит временный каталог последнего демо-файла. Удаляется только он:
// путь приходит из самого Go, поэтому фронтенд не может попросить удалить чужой файл.
type demoState struct {
	mu  sync.Mutex
	dir string
}

var demo demoState

// PrepareDemoFile записывает встроенный демо-файл в новый временный каталог
// и возвращает абсолютный путь к нему. Каталог предыдущего вызова удаляется,
// поэтому на диске одновременно лежит не больше одной копии.
func (a *DesktopApp) PrepareDemoFile() (string, error) {
	demo.mu.Lock()
	defer demo.mu.Unlock()
	removeDemoDirLocked()

	dir, err := os.MkdirTemp("", "dep-demo-*")
	if err != nil {
		return "", fmt.Errorf("не удалось создать временный каталог для демо-файла: %w", err)
	}
	path := filepath.Join(dir, demoFileName)
	if err := os.WriteFile(path, demoClientsCSV, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("не удалось записать демо-файл: %w", err)
	}
	demo.dir = dir
	return path, nil
}

// CleanupDemoFile удаляет временный каталог демо-файла, созданный PrepareDemoFile.
// Вызывается фронтендом при завершении или пропуске тура; повторный вызов безопасен.
func (a *DesktopApp) CleanupDemoFile() error {
	demo.mu.Lock()
	defer demo.mu.Unlock()
	return removeDemoDirLocked()
}

func removeDemoDirLocked() error {
	if demo.dir == "" {
		return nil
	}
	err := os.RemoveAll(demo.dir)
	demo.dir = ""
	if err != nil {
		return fmt.Errorf("не удалось удалить временный демо-файл: %w", err)
	}
	return nil
}
