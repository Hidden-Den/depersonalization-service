package formats

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/extrame/xls"
	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
)

// XLSHandler implements inspection and anonymization for Microsoft Excel Binary (.xls) files.
type XLSHandler struct {
	Anon *anonymizer.Anonymizer
}

// NewXLSHandler creates a new XLSHandler with the provided Anonymizer.
func NewXLSHandler(anon *anonymizer.Anonymizer) *XLSHandler {
	return &XLSHandler{Anon: anon}
}

// maxXLSInputBytes caps the .xls file loaded into memory. BIFF8 sheets stop at
// 65 536 rows, so real workbooks stay far below it.
var maxXLSInputBytes int64 = 1024 * 1024 * 1024

// openXLSReader loads the whole .xls file into memory. The xls/ole2 readers
// seek and read the underlying stream a few bytes at a time; on an *os.File
// that is one pair of syscalls per record field and makes a 40 MB workbook
// take tens of seconds to parse.
func openXLSReader(path string) (*bytes.Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := readLimited(f, maxXLSInputBytes, filepath.Base(path))
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(data), nil
}

// SupportedExtensions returns the file extensions supported by this handler.
func (h *XLSHandler) SupportedExtensions() []string {
	return []string{".xls"}
}

// SafeGetXLSRow retrieves row i safely, catching any panics from extrame/xls.
func SafeGetXLSRow(sheet *xls.WorkSheet, i int) (r *xls.Row) {
	defer func() {
		if rec := recover(); rec != nil {
			r = nil
		}
	}()
	return sheet.Row(i)
}

func safeGetXLSRow(sheet *xls.WorkSheet, i int) *xls.Row {
	return SafeGetXLSRow(sheet, i)
}

// GetXLSRowValues extracts cell string values from an xls.Row safely.
func GetXLSRowValues(row *xls.Row) (cols []string) {
	if row == nil {
		return nil
	}
	defer func() {
		if rec := recover(); rec != nil {
			cols = nil
		}
	}()
	lastCol := row.LastCol()
	if lastCol <= 0 {
		return nil
	}
	cols = make([]string, lastCol)
	for c := 0; c < lastCol; c++ {
		cols[c] = row.Col(c)
	}
	return cols
}

func getXLSRowValues(row *xls.Row) []string {
	return GetXLSRowValues(row)
}

// Inspect examines the sheets in the .xls workbook, detecting column headers and row counts.
func (h *XLSHandler) Inspect(path string) ([]SheetInfo, error) {
	f, err := openXLSReader(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open xls file: %w", err)
	}

	wb, err := xls.OpenReader(f, "utf-8")
	if err != nil {
		return nil, fmt.Errorf("failed to parse xls: %w", err)
	}
	if wb == nil {
		return nil, fmt.Errorf("failed to parse xls workbook: %s", path)
	}

	numSheets := wb.NumSheets()
	var sheets []SheetInfo

	for i := 0; i < numSheets; i++ {
		sheet := wb.GetSheet(i)
		if sheet == nil {
			continue
		}

		sheetRows := 0
		if int(sheet.MaxRow) > 0 || safeGetXLSRow(sheet, 0) != nil {
			sheetRows = int(sheet.MaxRow) + 1
		}

		var sample [][]string
		for r := 0; r < sheetRows && len(sample) < SheetSampleRows; r++ {
			row := safeGetXLSRow(sheet, r)
			cols := getXLSRowValues(row)
			sample = append(sample, cols)
		}

		_, headers := FindHeaderRow(sample)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}

		sheets = append(sheets, SheetInfo{
			Index:    i,
			Name:     sheet.Name,
			Columns:  headers,
			Headers:  headers,
			RowCount: sheetRows,
		})
	}

	return sheets, nil
}

