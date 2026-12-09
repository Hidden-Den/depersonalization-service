package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplorerSelectCmdLine(t *testing.T) {
	got := explorerSelectCmdLine(`C:\Users\Иван Петров\Documents\отчёт (копия).xlsx`)
	want := `explorer.exe /select,"C:\Users\Иван Петров\Documents\отчёт (копия).xlsx"`
	if got != want {
		t.Fatalf("cmdline = %q, want %q", got, want)
	}
}

func TestOpenResultFile_Rejects(t *testing.T) {
	app := &DesktopApp{}
	dir := t.TempDir()

	exe := filepath.Join(dir, "evil.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	noExt := filepath.Join(dir, "script")
	if err := os.WriteFile(noExt, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "folder.xlsx")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}

	for name, path := range map[string]string{
		"empty":      "",
		"missing":    filepath.Join(dir, "missing.xlsx"),
		"executable": exe,
		"no ext":     noExt,
		"directory":  folder,
	} {
		if err := app.OpenResultFile(path); err == nil {
			t.Errorf("%s: expected error for %q", name, path)
		}
	}
}

func TestOpenContainingFolder_Missing(t *testing.T) {
	app := &DesktopApp{}
	if err := app.OpenContainingFolder(filepath.Join(t.TempDir(), "missing.xlsx")); err == nil {
		t.Error("expected error for a missing file")
	}
}
