package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// SelectFile opens a native system file selection dialog and returns the selected path.
func (a *DesktopApp) SelectFile() (string, error) {
	if a.ctx == nil {
		return "", errors.New("application context not initialized")
	}

	var filters []runtime.FileFilter
	if goruntime.GOOS != "darwin" {
		filters = []runtime.FileFilter{
			{
				DisplayName: "Все поддерживаемые форматы (*.xlsx, *.xlsb, *.ods, *.xods, *.xls, *.csv, *.docx, *.odt, *.txt, *.text, *.pdf)",
				Pattern:     "*.xlsx;*.xlsb;*.ods;*.xods;*.xls;*.csv;*.tsv;*.docx;*.odt;*.txt;*.text;*.pdf",
			},
			{
				DisplayName: "Таблицы Excel и ODS (*.xlsx, *.xlsb, *.ods, *.xods, *.xls, *.csv)",
				Pattern:     "*.xlsx;*.xlsb;*.ods;*.xods;*.xls;*.csv;*.tsv",
			},
			{
				DisplayName: "Текстовые документы (*.docx, *.odt, *.txt, *.text)",
				Pattern:     "*.docx;*.odt;*.txt;*.text",
			},
			{
				DisplayName: "Документы PDF (*.pdf)",
				Pattern:     "*.pdf",
			},
		}
	}

	selected, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Выберите файл для обезличивания",
		Filters: filters,
	})
	if err != nil {
		return "", fmt.Errorf("failed to open file dialog: %w", err)
	}
	return selected, nil
}

// parseSavePath extracts the directory and base filename from a path or filename string.
// If inputPath contains path separators (/ or \), it returns the directory and filename separately.
// Otherwise, it returns empty dir and inputPath as the filename.
func parseSavePath(inputPath string) (dir, file string) {
	trimmed := strings.TrimSpace(inputPath)
	if trimmed == "" {
		return "", ""
	}
	lastSlash := strings.LastIndex(trimmed, "/")
	lastBackslash := strings.LastIndex(trimmed, "\\")
	lastSep := lastSlash
	if lastBackslash > lastSep {
		lastSep = lastBackslash
	}
	if lastSep != -1 {
		dir := trimmed[:lastSep]
		if dir == "" || (lastSep == 2 && len(trimmed) > 1 && trimmed[1] == ':') {
			dir = trimmed[:lastSep+1]
		}
		return dir, trimmed[lastSep+1:]
	}
	return "", trimmed
}

// saveDialogDefaults splits defaultName for a save dialog. The folder is kept
// only if it exists: on Windows Wails refuses to show the dialog at all for a
// missing folder, so a path typed by hand into a new folder would make the
// «Обзор...» button do nothing. Without a folder the dialog opens at the last
// used location with the suggested file name.
func saveDialogDefaults(defaultName string) (dir, file string) {
	dir, file = parseSavePath(defaultName)
	if dir != "" {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			dir = ""
		}
	}
	return dir, file
}

// SaveFileDialog opens a native system file save dialog with defaultFilename
// and returns the user-selected destination path.
func (a *DesktopApp) SaveFileDialog(defaultName string) (string, error) {
	if a.ctx == nil {
		return "", errors.New("application context not initialized")
	}

	var filters []runtime.FileFilter
	if goruntime.GOOS != "darwin" {
		ext := strings.ToLower(filepath.Ext(defaultName))
		switch ext {
		case ".xlsx", ".xlsm", ".xlsb", ".xls":
			filters = []runtime.FileFilter{
				{DisplayName: "Таблица Excel (*.xlsx)", Pattern: "*.xlsx"},
			}
		case ".ods", ".xods":
			filters = []runtime.FileFilter{
				{DisplayName: "Таблица OpenDocument (*.ods)", Pattern: "*.ods"},
				{DisplayName: "Таблица Excel (*.xlsx)", Pattern: "*.xlsx"},
			}
		case ".docx":
			filters = []runtime.FileFilter{
				{DisplayName: "Документ Word (*.docx)", Pattern: "*.docx"},
			}
		case ".odt":
			filters = []runtime.FileFilter{
				{DisplayName: "Документ OpenDocument Text (*.odt)", Pattern: "*.odt"},
			}
		case ".txt", ".text":
			filters = []runtime.FileFilter{
				{DisplayName: "Текстовый документ (*.txt, *.text)", Pattern: "*.txt;*.text"},
			}
		case ".pdf":
			filters = []runtime.FileFilter{
				{DisplayName: "Документ PDF (*.pdf)", Pattern: "*.pdf"},
			}
		case ".csv", ".tsv":
			filters = []runtime.FileFilter{
				{DisplayName: "Таблица CSV (*.csv)", Pattern: "*.csv"},
			}
		default:
			filters = []runtime.FileFilter{
				{DisplayName: "Все файлы (*.*)", Pattern: "*.*"},
			}
		}
	}

	defaultDir, defaultFile := saveDialogDefaults(defaultName)

	selected, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Сохранить обработанный файл",
		DefaultDirectory: defaultDir,
		DefaultFilename:  defaultFile,
		Filters:          filters,
	})
	if err != nil {
		return "", fmt.Errorf("failed to open save dialog: %w", err)
	}
	return selected, nil
}

