package main

import (
	"dep_service/internal/desktop"
	"dep_service/internal/domain"
)

// processFileTo processes a file the way the interface does, through ProcessFileWithOptions.
func processFileTo(app *desktop.DesktopApp, path, outPath, salt string, disabledCols []int, createKey bool, keyPassword, keyPath string, shuffleRows bool) (*domain.ProcessResult, error) {
	return processFileWithSheets(app, path, outPath, salt, disabledCols, nil, createKey, keyPassword, keyPath, shuffleRows)
}

// processFileWithSheets is processFileTo with per-sheet disabled columns.
func processFileWithSheets(app *desktop.DesktopApp, path, outPath, salt string, disabledCols []int, disabledBySheet map[string][]int, createKey bool, keyPassword, keyPath string, shuffleRows bool) (*domain.ProcessResult, error) {
	return app.ProcessFileWithOptions(domain.ProcessOptions{
		InputPath:       path,
		OutputPath:      outPath,
		Salt:            salt,
		DisabledCols:    disabledCols,
		DisabledBySheet: disabledBySheet,
		CreateKey:       createKey,
		KeyPassword:     keyPassword,
		KeyPath:         keyPath,
		ShuffleRows:     shuffleRows,
	})
}

// processFile processes a file with the default output path and no key.
func processFile(app *desktop.DesktopApp, path, salt string) (*domain.ProcessResult, error) {
	return processFileTo(app, path, "", salt, nil, false, "", "", false)
}
