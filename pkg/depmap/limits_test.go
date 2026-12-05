package depmap

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSaveFile_AtomicAndPermissions(t *testing.T) {
	tmpDir := t.TempDir()
	keyPath := filepath.Join(tmpDir, "test.depmap")

	dm := New("sample.csv")
	dm.Put("[FIO_0001]", "Иванов Иван")
	if err := dm.SaveFile(keyPath, "StrongPass123!"); err != nil {
		t.Fatalf("SaveFile failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		st, err := os.Stat(keyPath)
		if err != nil {
			t.Fatalf("stat keyPath: %v", err)
		}
		if st.Mode().Perm() != 0600 {
			t.Fatalf("expected 0600 permissions on .depmap, got %04o", st.Mode().Perm())
		}
	}

	beforeBytes, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read keyPath: %v", err)
	}

	// Post-temp-file failure (rename fails after temp file creation/write/sync/close)
	// must leave existing file intact and leave no .depmap-*.tmp files.
	origRename := renameFile
	renameFile = func(_, _ string) error {
		return errors.New("simulated rename failure")
	}
	err = dm.SaveFile(keyPath, "StrongPass123!")
	renameFile = origRename
	if err == nil || !strings.Contains(err.Error(), "simulated rename failure") {
		t.Fatalf("expected simulated rename failure, got %v", err)
	}
	afterBytes, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read keyPath after failed save: %v", err)
	}
	if string(afterBytes) != string(beforeBytes) {
		t.Fatalf("existing keyPath was modified on failed save")
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".depmap-") {
			t.Fatalf("leftover temp file found: %s", e.Name())
		}
	}
}

func TestLoadFile_DecompressedSizeLimit(t *testing.T) {
	tmpDir := t.TempDir()
	keyPath := filepath.Join(tmpDir, "large.depmap")

	dm := New("large.csv")
	for i := 0; i < 20; i++ {
		dm.Put(strings.Repeat("T", 10)+string(rune('A'+i)), strings.Repeat("V", 50))
	}
	if err := dm.SaveFile(keyPath, "StrongPass123!"); err != nil {
		t.Fatalf("SaveFile failed: %v", err)
	}

	origLimit := maxDecompressedSize
	maxDecompressedSize = 128
	defer func() { maxDecompressedSize = origLimit }()

	if _, err := LoadFile(keyPath, "StrongPass123!"); err == nil || !strings.Contains(err.Error(), "depmap payload exceeds maximum decompressed size") {
		t.Fatalf("expected size-limit error from LoadFile, got %v", err)
	}
}
