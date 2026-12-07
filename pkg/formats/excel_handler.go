package formats

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// maxBufferedFreeTextRows caps in-memory row buffering for single-pass PersonIndex in XLSX.
var maxBufferedFreeTextRows = 25000

// ExcelHandler implements FormatHandler for Microsoft Excel (.xlsx) files using streaming.
type ExcelHandler struct {
	Anon *anonymizer.Anonymizer
}

// NewExcelHandler creates a new ExcelHandler with the given Anonymizer.
func NewExcelHandler(anon *anonymizer.Anonymizer) *ExcelHandler {
	return &ExcelHandler{Anon: anon}
}

// SupportedExtensions returns file extensions supported by this handler.
func (h *ExcelHandler) SupportedExtensions() []string {
	return []string{".xlsx", ".xlsm", ".xltx", ".xltm"}
}

// Process reads sheets and rows using streaming row iterator and StreamWriter,
// anonymizes detected PII columns, and writes the output workbook to w.
func (h *ExcelHandler) Process(ctx context.Context, r io.Reader, w io.Writer, options map[string]interface{}) error {
	if h.Anon == nil {
		return fmt.Errorf("anonymizer is not initialized")
	}

	if ctx == nil {
		ctx = context.Background()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	// excelize.OpenFile reads the zip through io.ReaderAt instead of buffering the whole
	// workbook like OpenReader, so the path is used when the caller states it explicitly.
	// The path is then reopened (by excelize and for merge-cell extraction), so it must keep
	// pointing at the very file behind r: verifySource guards against replacement or edits.
	inputFilePath := ""
	verifySource := func() error { return nil }
	if p, ok := options["input_path"].(string); ok && p != "" {
		inputFilePath = p
		if f, ok := r.(*os.File); ok {
			initial, err := f.Stat()
			if err != nil {
				return fmt.Errorf("failed to stat source excel: %w", err)
			}
			verifySource = func() error { return verifySameSourceFile(initial, inputFilePath) }
			if err := verifySource(); err != nil {
				return err
			}
		}
	}

	var srcFile *excelize.File
	var err error
	if inputFilePath != "" {
		srcFile, err = excelize.OpenFile(inputFilePath)
	} else {
		srcFile, err = excelize.OpenReader(r)
	}
	if err != nil {
		return fmt.Errorf("failed to open source excel: %w", err)
	}
	defer srcFile.Close()
	if err := verifySource(); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	sheetList := srcFile.GetSheetList()
	if len(sheetList) == 0 {
		return nil
	}

	// Filter sheets if a specific sheet is requested
	if targetSheet, ok := options["sheet"].(string); ok && targetSheet != "" {
		found := false
		for _, s := range sheetList {
			if s == targetSheet {
				found = true
				break
			}
		}
		if found {
			sheetList = []string{targetSheet}
		}
	}

	outFile := excelize.NewFile()
	defer outFile.Close()

	salt := ""
	if s, ok := options["salt"].(string); ok {
		salt = s
	}
	ts := anonymizer.NewTokenSession(salt)

	var depMap *depmap.DepMap
	if dm, ok := options["depmap"].(*depmap.DepMap); ok {
		depMap = dm
	} else if dm, ok := options["depMap"].(*depmap.DepMap); ok {
		depMap = dm
	}
	if depMap != nil {
		depMap.Mode = string(domain.StrategySemanticTokens)
	}

	for sheetIdx, sheetName := range sheetList {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if sheetIdx == 0 {
			if sheetName != "Sheet1" {
				if err := outFile.SetSheetName("Sheet1", sheetName); err != nil {
					_, _ = outFile.NewSheet(sheetName)
				}
			}
		} else {
			if _, err := outFile.NewSheet(sheetName); err != nil {
				return fmt.Errorf("failed to create sheet %s: %w", sheetName, err)
			}
		}

		sw, err := outFile.NewStreamWriter(sheetName)
		if err != nil {
			return fmt.Errorf("failed to create stream writer for sheet %s: %w", sheetName, err)
		}

		// Sample leading rows to locate the header row (skipping preamble metadata if present)
		sampleIter, err := srcFile.Rows(sheetName)
		if err != nil {
			return fmt.Errorf("failed to sample rows for sheet %s: %w", sheetName, err)
		}
		var sample [][]string
		for sampleIter.Next() && len(sample) < 40 {
			select {
			case <-ctx.Done():
				_ = sampleIter.Close()
				return ctx.Err()
			default:
			}
			cols, err := sampleIter.Columns()
			if err != nil {
				break
			}
			sample = append(sample, cols)
		}
		_ = sampleIter.Close()

		srcMerges := FastExtractMergeRefs(srcFile, inputFilePath, sheetName)
		merges := ExtractMergeRanges(srcFile, sheetName, sample)
		headerBounds := DetectHeaderBounds(sample, merges)
		headers := BuildHierarchicalHeaders(sample, headerBounds.LeafHeaderIdx, merges)
		var sampleData [][]string
		if headerBounds.DataStartIdx < len(sample) {
			sampleData = sample[headerBounds.DataStartIdx:]
		}

		// Build map of disabled columns (1-based index)
		disabledMap := make(map[int]bool)
		hasSheetSpecific := false
		if options != nil {
			if bySheet, ok := options["disabled_columns_by_sheet"].(map[string][]int); ok && len(bySheet) > 0 {
				if dList, found := bySheet[sheetName]; found {
					hasSheetSpecific = true
					for _, colIdx := range dList {
						disabledMap[colIdx] = true
					}
				}
			} else if bySheetIntf, ok := options["disabled_columns_by_sheet"].(map[string]interface{}); ok && len(bySheetIntf) > 0 {
				if sheetVal, found := bySheetIntf[sheetName]; found {
					hasSheetSpecific = true
					if dList, ok := sheetVal.([]int); ok {
						for _, colIdx := range dList {
							disabledMap[colIdx] = true
						}
					} else if dInterface, ok := sheetVal.([]interface{}); ok {
						for _, itm := range dInterface {
							if n, ok := itm.(int); ok {
								disabledMap[n] = true
							} else if f, ok := itm.(float64); ok {
								disabledMap[int(f)] = true
							}
						}
					}
				}
			}

			if !hasSheetSpecific {
				if dList, ok := options["disabled_columns"].([]int); ok {
					for _, colIdx := range dList {
						disabledMap[colIdx] = true
					}
				} else if dInterface, ok := options["disabled_columns"].([]interface{}); ok {
					for _, itm := range dInterface {
						if n, ok := itm.(int); ok {
							disabledMap[n] = true
						} else if f, ok := itm.(float64); ok {
							disabledMap[int(f)] = true
						}
					}
				}
			}
		}

		colTypes, err := ResolveSheetColumnTypes(ctx, sheetName, headers, sampleData, func(yield func([]string) bool) error {
			if len(sample) < 40 {
				return nil
			}
			scanIter, scanErr := srcFile.Rows(sheetName)
			if scanErr != nil {
				return fmt.Errorf("failed to scan rows for sheet %s: %w", sheetName, scanErr)
			}
			defer scanIter.Close()
			rIdx := 0
			for scanIter.Next() {
				rIdx++
				if rIdx <= len(sample) {
					continue
				}
				cols, colErr := scanIter.Columns()
				if colErr != nil {
					break
				}
				if !yield(cols) {
					break
				}
			}
			return nil
		}, options, disabledMap)
		if err != nil {
			return err
		}
		exclusions := FreeTextExclusions(sheetName, options)

		// Check for optional progress callback
		var progressFn func(int)
		if cb, ok := options["progress_callback"].(func(int)); ok {
			progressFn = cb
		}

		rows, err := srcFile.Rows(sheetName)
		if err != nil {
			return fmt.Errorf("failed to read rows for sheet %s: %w", sheetName, err)
		}

		shouldShuffle := isShuffleRows(options)
		needsPersonIdx := SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, options)
		type pendingExcelRow struct {
			dataCells []interface{}
		}
		var pendingDataRows []pendingExcelRow

		// Bound in-memory buffering for PersonIndex; larger sheets fall back to a second streaming read.
		rowBuf := make([]interface{}, 0, 64)

		writeHeaderOrPreamble := func(rowNum int, colValues []string) error {
			cellCoordinate, coordErr := excelize.CoordinatesToCellName(1, rowNum)
			if coordErr != nil {
				return fmt.Errorf("failed to get cell coordinate for row %d: %w", rowNum, coordErr)
			}
			rowBuf = rowBuf[:0]
			for _, v := range colValues {
				rowBuf = append(rowBuf, v)
			}
			if err := sw.SetRow(cellCoordinate, rowBuf); err != nil {
				return fmt.Errorf("failed to write header/preamble row %d in sheet %s: %w", rowNum, sheetName, err)
			}
			return nil
		}

		writeDataRow := func(rowNum int, colValues []string, personIdx *detector.PersonIndex) error {
			if shouldShuffle {
				dataCells := make([]interface{}, len(colValues))
				for i, v := range colValues {
					var colType ColumnType
					col1Based := i + 1
					if i < len(colTypes) && !disabledMap[col1Based] {
						colType = colTypes[i]
					}
					newVal, changed := ApplyCellExcludingInContext(ts, colType, v, depMap, exclusions[col1Based], personIdx)
					dataCells[i] = newVal
					if changed && depMap != nil && i < len(headers) {
						depMap.AddTargetHeader(headers[i])
					}
				}
				pendingDataRows = append(pendingDataRows, pendingExcelRow{dataCells: dataCells})
				return nil
			}
			cellCoordinate, coordErr := excelize.CoordinatesToCellName(1, rowNum)
			if coordErr != nil {
				return fmt.Errorf("failed to get cell coordinate for row %d: %w", rowNum, coordErr)
			}
			rowBuf = rowBuf[:0]
			for i, v := range colValues {
				var colType ColumnType
				col1Based := i + 1
				if i < len(colTypes) && !disabledMap[col1Based] {
					colType = colTypes[i]
				}
				newVal, changed := ApplyCellExcludingInContext(ts, colType, v, depMap, exclusions[col1Based], personIdx)
				rowBuf = append(rowBuf, newVal)
				if changed && depMap != nil && i < len(headers) {
					depMap.AddTargetHeader(headers[i])
				}
			}
			if err := sw.SetRow(cellCoordinate, rowBuf); err != nil {
				return fmt.Errorf("failed to write data row %d in sheet %s: %w", rowNum, sheetName, err)
			}
			if progressFn != nil && rowNum%50 == 0 {
				progressFn(rowNum)
			}
			return nil
		}

		type indexedExcelRow struct {
			rowNum int
			cols   []string
		}
		var bufferedData []indexedExcelRow
		var personIdx *detector.PersonIndex
		if needsPersonIdx {
			personIdx = detector.NewPersonIndex()
		}
		overflow := false
		rowNum := 1

		for rows.Next() {
			select {
			case <-ctx.Done():
				_ = rows.Close()
				return ctx.Err()
			default:
			}
			colValues, err := rows.Columns()
			if err != nil {
				_ = rows.Close()
				return fmt.Errorf("failed to read columns in sheet %s row %d: %w", sheetName, rowNum, err)
			}
			if rowNum < headerBounds.DataStartIdx+1 {
				if err := writeHeaderOrPreamble(rowNum, colValues); err != nil {
					_ = rows.Close()
					return err
				}
			} else if needsPersonIdx {
				IndexSheetRow(personIdx, colTypes, disabledMap, colValues)
				if !overflow {
					if len(bufferedData) < maxBufferedFreeTextRows {
						bufferedData = append(bufferedData, indexedExcelRow{rowNum: rowNum, cols: colValues})
					} else {
						overflow = true
						bufferedData = nil
					}
				}
			} else {
				if err := writeDataRow(rowNum, colValues, nil); err != nil {
					_ = rows.Close()
					return err
				}
			}
			rowNum++
		}

		if err := rows.Error(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("error during row iteration in sheet %s: %w", sheetName, err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("failed to close rows iterator for sheet %s: %w", sheetName, err)
		}

		if needsPersonIdx {
			if !overflow {
				for _, r := range bufferedData {
					select {
					case <-ctx.Done():
						return ctx.Err()
					default:
					}
					if err := writeDataRow(r.rowNum, r.cols, personIdx); err != nil {
						return err
					}
				}
			} else {
				rows2, err := srcFile.Rows(sheetName)
				if err != nil {
					return fmt.Errorf("failed to re-read rows for sheet %s: %w", sheetName, err)
				}
				r2Num := 1
				for rows2.Next() {
					select {
					case <-ctx.Done():
						_ = rows2.Close()
						return ctx.Err()
					default:
					}
					if r2Num >= headerBounds.DataStartIdx+1 {
						colValues, colErr := rows2.Columns()
						if colErr != nil {
							_ = rows2.Close()
							return fmt.Errorf("failed to read columns in sheet %s row %d: %w", sheetName, r2Num, colErr)
						}
						if err := writeDataRow(r2Num, colValues, personIdx); err != nil {
							_ = rows2.Close()
							return err
						}
					}
					r2Num++
				}
				if err := rows2.Error(); err != nil {
					_ = rows2.Close()
					return fmt.Errorf("error during row iteration in sheet %s: %w", sheetName, err)
				}
				if err := rows2.Close(); err != nil {
					return fmt.Errorf("failed to close rows iterator for sheet %s: %w", sheetName, err)
				}
			}
		}

		if shouldShuffle && len(pendingDataRows) > 0 {
			ShuffleRows(h.Anon, pendingDataRows)
			for i, pr := range pendingDataRows {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				targetRowNum := headerBounds.DataStartIdx + 1 + i
				cellCoordinate, err := excelize.CoordinatesToCellName(1, targetRowNum)
				if err != nil {
					return fmt.Errorf("failed to get cell coordinate for row %d: %w", targetRowNum, err)
				}
				if err := sw.SetRow(cellCoordinate, pr.dataCells); err != nil {
					return fmt.Errorf("failed to write shuffled data row %d in sheet %s: %w", targetRowNum, sheetName, err)
				}
				if progressFn != nil && (targetRowNum)%50 == 0 {
					progressFn(targetRowNum)
				}
			}
			if progressFn != nil {
				progressFn(headerBounds.DataStartIdx + len(pendingDataRows))
			}
		}

		// Preserve merged cells from source sheet
		for _, ref := range srcMerges {
			parts := strings.Split(ref, ":")
			if len(parts) == 2 {
				_ = sw.MergeCell(parts[0], parts[1])
			}
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err := sw.Flush(); err != nil {
			return fmt.Errorf("failed to flush stream writer for sheet %s: %w", sheetName, err)
		}
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	outFile.SetActiveSheet(0)

	// Merge refs were re-read from inputFilePath per sheet: make sure the source did not
	// change while it was being processed.
	if err := verifySource(); err != nil {
		return err
	}

	if err := writeExcelFile(outFile, w); err != nil {
		return fmt.Errorf("failed to write output excel: %w", err)
	}

	return nil
}

// verifySameSourceFile reports an error when path no longer refers to the file described by
// initial (the handle the caller opened), or when that file was modified since.
func verifySameSourceFile(initial os.FileInfo, path string) error {
	current, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("failed to stat source excel %s: %w", path, err)
	}
	if !os.SameFile(initial, current) || initial.Size() != current.Size() || !initial.ModTime().Equal(current.ModTime()) {
		return fmt.Errorf("source excel %s was modified or replaced during processing", path)
	}
	return nil
}
