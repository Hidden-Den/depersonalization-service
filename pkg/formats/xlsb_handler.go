package formats

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/TsubasaBE/go-xlsb"
	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// XLSBHandler implements inspection and anonymization for Microsoft Excel Binary Workbook (.xlsb) files.
type XLSBHandler struct {
	Anon *anonymizer.Anonymizer
}

// NewXLSBHandler creates a new XLSBHandler with the provided Anonymizer.
func NewXLSBHandler(anon *anonymizer.Anonymizer) *XLSBHandler {
	return &XLSBHandler{Anon: anon}
}

// SupportedExtensions returns the file extensions supported by this handler.
func (h *XLSBHandler) SupportedExtensions() []string {
	return []string{".xlsb"}
}

// Inspect examines the sheets in the .xlsb workbook, detecting column headers and row counts.
func (h *XLSBHandler) Inspect(path string) ([]SheetInfo, error) {
	wb, err := xlsb.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open xlsb workbook: %w", err)
	}
	defer wb.Close()

	sheetNames := wb.Sheets()
	var sheets []SheetInfo

	for i, name := range sheetNames {
		sheet, err := wb.SheetByName(name)
		if err != nil {
			continue
		}

		var sample [][]string
		rowCount := 0

		for row := range sheet.Rows(false) {
			rowCount++
			if len(sample) < 40 {
				cols := make([]string, len(row))
				for cIdx, cell := range row {
					cols[cIdx] = sheet.FormatCell(cell)
				}
				sample = append(sample, cols)
			}
		}

		if sheet.Err != nil {
			return nil, fmt.Errorf("error reading sheet %s: %w", name, sheet.Err)
		}

		_, headers := FindHeaderRow(sample)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}

		sheets = append(sheets, SheetInfo{
			Index:    i,
			Name:     name,
			Columns:  headers,
			Headers:  headers,
			RowCount: rowCount,
		})
	}

	return sheets, nil
}

// InspectRows returns sheet metadata and up to sampleLimit rows per sheet.
func (h *XLSBHandler) InspectRows(path string, sampleLimit int) ([]SheetInfo, map[string][][]string, error) {
	wb, err := xlsb.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open xlsb: %w", err)
	}
	defer wb.Close()

	if sampleLimit <= 0 {
		sampleLimit = 40
	}

	sheetNames := wb.Sheets()
	var sheets []SheetInfo
	samples := make(map[string][][]string)

	for i, name := range sheetNames {
		sheet, err := wb.SheetByName(name)
		if err != nil {
			continue
		}

		var sample [][]string
		rowCount := 0

		for row := range sheet.Rows(false) {
			rowCount++
			if len(sample) < sampleLimit {
				cols := make([]string, len(row))
				for cIdx, cell := range row {
					cols[cIdx] = sheet.FormatCell(cell)
				}
				sample = append(sample, cols)
			}
		}

		if sheet.Err != nil {
			return nil, nil, fmt.Errorf("error reading sheet %s: %w", name, sheet.Err)
		}

		samples[name] = sample
		_, headers := FindHeaderRow(sample)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}

		sheets = append(sheets, SheetInfo{
			Index:    i,
			Name:     name,
			Columns:  headers,
			Headers:  headers,
			RowCount: rowCount,
		})
	}

	return sheets, samples, nil
}

