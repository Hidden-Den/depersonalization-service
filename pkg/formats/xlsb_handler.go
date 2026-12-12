package formats

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/workload"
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
	sheets, _, err := h.InspectRows(path, 0)
	return sheets, err
}

// InspectRows returns sheet metadata and the leading rows of each sheet: sampleLimit of them
// when sampleLimit > 0, otherwise the sample the columns are typed from (see SampleFill).
func (h *XLSBHandler) InspectRows(path string, sampleLimit int) ([]SheetInfo, map[string][][]string, error) {
	wb, err := openXLSB(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open xlsb: %w", err)
	}
	defer wb.Close()

	type result struct {
		sample [][]string
		rows   int
		opened bool
		err    error
	}
	names := wb.Sheets()
	var sheets []SheetInfo
	samples := make(map[string][][]string)
	var firstErr error
	i := -1
	// Sheets are independent: counting the rows of several at once is limited only by the CPU.
	_ = workload.Ordered(min(workload.Workers(), max(len(names), 1)), func(emit func(string) bool) error {
		for _, name := range names {
			if !emit(name) {
				break
			}
		}
		return nil
	}, func(name string) (res result) {
		sheet, err := wb.SheetByName(name)
		if err != nil {
			return res
		}
		res.opened = true
		if res.sample, res.err = sheet.sample(sampleLimit); res.err != nil {
			return res
		}
		res.rows = len(res.sample)
		if res.rows >= SheetSampleRows || (sampleLimit > 0 && res.rows == sampleLimit) {
			res.rows = sheet.CountRows()
			res.err = sheet.Err()
		}
		return res
	}, func(res result) bool {
		i++
		name := names[i]
		if !res.opened {
			return true
		}
		if res.err != nil {
			firstErr = fmt.Errorf("error reading sheet %s: %w", name, res.err)
			return false
		}
		samples[name] = res.sample
		_, headers := FindHeaderRow(res.sample)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}
		sheets = append(sheets, SheetInfo{
			Index:    i,
			Name:     name,
			Columns:  headers,
			Headers:  headers,
			RowCount: res.rows,
		})
		return true
	})
	if firstErr != nil {
		return nil, nil, firstErr
	}
	return sheets, samples, nil
}

// SampleSheet returns up to limit leading rows of one sheet (the first one if sheetName is empty
// or unknown) and its name, without reading the rest of the workbook.
func (h *XLSBHandler) SampleSheet(path, sheetName string, limit int) (string, [][]string, error) {
	wb, err := openXLSB(path)
	if err != nil {
		return "", nil, fmt.Errorf("failed to open xlsb: %w", err)
	}
	defer wb.Close()
	names := wb.Sheets()
	if len(names) == 0 {
		return "", nil, errors.New("xlsb file has no sheets")
	}
	name := names[0]
	if slices.Contains(names, sheetName) {
		name = sheetName
	}
	sheet, err := wb.SheetByName(name)
	if err != nil {
		return "", nil, fmt.Errorf("failed to open sheet %s: %w", name, err)
	}
	if limit <= 0 {
		return name, nil, nil
	}
	rows, err := sheet.sample(limit)
	if err != nil {
		return "", nil, fmt.Errorf("error reading sheet %s: %w", name, err)
	}
	return name, rows, nil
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

	wb, err := openXLSB(path)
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
	out := newXLSXZip(w)

	var progressFn func(int)
	if options != nil {
		if cb, ok := options["progress_callback"].(func(int)); ok {
			progressFn = cb
		}
	}

	totalProcessedRows := 0
	countRow := func() {
		totalProcessedRows++
		if progressFn != nil && totalProcessedRows%50 == 0 {
			progressFn(totalProcessedRows)
		}
	}

	for sheetIdx, sheetName := range sheetList {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		if err := addOutputSheet(outFile, sheetIdx, sheetName); err != nil {
			return nil, err
		}

		sheet, err := wb.SheetByName(sheetName)
		if err != nil {
			return nil, fmt.Errorf("failed to open sheet %s: %w", sheetName, err)
		}

		// Sample leading rows to locate the header row
		sample, err := sheet.sample(0)
		if err != nil {
			return nil, fmt.Errorf("error reading sheet %s: %w", sheetName, err)
		}

		headerRowIndex, headers := FindHeaderRow(sample)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}
		err = (&sheetJob{
			src: sheet, name: sheetName, sample: sample, headers: headers, dataStart: headerRowIndex + 1, options: options,
			out: out, part: sheetPath(outFile, sheetName),
			anon: h.Anon, tokens: ts, depMap: dm, onRow: countRow,
		}).run(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to process sheet %s: %w", sheetName, err)
		}
	}

	if progressFn != nil {
		progressFn(totalProcessedRows)
	}

	outFile.SetActiveSheet(0)

	if err := out.finish(outFile); err != nil {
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

	wb, err := openXLSB(path)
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
	var fill SampleFill
	col0 := colIndex - 1
	boundsResolved := false
	for cols := range sheet.Rows {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if !fill.Full() {
			sample = append(sample, cols)
			fill.Add(cols)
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
	if sheet.Err() != nil {
		return fmt.Errorf("error reading sheet %s: %w", targetName, sheet.Err())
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
	onHeader SheetHeaderFunc,
	onRow func(row []string) error,
) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	wb, err := openXLSB(path)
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
	var fill SampleFill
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
			return onHeader(headers, sampleData, sample[:min(dataStartIdx, len(sample))])
		}
		return nil
	}

	for cols := range sheet.Rows {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if !fill.Full() {
			sample = append(sample, cols)
			fill.Add(cols)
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
	if sheet.Err() != nil {
		return fmt.Errorf("error reading sheet %s: %w", targetName, sheet.Err())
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
