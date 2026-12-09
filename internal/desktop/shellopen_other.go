//go:build !windows

package desktop

import (
	"os/exec"
	"path/filepath"
	goruntime "runtime"
)

func startDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// revealInFileManager opens the file manager at path's folder, with the file
// selected where the platform supports it.
func revealInFileManager(path string) error {
	if goruntime.GOOS == "darwin" {
		return startDetached("open", "-R", path)
	}
	return startDetached("xdg-open", filepath.Dir(path))
}

// openWithDefaultApp opens path in the application registered for its type.
func openWithDefaultApp(path string) error {
	if goruntime.GOOS == "darwin" {
		return startDetached("open", path)
	}
	return startDetached("xdg-open", path)
}
