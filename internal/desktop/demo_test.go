package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareDemoFile(t *testing.T) {
	app := New(nil, nil, nil, nil, nil)
	t.Cleanup(func() { _ = app.CleanupDemoFile() })

	path, err := app.PrepareDemoFile()
	if err != nil {
		t.Fatalf("PrepareDemoFile: %v", err)
	}
	if !filepath.IsAbs(path) {
		t.Errorf("path %q is not absolute", path)
	}
	if got := filepath.Base(path); got != demoFileName {
		t.Errorf("file name = %q, want %q", got, demoFileName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read demo file: %v", err)
	}
	if !bytes.Equal(data, demoClientsCSV) {
		t.Error("demo file content differs from embedded CSV")
	}

	info, err := app.InspectFile(path)
	if err != nil {
		t.Fatalf("InspectFile(demo): %v", err)
	}
	if info.FileType != "table" {
		t.Errorf("demo file type = %q, want table", info.FileType)
	}
	// Тур показывает все основные категории: считаем различные типы, а не столбцы.
	types := map[string]bool{}
	for _, e := range info.Entities {
		types[string(e.Type)] = true
	}
	for _, want := range []string{"FIO", "PHONE", "EMAIL", "PASSPORT", "SNILS", "INN", "ADDRESS"} {
		if !types[want] {
			t.Errorf("demo file must expose PD category %s, got %v", want, types)
		}
	}

	// Повторная подготовка удаляет каталог прошлой копии.
	second, err := app.PrepareDemoFile()
	if err != nil {
		t.Fatalf("second PrepareDemoFile: %v", err)
	}
	if second == path {
		t.Error("each call must create a fresh copy")
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("previous demo dir must be removed, stat err = %v", err)
	}

	// Очистка удаляет текущий каталог; повторный вызов безопасен.
	if err := app.CleanupDemoFile(); err != nil {
		t.Fatalf("CleanupDemoFile: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(second)); !os.IsNotExist(err) {
		t.Errorf("demo dir must be removed after cleanup, stat err = %v", err)
	}
	if err := app.CleanupDemoFile(); err != nil {
		t.Errorf("second CleanupDemoFile: %v", err)
	}
}