// ProcessToXLSX reads sheets from an .xlsb workbook at path, anonymizes sensitive PII cells,
// and streams the result into an Excel (.xlsx) file written to w, returning a populated DepMap.
func (h *XLSBHandler) ProcessToXLSX(ctx context.Context, path string, w io.Writer, options map[string]interface{}) (*depmap.DepMap, error) {
	if h.Anon == nil {
		return nil, fmt.Errorf("anonymizer is not initialized")
	}
	if w == nil {
		return nil, errors.New("writer cannot be nil")
	}

	if ctx == nil {
		ctx = context.Background()
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	wb, err := xlsb.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open xlsb workbook: %w", err)
	}
	defer wb.Close()

	sheetList := wb.Sheets()
	if len(sheetList) == 0 {
		return nil, errors.New("xlsb workbook has no sheets")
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
		if !found {
			return nil, fmt.Errorf("sheet %q not found in workbook", targetSheet)
		}
		sheetList = []string{targetSheet}
	}

	origFileName := filepath.Base(path)
	if options != nil {
		if fn, ok := options["filename"].(string); ok && fn != "" {
			origFileName = fn
		} else if fn, ok := options["file_name"].(string); ok && fn != "" {
			origFileName = fn
		}
	}
	salt := ""
	if options != nil {
		if s, ok := options["salt"].(string); ok {
			salt = s
		}
	}
	ts := anonymizer.NewTokenSession(salt)

	var dm *depmap.DepMap
	if d, ok := options["depmap"].(*depmap.DepMap); ok {
		dm = d
	} else if d, ok := options["depMap"].(*depmap.DepMap); ok {
		dm = d
	}
	if dm == nil {
		dm = depmap.New(origFileName)
	}
	dm.Mode = string(domain.StrategySemanticTokens)

	outFile := excelize.NewFile()
	defer outFile.Close()

	var progressFn func(int)
	if options != nil {
		if cb, ok := options["progress_callback"].(func(int)); ok {
			progressFn = cb
		}
	}

	shouldShuffle := isShuffleRows(options)
	type pendingXlsbRow struct {
		dataCells []interface{}
	}

	totalProcessedRows := 0

	for sheetIdx, sheetName := range sheetList {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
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
				return nil, fmt.Errorf("failed to create sheet %s: %w", sheetName, err)
			}
		}

		sw, err := outFile.NewStreamWriter(sheetName)
		if err != nil {
			return nil, fmt.Errorf("failed to create stream writer for sheet %s: %w", sheetName, err)
		}

		sheet, err := wb.SheetByName(sheetName)
		if err != nil {
			return nil, fmt.Errorf("failed to open sheet %s: %w", sheetName, err)
		}

		// Sample leading rows to locate the header row
		var sample [][]string
		for row := range sheet.Rows(false) {
			cols := make([]string, len(row))
			for cIdx, cell := range row {
				cols[cIdx] = sheet.FormatCell(cell)
			}
			sample = append(sample, cols)
			if len(sample) >= 40 {
				break
			}
		}

		headerRowIndex, headers := FindHeaderRow(sample)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}
		disabledMap := BuildDisabledMap(sheetName, options)
		colTypes, err := ResolveSheetColumnTypes(ctx, sheetName, headers, sample[headerRowIndex+1:], func(yield func([]string) bool) error {
			if len(sample) < 40 {
				return nil
			}
			rIdx := 0
			for row := range sheet.Rows(false) {
				rIdx++
				if rIdx <= len(sample) {
					continue
				}
				cols := make([]string, len(row))
				for cIdx, cell := range row {
					cols[cIdx] = sheet.FormatCell(cell)
				}
				if !yield(cols) {
					break
				}
			}
			return nil
		}, options, disabledMap)
		if err != nil {
			return nil, err
		}
		exclusions := FreeTextExclusions(sheetName, options)

		var personIdx *detector.PersonIndex
		if SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, options) {
			personIdx = detector.NewPersonIndex()
			idxRowNum := 1
			for row := range sheet.Rows(false) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				default:
				}
				if idxRowNum > headerRowIndex+1 {
					cols := make([]string, len(row))
					for cIdx, cell := range row {
						cols[cIdx] = sheet.FormatCell(cell)
					}
					IndexSheetRow(personIdx, colTypes, disabledMap, cols)
				}
				idxRowNum++
			}
		}

		var pendingDataRows []pendingXlsbRow

		rowNum := 1
		for row := range sheet.Rows(false) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			default:
			}

			colValues := make([]string, len(row))
			for cIdx, cell := range row {
				colValues[cIdx] = sheet.FormatCell(cell)
			}

			cellCoordinate, err := excelize.CoordinatesToCellName(1, rowNum)
			if err != nil {
				return nil, fmt.Errorf("failed to get cell coordinate for row %d: %w", rowNum, err)
			}

			if rowNum < headerRowIndex+1 {
				// Preamble row before table header: write unaltered
				preambleCells := make([]interface{}, len(colValues))
				for i, v := range colValues {
					preambleCells[i] = v
				}
				if err := sw.SetRow(cellCoordinate, preambleCells); err != nil {
					return nil, fmt.Errorf("failed to write preamble row %d: %w", rowNum, err)
				}
			} else if rowNum == headerRowIndex+1 {
				// Header row: write unaltered
				headerCells := make([]interface{}, len(colValues))
				for i, v := range colValues {
					headerCells[i] = v
				}
				if err := sw.SetRow(cellCoordinate, headerCells); err != nil {
					return nil, fmt.Errorf("failed to write header row in sheet %s: %w", sheetName, err)
				}
			} else {
				// Data row: anonymize according to detected column types
				dataCells := make([]interface{}, len(colValues))
				for i, v := range colValues {
					var colType ColumnType
					col1Based := i + 1
					if i < len(colTypes) && !disabledMap[col1Based] {
						colType = colTypes[i]
					}
					newVal, changed := ApplyCellExcludingInContext(ts, colType, v, dm, exclusions[col1Based], personIdx)
					dataCells[i] = newVal

					if changed && dm != nil {
						var headerName string
						if i < len(headers) {
							headerName = headers[i]
						}
						dm.AddTargetHeader(headerName)
					}
				}
				if shouldShuffle {
					pendingDataRows = append(pendingDataRows, pendingXlsbRow{dataCells: dataCells})
				} else {
					if err := sw.SetRow(cellCoordinate, dataCells); err != nil {
						return nil, fmt.Errorf("failed to write data row %d in sheet %s: %w", rowNum, sheetName, err)
					}
				}
			}

			if rowNum <= headerRowIndex+1 {
				totalProcessedRows++
			} else if !shouldShuffle {
				totalProcessedRows++
				if progressFn != nil && totalProcessedRows%50 == 0 {
					progressFn(totalProcessedRows)
				}
			}

			rowNum++
		}

		if sheet.Err != nil {
			return nil, fmt.Errorf("error reading sheet %s: %w", sheetName, sheet.Err)
		}

		if shouldShuffle && len(pendingDataRows) > 0 {
			ShuffleRows(h.Anon, pendingDataRows)
			for i, pr := range pendingDataRows {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				default:
				}
				targetRowNum := headerRowIndex + 2 + i
				cellCoordinate, err := excelize.CoordinatesToCellName(1, targetRowNum)
				if err != nil {
					return nil, fmt.Errorf("failed to get cell coordinate for row %d: %w", targetRowNum, err)
				}
				if err := sw.SetRow(cellCoordinate, pr.dataCells); err != nil {
					return nil, fmt.Errorf("failed to write shuffled data row %d in sheet %s: %w", targetRowNum, sheetName, err)
				}
				totalProcessedRows++
				if progressFn != nil && totalProcessedRows%50 == 0 {
					progressFn(totalProcessedRows)
				}
			}
		}

		if err := sw.Flush(); err != nil {
			return nil, fmt.Errorf("failed to flush stream writer for sheet %s: %w", sheetName, err)
		}
	}

	if progressFn != nil {
		progressFn(totalProcessedRows)
	}

	outFile.SetActiveSheet(0)

	if err := outFile.Write(w); err != nil {
		return nil, fmt.Errorf("failed to write output excel: %w", err)
	}

	return dm, nil
}

