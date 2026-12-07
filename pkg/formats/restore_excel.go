package formats

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/depmap"
	"dep_service/pkg/workload"
)

// RestoreExcel reads XLSX from inputPath, replaces cells matching dm.Mapping with original values across all sheets,
// streams the restored workbook to outputPath using StreamWriter for minimal memory footprint,
// and invokes onProgress if non-nil.
// Returns total number of restored cells.
func RestoreExcel(ctx context.Context, inputPath, outputPath string, dm *depmap.DepMap, onProgress func(pct int, proc, total int)) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	default:
	}

	if dm == nil {
		return 0, errors.New("depmap cannot be nil")
	}
	if strings.TrimSpace(inputPath) == "" {
		return 0, errors.New("input path cannot be empty")
	}
	if strings.TrimSpace(outputPath) == "" {
		return 0, errors.New("output path cannot be empty")
	}

	switch strings.ToLower(filepath.Ext(outputPath)) {
	case ".xlsx", ".xlsm", ".xltx", ".xltm", ".xlam":
	default:
		return 0, fmt.Errorf("failed to save restored excel file to %s: %w", outputPath, excelize.ErrWorkbookFileFormat)
	}

	xl, err := OpenXLSX(inputPath)
	if err != nil {
		return 0, fmt.Errorf("failed to open excel file: %w", err)
	}
	defer xl.Close()

	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	default:
	}

	sheetList := xl.GetSheetList()
	if len(sheetList) == 0 {
		return 0, nil
	}

	// Calculate total rows across all sheets for progress tracking
	totalRows := 0
	for _, sheet := range sheetList {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		default:
		}
		counted := false
		dim, err := xl.GetSheetDimension(sheet)
		if err == nil && strings.Contains(dim, ":") {
			parts := strings.Split(dim, ":")
			if len(parts) >= 2 {
				lastCell := parts[len(parts)-1]
				_, r, err := excelize.SplitCellName(lastCell)
				if err == nil && r > 1 {
					totalRows += r
					counted = true
				}
			}
		}
		if !counted {
			rIter, err := xl.Rows(sheet)
			if err == nil {
				sheetRows := 0
				for rIter.Next() {
					select {
					case <-ctx.Done():
						_ = rIter.Close()
						return 0, ctx.Err()
					default:
					}
					sheetRows++
				}
				_ = rIter.Close()
				totalRows += sheetRows
			}
		}
	}

	restoredCount := 0
	procRows := 0
	lastReportedPct := -1

	reportProgress := func(force bool) {
		if onProgress == nil {
			return
		}
		total := totalRows
		if procRows > total {
			total = procRows
		}
		pct := 0
		if total > 0 {
			pct = (procRows * 100) / total
			if pct > 99 {
				pct = 99
			}
		}
		if force || procRows%50 == 0 || pct != lastReportedPct {
			lastReportedPct = pct
			onProgress(pct, procRows, total)
		}
	}

	// Initial progress report (0%)
	reportProgress(true)

	dir := filepath.Dir(outputPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, fmt.Errorf("failed to create output directory %s: %w", dir, err)
	}
	// The result replaces outputPath only when it is complete.
	tmp, err := os.CreateTemp(dir, ".restore-*.tmp")
	if err != nil {
		return 0, fmt.Errorf("failed to create output file: %w", err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	outFile := excelize.NewFile()
	defer outFile.Close()
	outFile.Path = outputPath // selects the content type by extension
	out := newXLSXZip(tmp)
	half := (workload.Workers() + 1) / 2

	for sheetIdx, sheetName := range sheetList {
		if err := ctx.Err(); err != nil {
			return restoredCount, err
		}
		if err := addOutputSheet(outFile, sheetIdx, sheetName); err != nil {
			return restoredCount, err
		}
		sheet, err := xl.sheet(sheetName)
		if err != nil {
			return restoredCount, fmt.Errorf("failed to read rows from sheet %s: %w", sheetName, err)
		}
		// Preserve merged cells from input file
		mergeRefs, err := xl.MergeRefs(sheetName)
		if err != nil {
			return restoredCount, fmt.Errorf("failed to read merged cells of sheet %s: %w", sheetName, err)
		}

		sheet.SetWorkers(half)
		err = out.writeSheet(sheetPath(outFile, sheetName), half, mergeRefs, func(add func(int, []string) error) error {
			rowNum := 0
			for row := range sheet.RowsPrepared(nil, nil) {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				rowNum++
				procRows++
				for i, val := range row {
					if val == "" {
						continue
					}
					if restored, ok := RestoreCellString(val, dm); ok {
						row[i] = restored
						restoredCount++
					}
				}
				if err := add(rowNum, row); err != nil {
					return err
				}
				reportProgress(false)
			}
			return sheet.Err()
		})
		if err != nil {
			return restoredCount, fmt.Errorf("failed to restore sheet %s: %w", sheetName, err)
		}
	}

	// Final progress callback reaching 100%
	if onProgress != nil {
		total := totalRows
		if procRows > total {
			total = procRows
		}
		onProgress(100, total, total)
	}

	select {
	case <-ctx.Done():
		return restoredCount, ctx.Err()
	default:
	}

	outFile.SetActiveSheet(0)

	if err := out.finish(outFile); err != nil {
		return restoredCount, fmt.Errorf("failed to save restored excel file to %s: %w", outputPath, err)
	}
	if err := tmp.Close(); err != nil {
		return restoredCount, fmt.Errorf("failed to save restored excel file to %s: %w", outputPath, err)
	}
	// outputPath may be the source itself, which Windows does not replace while it is open.
	_ = xl.Close()
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return restoredCount, fmt.Errorf("failed to save restored excel file to %s: %w", outputPath, err)
	}
	if err := os.Rename(tmp.Name(), outputPath); err != nil {
		return restoredCount, fmt.Errorf("failed to save restored excel file to %s: %w", outputPath, err)
	}

	return restoredCount, nil
}
