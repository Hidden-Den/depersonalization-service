package depmap

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type failingCipherProvider struct{}

func (failingCipherProvider) Name() string { return "failing" }

func (failingCipherProvider) Encrypt(_ []byte, _ string) ([]byte, []byte, []byte, error) {
	return nil, nil, nil, errors.New("simulated encrypt failure")
}

func (failingCipherProvider) Decrypt(_, _, _ []byte, _ string) ([]byte, error) {
	return nil, errors.New("simulated decrypt failure")
}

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

	// Failed save must leave existing file intact and leave no .depmap-*.tmp files
	if err := dm.SaveFileWithProvider(keyPath, "StrongPass123!", failingCipherProvider{}); err == nil {
		t.Fatalf("expected SaveFileWithProvider to fail")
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

	if _, err := LoadFile(keyPath, "StrongPass123!"); err == nil {
		t.Fatalf("expected LoadFile to reject payload exceeding maxDecompressedSize")
	}
}