// InspectRows returns sheet metadata and up to sampleLimit rows per sheet.
func (h *XLSHandler) InspectRows(path string, sampleLimit int) ([]SheetInfo, map[string][][]string, error) {
	f, err := openXLSReader(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open xls file: %w", err)
	}

	wb, err := xls.OpenReader(f, "utf-8")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse xls: %w", err)
	}
	if wb == nil {
		return nil, nil, fmt.Errorf("failed to parse xls workbook: %s", path)
	}

	if sampleLimit <= 0 {
		sampleLimit = SheetSampleRows
	}

	numSheets := wb.NumSheets()
	var sheets []SheetInfo
	samples := make(map[string][][]string)

	for i := 0; i < numSheets; i++ {
		sheet := wb.GetSheet(i)
		if sheet == nil {
			continue
		}

		sheetRows := 0
		if int(sheet.MaxRow) > 0 || safeGetXLSRow(sheet, 0) != nil {
			sheetRows = int(sheet.MaxRow) + 1
		}

		var sample [][]string
		for r := 0; r < sheetRows && len(sample) < sampleLimit; r++ {
			row := safeGetXLSRow(sheet, r)
			cols := getXLSRowValues(row)
			sample = append(sample, cols)
		}

		samples[sheet.Name] = sample
		_, headers := FindHeaderRow(sample)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}

		sheets = append(sheets, SheetInfo{
			Index:    i,
			Name:     sheet.Name,
			Columns:  headers,
			Headers:  headers,
			RowCount: sheetRows,
		})
	}

	return sheets, samples, nil
}

