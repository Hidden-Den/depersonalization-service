//go:build windows

package desktop

import (
	"os/exec"
	"path/filepath"
	goruntime "runtime"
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
//
// The handler may be a shell extension, so Microsoft asks for COM to be
// initialized on the calling thread first. Wails runs bindings on arbitrary
// goroutines, hence the locked OS thread.
func openWithDefaultApp(path string) error {
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err {
	case nil, syscall.Errno(windows.S_FALSE):
		// S_FALSE: COM was already initialized here; the call still has to be balanced.
		defer windows.CoUninitialize()
	case syscall.Errno(windows.RPC_E_CHANGED_MODE):
		// The thread already has another apartment; ShellExecute works in it.
	default:
		return err
	}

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
