//go:build windows

package desktop

import (
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// revealInFileManager opens Explorer with path selected.
//
// Explorer parses its command line itself and does not understand the quoting
// Go applies to an argument with spaces ("/select,C:\a b\f.xlsx"): it ignores
// the switch and opens the default Documents folder. The command line is
// therefore written by hand with only the path quoted; a Windows path cannot
// contain a double quote.
func revealInFileManager(path string) error {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: explorerSelectCmdLine(filepath.FromSlash(path)),
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// openWithDefaultApp opens path in the application registered for its type.
func openWithDefaultApp(path string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(filepath.FromSlash(path))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(filepath.FromSlash(path)))
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, dir, windows.SW_SHOWNORMAL)
}