// ProcessToXLSX reads sheets from an .xls workbook at path, anonymizes sensitive PII cells,
// and streams the result into an Excel (.xlsx) file written to w, returning a populated DepMap.
func (h *XLSHandler) ProcessToXLSX(ctx context.Context, path string, w io.Writer, options map[string]interface{}) (*depmap.DepMap, error) {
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

	f, err := openXLSReader(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open xls file: %w", err)
	}

	wb, err := xls.OpenReader(f, "utf-8")
	if err != nil {
		return nil, fmt.Errorf("failed to parse xls: %w", err)
	}
	if wb == nil {
		return nil, fmt.Errorf("failed to parse xls workbook: %s", path)
	}

	numSheets := wb.NumSheets()
	if numSheets == 0 {
		return nil, errors.New("xls workbook has no sheets")
	}

	var targetSheets []*xls.WorkSheet
	if targetSheetName, ok := options["sheet"].(string); ok && targetSheetName != "" {
		for i := 0; i < numSheets; i++ {
			if s := wb.GetSheet(i); s != nil && s.Name == targetSheetName {
				targetSheets = []*xls.WorkSheet{s}
				break
			}
		}
		if len(targetSheets) == 0 {
			return nil, fmt.Errorf("sheet %q not found in workbook", targetSheetName)
		}
	} else {
		for i := 0; i < numSheets; i++ {
			if s := wb.GetSheet(i); s != nil {
				targetSheets = append(targetSheets, s)
			}
		}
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

	// Sheets go through the shared pipeline: parallel free-text search and
	// parallel compression straight into the output, as for XLSX and XLSB.
	for sheetIdx, sheet := range targetSheets {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		sheetName := sheet.Name
		if sheetName == "" {
			sheetName = fmt.Sprintf("Sheet%d", sheetIdx+1)
		}
		if err := addOutputSheet(outFile, sheetIdx, sheetName); err != nil {
			return nil, err
		}

		src := newXLSSheetSource(sheet)
		sample := src.sample(SheetSampleRows)
		headerRowIndex, headers := FindHeaderRow(sample)
		if len(headers) > 0 {
			headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
		}
		err := (&sheetJob{
			src: src, name: sheetName, sample: sample, headers: headers, dataStart: headerRowIndex + 1, options: options,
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
func (h *XLSHandler) ForEachColumnValue(ctx context.Context, path, sheetName string, colIndex int, fn func(string) error) error {
	if colIndex < 1 {
		return fmt.Errorf("invalid column index: %d", colIndex)
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	f, err := openXLSReader(path)
	if err != nil {
		return fmt.Errorf("failed to open xls file: %w", err)
	}

	wb, err := xls.OpenReader(f, "utf-8")
	if err != nil {
		return fmt.Errorf("failed to parse xls: %w", err)
	}
	if wb == nil {
		return fmt.Errorf("failed to parse xls workbook: %s", path)
	}

	numSheets := wb.NumSheets()
	if numSheets == 0 {
		return nil
	}

	var target *xls.WorkSheet
	for i := 0; i < numSheets; i++ {
		s := wb.GetSheet(i)
		if s == nil {
			continue
		}
		if sheetName == "" {
			target = s
			break
		}
		if s.Name == sheetName {
			target = s
			break
		}
	}
	if target == nil {
		if sheetName != "" {
			return fmt.Errorf("sheet %q not found in workbook", sheetName)
		}
		return nil
	}

	sheetRows := 0
	if int(target.MaxRow) > 0 || safeGetXLSRow(target, 0) != nil {
		sheetRows = int(target.MaxRow) + 1
	}

	var sample [][]string
	for r := 0; r < sheetRows && len(sample) < SheetSampleRows; r++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		sample = append(sample, getXLSRowValues(safeGetXLSRow(target, r)))
	}
	if len(sample) == 0 {
		return nil
	}

	bounds := DetectHeaderBounds(sample, nil)
	col0 := colIndex - 1
	for r := bounds.DataStartIdx; r < sheetRows; r++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		cols := getXLSRowValues(safeGetXLSRow(target, r))
		if col0 < len(cols) && strings.TrimSpace(cols[col0]) != "" {
			if err := fn(cols[col0]); err != nil {
				return err
			}
		}
	}
	return nil
}

// ForEachSheetDataRow resolves headers/sample on sheetName and streams all data rows in order.
func (h *XLSHandler) ForEachSheetDataRow(
	ctx context.Context,
	path, sheetName string,
	onHeader SheetHeaderFunc,
	onRow func(row []string) error,
) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	f, err := openXLSReader(path)
	if err != nil {
		return fmt.Errorf("failed to open xls file: %w", err)
	}

	wb, err := xls.OpenReader(f, "utf-8")
	if err != nil {
		return fmt.Errorf("failed to parse xls: %w", err)
	}
	if wb == nil {
		return fmt.Errorf("failed to parse xls workbook: %s", path)
	}

	numSheets := wb.NumSheets()
	if numSheets == 0 {
		return nil
	}

	var target *xls.WorkSheet
	for i := 0; i < numSheets; i++ {
		s := wb.GetSheet(i)
		if s == nil {
			continue
		}
		if sheetName == "" || s.Name == sheetName {
			target = s
			break
		}
	}
	if target == nil {
		if sheetName != "" {
			return fmt.Errorf("sheet %q not found in workbook", sheetName)
		}
		return nil
	}

	sheetRows := 0
	if int(target.MaxRow) > 0 || safeGetXLSRow(target, 0) != nil {
		sheetRows = int(target.MaxRow) + 1
	}
	var sample [][]string
	for r := 0; r < sheetRows && len(sample) < SheetSampleRows; r++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		sample = append(sample, getXLSRowValues(safeGetXLSRow(target, r)))
	}
	if len(sample) == 0 {
		return nil
	}

	bounds := DetectHeaderBounds(sample, nil)
	headers := BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	var sampleData [][]string
	if bounds.DataStartIdx < len(sample) {
		sampleData = sample[bounds.DataStartIdx:]
	}
	if onHeader != nil {
		if err := onHeader(headers, sampleData, sample[:min(bounds.DataStartIdx, len(sample))]); err != nil {
			return err
		}
	}
	if onRow == nil {
		return nil
	}
	for r := bounds.DataStartIdx; r < sheetRows; r++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err := onRow(getXLSRowValues(safeGetXLSRow(target, r))); err != nil {
			return err
		}
	}
	return nil
}
