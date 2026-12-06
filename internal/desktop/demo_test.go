package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareDemoFile(t *testing.T) {
	app := New(nil, nil, nil, nil, nil)

	path, err := app.PrepareDemoFile()
	if err != nil {
		t.Fatalf("PrepareDemoFile: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(path)) })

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

	second, err := app.PrepareDemoFile()
	if err != nil {
		t.Fatalf("second PrepareDemoFile: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(second)) })
	if second == path {
		t.Error("each call must create a fresh copy")
	}

	info, err := app.InspectFile(path)
	if err != nil {
		t.Fatalf("InspectFile(demo): %v", err)
	}
	if len(info.Entities) < 4 {
		t.Errorf("demo file must expose at least 4 PD categories, got %d", len(info.Entities))
	}
	if info.FileType != "table" {
		t.Errorf("demo file type = %q, want table", info.FileType)
	}
}
