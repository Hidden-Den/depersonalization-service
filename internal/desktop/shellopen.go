package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// openableExtensions lists the result formats the app writes. OpenResultFile
// launches only these, so the binding can never be used to run a program.
var openableExtensions = map[string]bool{
	".xlsx": true, ".xlsm": true, ".xlsb": true, ".xls": true,
	".ods": true, ".xods": true, ".csv": true, ".tsv": true,
	".docx": true, ".odt": true, ".txt": true, ".text": true,
	".pdf": true, ".zip": true,
}

// existingPath validates targetPath and returns it cleaned and absolute.
func existingPath(targetPath string) (string, os.FileInfo, error) {
	if strings.TrimSpace(targetPath) == "" {
		return "", nil, errors.New("path cannot be empty")
	}
	cleanPath := filepath.Clean(targetPath)
	if cleanPath == "." {
		return "", nil, errors.New("path cannot be empty")
	}
	if abs, err := filepath.Abs(cleanPath); err == nil {
		cleanPath = abs
	}
	info, err := os.Stat(cleanPath)
	if err != nil {
		return "", nil, fmt.Errorf("path not found: %w", err)
	}
	return cleanPath, info, nil
}

// OpenContainingFolder opens the folder containing targetPath in the OS file
// manager with the file selected.
func (a *DesktopApp) OpenContainingFolder(targetPath string) error {
	cleanPath, _, err := existingPath(targetPath)
	if err != nil {
		return err
	}
	return revealInFileManager(cleanPath)
}

// OpenResultFile opens a result file in the application associated with it.
func (a *DesktopApp) OpenResultFile(targetPath string) error {
	cleanPath, info, err := existingPath(targetPath)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("path is a directory")
	}
	if !openableExtensions[strings.ToLower(filepath.Ext(cleanPath))] {
		return fmt.Errorf("unsupported file type: %s", filepath.Ext(cleanPath))
	}
	return openWithDefaultApp(cleanPath)
}

// explorerSelectCmdLine builds the raw Explorer command line that selects path.
// Only the path is quoted: Explorer ignores a quoted "/select,..." argument.
func explorerSelectCmdLine(path string) string {
	return `explorer.exe /select,"` + path + `"`
}