// SelectKeyFile opens a native system file selection dialog filtering for .depmap key files.
func (a *DesktopApp) SelectKeyFile() (string, error) {
	if a.ctx == nil {
		return "", errors.New("application context not initialized")
	}

	var filters []runtime.FileFilter
	if goruntime.GOOS != "darwin" {
		filters = []runtime.FileFilter{
			{
				DisplayName: "Файлы-ключи восстановления (*.depmap)",
				Pattern:     "*.depmap",
			},
		}
	}

	selected, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title:   "Выберите файл-ключ восстановления (.depmap)",
		Filters: filters,
	})
	if err != nil {
		return "", fmt.Errorf("failed to open file dialog: %w", err)
	}
	return selected, nil
}

// SaveKeyFileDialog opens a native system file save dialog for .depmap key files.
func (a *DesktopApp) SaveKeyFileDialog(defaultName string) (string, error) {
	if a.ctx == nil {
		return "", errors.New("application context not initialized")
	}

	var filters []runtime.FileFilter
	if goruntime.GOOS != "darwin" {
		filters = []runtime.FileFilter{
			{DisplayName: "Файл-ключ восстановления (*.depmap)", Pattern: "*.depmap"},
		}
	}

	defaultDir, defaultFile := saveDialogDefaults(defaultName)

	selected, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Сохранить ключ восстановления (.depmap)",
		DefaultDirectory: defaultDir,
		DefaultFilename:  defaultFile,
		Filters:          filters,
	})
	if err != nil {
		return "", fmt.Errorf("failed to open save dialog: %w", err)
	}
	return selected, nil
}

// SaveAuditFileDialog opens a native system file save dialog for exporting the audit log.
func (a *DesktopApp) SaveAuditFileDialog(defaultName string) (string, error) {
	if a.ctx == nil {
		return "", errors.New("application context not initialized")
	}

	if strings.TrimSpace(defaultName) == "" {
		defaultName = fmt.Sprintf("audit_%s.jsonl", time.Now().Format("2006-01-02"))
	}

	var filters []runtime.FileFilter
	if goruntime.GOOS != "darwin" {
		filters = []runtime.FileFilter{
			{DisplayName: "Журнал аудита (*.jsonl)", Pattern: "*.jsonl"},
			{DisplayName: "Все файлы (*.*)", Pattern: "*.*"},
		}
	}

	defaultDir, defaultFile := saveDialogDefaults(defaultName)

	selected, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Экспорт журнала аудита",
		DefaultDirectory: defaultDir,
		DefaultFilename:  defaultFile,
		Filters:          filters,
	})
	if err != nil {
		return "", fmt.Errorf("failed to open audit save dialog: %w", err)
	}
	return selected, nil
}

// SaveArchiveFileDialog opens a native system file save dialog for .zip archives.
func (a *DesktopApp) SaveArchiveFileDialog(defaultName string) (string, error) {
	if a.ctx == nil {
		return "", errors.New("application context not initialized")
	}

	var filters []runtime.FileFilter
	if goruntime.GOOS != "darwin" {
		filters = []runtime.FileFilter{
			{DisplayName: "ZIP-архив (*.zip)", Pattern: "*.zip"},
			{DisplayName: "Все файлы (*.*)", Pattern: "*.*"},
		}
	}

	defaultDir, defaultFile := saveDialogDefaults(defaultName)

	selected, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:            "Сохранить защищённый ZIP-архив",
		DefaultDirectory: defaultDir,
		DefaultFilename:  defaultFile,
		Filters:          filters,
	})
	if err != nil {
		return "", fmt.Errorf("failed to open archive save dialog: %w", err)
	}
	return selected, nil
}

func detectOS() string {
	switch goruntime.GOOS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		if data, err := os.ReadFile("/etc/altlinux-release"); err == nil && len(data) > 0 {
			return "Alt Linux"
		}
		if data, err := os.ReadFile("/etc/os-release"); err == nil {
			s := string(data)
			if strings.Contains(s, "ALT") || strings.Contains(s, "altlinux") {
				return "Alt Linux"
			}
			for _, line := range strings.Split(s, "\n") {
				if strings.HasPrefix(line, "PRETTY_NAME=") {
					val := strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), "\"")
					if val != "" {
						return val
					}
				}
			}
		}
		return "Linux"
	default:
		return goruntime.GOOS
	}
}