// ForEachColumnValue streams all data-row cell values in the given 1-based column of sheetName.
func (h *XLSBHandler) ForEachColumnValue(ctx context.Context, path, sheetName string, colIndex int, fn func(string) error) error {
	if colIndex < 1 {
		return fmt.Errorf("invalid column index: %d", colIndex)
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	wb, err := xlsb.Open(path)
	if err != nil {
		return fmt.Errorf("failed to open xlsb workbook: %w", err)
	}
	defer wb.Close()

	sheetList := wb.Sheets()
	if len(sheetList) == 0 {
		return nil
	}

	targetName := sheetList[0]
	if sheetName != "" {
		found := false
		for _, s := range sheetList {
			if s == sheetName {
				targetName = s
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("sheet %q not found in workbook", sheetName)
		}
	}

	sheet, err := wb.SheetByName(targetName)
	if err != nil {
		return fmt.Errorf("failed to open sheet %s: %w", targetName, err)
	}

	var sample [][]string
	col0 := colIndex - 1
	boundsResolved := false
	for row := range sheet.Rows(false) {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		cols := make([]string, len(row))
		for cIdx, cell := range row {
			cols[cIdx] = sheet.FormatCell(cell)
		}
		if len(sample) < 40 {
			sample = append(sample, cols)
			continue
		}
		if !boundsResolved {
			bounds := DetectHeaderBounds(sample, nil)
			boundsResolved = true
			for r := bounds.DataStartIdx; r < len(sample); r++ {
				if col0 < len(sample[r]) && strings.TrimSpace(sample[r][col0]) != "" {
					if err := fn(sample[r][col0]); err != nil {
						return err
					}
				}
			}
		}
		if col0 < len(cols) && strings.TrimSpace(cols[col0]) != "" {
			if err := fn(cols[col0]); err != nil {
				return err
			}
		}
	}
	if sheet.Err != nil {
		return fmt.Errorf("error reading sheet %s: %w", targetName, sheet.Err)
	}

	if !boundsResolved && len(sample) > 0 {
		bounds := DetectHeaderBounds(sample, nil)
		for r := bounds.DataStartIdx; r < len(sample); r++ {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if col0 < len(sample[r]) && strings.TrimSpace(sample[r][col0]) != "" {
				if err := fn(sample[r][col0]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// ForEachSheetDataRow resolves headers/sample on sheetName and streams all data rows in order.
func (h *XLSBHandler) ForEachSheetDataRow(
	ctx context.Context,
	path, sheetName string,
	onHeader func(headers []string, sampleData [][]string) error,
	onRow func(row []string) error,
) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	wb, err := xlsb.Open(path)
	if err != nil {
		return fmt.Errorf("failed to open xlsb workbook: %w", err)
	}
	defer wb.Close()

	sheetList := wb.Sheets()
	if len(sheetList) == 0 {
		return nil
	}

	targetName := sheetList[0]
	if sheetName != "" {
		found := false
		for _, s := range sheetList {
			if s == sheetName {
				targetName = s
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("sheet %q not found in workbook", sheetName)
		}
	}

	sheet, err := wb.SheetByName(targetName)
	if err != nil {
		return fmt.Errorf("failed to open sheet %s: %w", targetName, err)
	}

	var sample [][]string
	var dataStartIdx int
	boundsResolved := false
	resolveHeader := func() error {
		bounds := DetectHeaderBounds(sample, nil)
		dataStartIdx = bounds.DataStartIdx
		headers := BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, nil)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}
		var sampleData [][]string
		if dataStartIdx < len(sample) {
			sampleData = sample[dataStartIdx:]
		}
		boundsResolved = true
		if onHeader != nil {
			return onHeader(headers, sampleData)
		}
		return nil
	}

	for row := range sheet.Rows(false) {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		cols := make([]string, len(row))
		for cIdx, cell := range row {
			cols[cIdx] = sheet.FormatCell(cell)
		}
		if len(sample) < 40 {
			sample = append(sample, cols)
			continue
		}
		if !boundsResolved {
			if err := resolveHeader(); err != nil {
				return err
			}
			if onRow != nil {
				for r := dataStartIdx; r < len(sample); r++ {
					if err := onRow(sample[r]); err != nil {
						return err
					}
				}
			}
		}
		if onRow != nil {
			if err := onRow(cols); err != nil {
				return err
			}
		}
	}
	if sheet.Err != nil {
		return fmt.Errorf("error reading sheet %s: %w", targetName, sheet.Err)
	}
	if !boundsResolved && len(sample) > 0 {
		if err := resolveHeader(); err != nil {
			return err
		}
		if onRow != nil {
			for r := dataStartIdx; r < len(sample); r++ {
				if ctx != nil && ctx.Err() != nil {
					return ctx.Err()
				}
				if err := onRow(sample[r]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
