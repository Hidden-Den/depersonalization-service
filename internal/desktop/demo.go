package desktop

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

// demoFileName — имя демо-файла, которое пользователь видит во время онбординг-тура.
const demoFileName = "Демо_база_клиентов.csv"

// demoClientsCSV — небольшая таблица с заведомо вымышленными персональными данными
// для онбординг-тура. Встроена в бинарник: тур работает без сети и без внешних файлов.
//
//go:embed demo/demo_clients.csv
var demoClientsCSV []byte

// PrepareDemoFile записывает встроенный демо-файл в новый временный каталог
// и возвращает абсолютный путь к нему. Каждый вызов создаёт свежую копию,
// поэтому изменения прошлого прохождения тура не влияют на следующее.
func (a *DesktopApp) PrepareDemoFile() (string, error) {
	dir, err := os.MkdirTemp("", "dep-demo-*")
	if err != nil {
		return "", fmt.Errorf("не удалось создать временный каталог для демо-файла: %w", err)
	}
	path := filepath.Join(dir, demoFileName)
	if err := os.WriteFile(path, demoClientsCSV, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("не удалось записать демо-файл: %w", err)
	}
	return path, nil
}
