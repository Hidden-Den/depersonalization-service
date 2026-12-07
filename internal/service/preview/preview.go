package preview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/detector"
	"dep_service/pkg/formats"
)

const (
	defaultSalt  = "152fz-secure-salt"
	defaultLimit = 20
	maxLimit     = 100
)

// PreviewService provides row-level preview and dynamic pagination for tabular files.
type PreviewService struct{}

// New creates a new PreviewService instance.
func New() *PreviewService {
	return &PreviewService{}
}

// GetSheetRows fetches a paginated window of rows for a specific sheet in a workbook or tabular file.
// It replaces personal data with semantic tokens while respecting disabledCols (1-based column indices).
func (s *PreviewService) GetSheetRows(ctx context.Context, path, sheetName string, offset, limit int, salt string, disabledCols []int) ([]domain.PreviewRow, error) {
	return s.GetSheetRowsWithModes(ctx, path, sheetName, offset, limit, salt, disabledCols, nil)
}

// GetSheetRowsWithModes fetches a paginated window of rows for a specific sheet,
// applying both disabledCols and manual freeTextCols (1-based column indices).
func (s *PreviewService) GetSheetRowsWithModes(ctx context.Context, path, sheetName string, offset, limit int, salt string, disabledCols, freeTextCols []int) ([]domain.PreviewRow, error) {
	return s.GetSheetRowsWithOptions(ctx, path, sheetName, offset, limit, salt, domain.PreviewOptions{
		DisabledCols: disabledCols,
		FreeTextCols: freeTextCols,
	})
}

// GetSheetRowsWithOptions fetches a paginated window of rows for a specific sheet,
// applying disabledCols, manual freeTextCols, and per-column free-text category exclusions.
func (s *PreviewService) GetSheetRowsWithOptions(ctx context.Context, path, sheetName string, offset, limit int, salt string, opts domain.PreviewOptions) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if strings.TrimSpace(path) == "" {
		return nil, errors.New("file path cannot be empty")
	}

	stat, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("file not found: %w", err)
	}
	if stat.IsDir() {
		return nil, fmt.Errorf("%w: path is a directory", domain.ErrUnsupportedFormat)
	}

	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if offset < 0 {
		offset = 0
	}
	if strings.TrimSpace(salt) == "" {
		salt = defaultSalt
	}

	exclusions := normalizeColumnExclusions(opts.FreeTextExclusions)

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".csv", ".tsv":
		return getCSVRows(ctx, path, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	case ".xlsx", ".xlsm", ".xltx", ".xltm":
		return getXLSXRowsForSheet(ctx, path, sheetName, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	case ".xls":
		return getXLSRowsForSheet(ctx, path, sheetName, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	case ".xlsb":
		return getXLSBRowsForSheet(ctx, path, sheetName, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	case ".ods", ".xods":
		return getODSRowsForSheet(ctx, path, sheetName, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	default:
		return nil, fmt.Errorf("%w: динамическая подгрузка строк поддерживается только для таблиц: %s", domain.ErrUnsupportedFormat, ext)
	}
}

func normalizeColumnExclusions(raw map[int][]string) map[int]map[string]bool {
	if len(raw) == 0 {
		return nil
	}
	return formats.FreeTextExclusions("", map[string]interface{}{
		"free_text_exclusions_by_sheet": map[string]map[int][]string{
			"": raw,
		},
	})
}

func applyFreeTextModes(sheetName string, colTypes []formats.ColumnType, freeTextCols []int) {
	if len(freeTextCols) == 0 {
		return
	}
	colModes := make(map[int]string, len(freeTextCols))
	for _, col := range freeTextCols {
		colModes[col] = "free_text"
	}
	formats.ApplyColumnModes(sheetName, colTypes, map[string]interface{}{
		"column_modes_by_sheet": map[string]map[int]string{
			sheetName: colModes,
		},
	})
}

func previewCellValue(ts *anonymizer.TokenSession, ct formats.ColumnType, val string, excluded map[string]bool, idx *detector.PersonIndex) string {
	res, _ := formats.ApplyCellExcludingInContext(ts, ct, val, nil, excluded, idx)
	return res
}

func getXLSXRowsForSheet(ctx context.Context, path string, targetSheet string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	xl, err := excelize.OpenFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open xlsx file: %w", err)
	}
	defer xl.Close()

	sheets := xl.GetSheetList()
	if len(sheets) == 0 {
		return nil, errors.New("xlsx file has no sheets")
	}

	sheetName := sheets[0]
	if targetSheet != "" {
		for _, s := range sheets {
			if s == targetSheet {
				sheetName = s
				break
			}
		}
	}

	// Sample top rows to find header
	sampleIter, err := xl.Rows(sheetName)
	if err != nil {
		return nil, fmt.Errorf("failed to read rows: %w", err)
	}
	var sample [][]string
	for sampleIter.Next() && len(sample) < 40 {
		if ctx != nil && ctx.Err() != nil {
			_ = sampleIter.Close()
			return nil, ctx.Err()
		}
		cols, err := sampleIter.Columns()
		if err != nil {
			break
		}
		sample = append(sample, cols)
	}
	_ = sampleIter.Close()

	if len(sample) == 0 {
		return nil, nil
	}

	merges := formats.ExtractMergeRanges(xl, sheetName, sample)
	bounds := formats.DetectHeaderBounds(sample, merges)
	headers := formats.BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, merges)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	var sampleData [][]string
	if bounds.DataStartIdx < len(sample) {
		sampleData = sample[bounds.DataStartIdx:]
	}
	colTypes, cached := formats.GetCachedSheetColumnTypes(path, sheetName)
	if !cached {
		colTypes, err = formats.ResolveSheetColumnTypes(ctx, sheetName, headers, sampleData, func(yield func([]string) bool) error {
			if len(sample) < 40 {
				return nil
			}
			scanIter, scanErr := xl.Rows(sheetName)
			if scanErr != nil {
				return fmt.Errorf("failed to scan rows: %w", scanErr)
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
			return scanIter.Error()
		}, nil, nil)
		if err != nil {
			return nil, err
		}
		formats.SetCachedSheetColumnTypes(path, sheetName, colTypes)
	}
	applyFreeTextModes(sheetName, colTypes, freeTextCols)

	disabledMap := make(map[int]bool, len(disabledCols))
	for _, col := range disabledCols {
		disabledMap[col] = true
	}

	ts := anonymizer.NewTokenSession(salt)

	var personIdx *detector.PersonIndex
	if formats.SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, nil) {
		personIdx = detector.NewPersonIndex()
		for i := bounds.DataStartIdx; i < len(sample); i++ {
			formats.IndexSheetRow(personIdx, colTypes, disabledMap, sample[i])
		}
		if len(sample) >= 40 {
			if idxIter, err := xl.Rows(sheetName); err == nil {
				idxRow := 0
				for idxIter.Next() {
					if ctx != nil && ctx.Err() != nil {
						_ = idxIter.Close()
						return nil, ctx.Err()
					}
					idxRow++
					if idxRow <= len(sample) {
						continue
					}
					if cols, err := idxIter.Columns(); err == nil {
						formats.IndexSheetRow(personIdx, colTypes, disabledMap, cols)
					}
				}
				_ = idxIter.Close()
			}
		}
	}

	rowsIter, err := xl.Rows(sheetName)
	if err != nil {
		return nil, fmt.Errorf("failed to iterate rows: %w", err)
	}
	defer rowsIter.Close()

	targetSkip := bounds.DataStartIdx + offset
	currentIdx := 0

	var result []domain.PreviewRow
	for rowsIter.Next() {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		currentIdx++
		if currentIdx <= targetSkip {
			if currentIdx > bounds.DataStartIdx {
				cols, err := rowsIter.Columns()
				if err == nil {
					for j := 0; j < len(headers) && j < len(cols); j++ {
						col1Based := j + 1
						if j < len(colTypes) && !disabledMap[col1Based] {
							ct := colTypes[j]
							if ct != formats.ColUnknown {
								_, _ = formats.ApplyCellExcludingInContext(ts, ct, cols[j], nil, exclusions[col1Based], personIdx)
							}
						}
					}
				}
			}
			continue
		}

		cols, err := rowsIter.Columns()
		if err != nil {
			break
		}

		before := make([]string, len(headers))
		after := make([]string, len(headers))
		for j := 0; j < len(headers); j++ {
			val := ""
			if j < len(cols) {
				val = cols[j]
			}
			before[j] = val
			var ct formats.ColumnType
			col1Based := j + 1
			if j < len(colTypes) && !disabledMap[col1Based] {
				ct = colTypes[j]
			}
			after[j] = previewCellValue(ts, ct, val, exclusions[col1Based], personIdx)
		}

		result = append(result, domain.PreviewRow{
			Index:  offset + len(result) + 1,
			Before: before,
			After:  after,
		})

		if len(result) >= limit {
			break
		}
	}

	return result, nil
}
func getCSVRows(ctx context.Context, path string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open csv file: %w", err)
	}
	defer file.Close()

	csvReader, comma, err := formats.NewEncodingAwareCSVReader(file, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to open csv reader: %w", err)
	}

	var sample [][]string
	for len(sample) < 40 {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rec, err := csvReader.Read()
		if err != nil {
			break
		}
		sample = append(sample, rec)
	}

	if len(sample) == 0 {
		return nil, nil
	}

	bounds := formats.DetectHeaderBounds(sample, nil)
	headers := formats.BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	var sampleData [][]string
	if bounds.DataStartIdx < len(sample) {
		sampleData = sample[bounds.DataStartIdx:]
	}
	colTypes, cached := formats.GetCachedSheetColumnTypes(path, "")
	if !cached {
		usedIter := false
		colTypes, err = formats.ResolveSheetColumnTypes(ctx, "", headers, sampleData, func(yield func([]string) bool) error {
			usedIter = true
			for {
				rec, readErr := csvReader.Read()
				if readErr != nil {
					break
				}
				if !yield(rec) {
					break
				}
			}
			return nil
		}, nil, nil)
		if err != nil {
			return nil, err
		}
		formats.SetCachedSheetColumnTypes(path, "", colTypes)
		if usedIter {
			if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
				return nil, fmt.Errorf("failed to seek csv file: %w", seekErr)
			}
			csvReader, _, err = formats.NewEncodingAwareCSVReader(file, comma)
			if err != nil {
				return nil, fmt.Errorf("failed to recreate csv reader: %w", err)
			}
			for i := 0; i < len(sample); i++ {
				if _, skipErr := csvReader.Read(); skipErr != nil {
					break
				}
			}
		}
	}
	applyFreeTextModes("", colTypes, freeTextCols)

	disabledMap := make(map[int]bool, len(disabledCols))
	for _, col := range disabledCols {
		disabledMap[col] = true
	}

	ts := anonymizer.NewTokenSession(salt)

	var personIdx *detector.PersonIndex
	if formats.SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, nil) {
		personIdx = detector.NewPersonIndex()
		for i := bounds.DataStartIdx; i < len(sample); i++ {
			formats.IndexSheetRow(personIdx, colTypes, disabledMap, sample[i])
		}
		for {
			if ctx != nil && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			rec, err := csvReader.Read()
			if err != nil {
				break
			}
			formats.IndexSheetRow(personIdx, colTypes, disabledMap, rec)
		}
	}

	// Seek back to start cleanly
	_, err = file.Seek(0, io.SeekStart)
	if err != nil {
		return nil, fmt.Errorf("failed to seek csv file: %w", err)
	}
	csvReader, _, err = formats.NewEncodingAwareCSVReader(file, comma)
	if err != nil {
		return nil, fmt.Errorf("failed to recreate csv reader: %w", err)
	}

	targetSkip := bounds.DataStartIdx + offset
	currentIdx := 0

	var result []domain.PreviewRow
	for {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rec, err := csvReader.Read()
		if err != nil {
			break
		}
		currentIdx++
		if currentIdx <= targetSkip {
			if currentIdx > bounds.DataStartIdx {
				for j := 0; j < len(headers) && j < len(rec); j++ {
					col1Based := j + 1
					if j < len(colTypes) && !disabledMap[col1Based] {
						ct := colTypes[j]
						if ct != formats.ColUnknown {
							_, _ = formats.ApplyCellExcludingInContext(ts, ct, rec[j], nil, exclusions[col1Based], personIdx)
						}
					}
				}
			}
			continue
		}

		before := make([]string, len(headers))
		after := make([]string, len(headers))
		for j := 0; j < len(headers); j++ {
			val := ""
			if j < len(rec) {
				val = rec[j]
			}
			before[j] = val
			var ct formats.ColumnType
			col1Based := j + 1
			if j < len(colTypes) && !disabledMap[col1Based] {
				ct = colTypes[j]
			}
			after[j] = previewCellValue(ts, ct, val, exclusions[col1Based], personIdx)
		}

		result = append(result, domain.PreviewRow{
			Index:  offset + len(result) + 1,
			Before: before,
			After:  after,
		})

		if len(result) >= limit {
			break
		}
	}

	return result, nil
}

var errStopDeepScan = errors.New("stop deep scan")

func resolveSheetColTypesForStream(
	ctx context.Context,
	path, sheetName string,
	sampleRows [][]string,
	streamFn func(onHeader func(headers []string, sampleData [][]string) error, onRow func(row []string) error) error,
) ([]formats.ColumnType, error) {
	if cached, ok := formats.GetCachedSheetColumnTypes(path, sheetName); ok {
		return cached, nil
	}
	if len(sampleRows) == 0 {
		return nil, nil
	}
	bounds := formats.DetectHeaderBounds(sampleRows, nil)
	headers := formats.BuildHierarchicalHeaders(sampleRows, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	var sampleData [][]string
	if bounds.DataStartIdx < len(sampleRows) {
		sampleData = sampleRows[bounds.DataStartIdx:]
	}
	colTypes, err := formats.ResolveSheetColumnTypes(ctx, sheetName, headers, sampleData, func(yield func([]string) bool) error {
		seenSample := 0
		sErr := streamFn(
			func(_ []string, _ [][]string) error { return nil },
			func(row []string) error {
				seenSample++
				if seenSample <= len(sampleData) {
					return nil
				}
				if !yield(row) {
					return errStopDeepScan
				}
				return nil
			},
		)
		if errors.Is(sErr, errStopDeepScan) {
			return nil
		}
		return sErr
	}, nil, nil)
	if err != nil {
		return nil, err
	}
	formats.SetCachedSheetColumnTypes(path, sheetName, colTypes)
	return colTypes, nil
}

func buildFullSheetPersonIndex(
	ctx context.Context,
	sheetName string,
	resolvedColTypes []formats.ColumnType,
	disabledCols, freeTextCols []int,
	exclusions map[int]map[string]bool,
	streamFn func(onHeader func(headers []string, sampleData [][]string) error, onRow func(row []string) error) error,
) (*detector.PersonIndex, error) {
	disabledMap := make(map[int]bool, len(disabledCols))
	for _, col := range disabledCols {
		disabledMap[col] = true
	}
	var (
		colTypes  []formats.ColumnType
		personIdx *detector.PersonIndex
	)
	err := streamFn(
		func(headers []string, sampleData [][]string) error {
			if len(resolvedColTypes) > 0 {
				colTypes = make([]formats.ColumnType, len(resolvedColTypes))
				copy(colTypes, resolvedColTypes)
			} else {
				colTypes = formats.ResolveColumnTypesWithSamples(headers, sampleData, nil)
			}
			applyFreeTextModes(sheetName, colTypes, freeTextCols)
			if formats.SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, nil) {
				personIdx = detector.NewPersonIndex()
			}
			return nil
		},
		func(row []string) error {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if personIdx != nil {
				formats.IndexSheetRow(personIdx, colTypes, disabledMap, row)
			}
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	return personIdx, nil
}

func getXLSRowsForSheet(ctx context.Context, path, targetSheet string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	handler := formats.NewXLSHandler(nil)
	fetchLimit := offset + limit + 100
	sheets, samples, err := handler.InspectRows(path, fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect xls: %w", err)
	}
	if len(sheets) == 0 {
		return nil, errors.New("xls file has no sheets")
	}

	sheetName := sheets[0].Name
	if targetSheet != "" {
		for _, s := range sheets {
			if s.Name == targetSheet {
				sheetName = s.Name
				break
			}
		}
	}

	streamFn := func(onHeader func([]string, [][]string) error, onRow func([]string) error) error {
		return handler.ForEachSheetDataRow(ctx, path, sheetName, onHeader, onRow)
	}
	colTypes, err := resolveSheetColTypesForStream(ctx, path, sheetName, samples[sheetName], streamFn)
	if err != nil {
		return nil, err
	}
	personIdx, err := buildFullSheetPersonIndex(ctx, sheetName, colTypes, disabledCols, freeTextCols, exclusions, streamFn)
	if err != nil {
		return nil, err
	}

	return paginateSampleRows(sheetName, samples[sheetName], colTypes, offset, limit, salt, disabledCols, freeTextCols, exclusions, personIdx)
}

func getXLSBRowsForSheet(ctx context.Context, path, targetSheet string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	handler := formats.NewXLSBHandler(nil)
	fetchLimit := offset + limit + 100
	sheets, samples, err := handler.InspectRows(path, fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect xlsb: %w", err)
	}
	if len(sheets) == 0 {
		return nil, errors.New("xlsb file has no sheets")
	}

	sheetName := sheets[0].Name
	if targetSheet != "" {
		for _, s := range sheets {
			if s.Name == targetSheet {
				sheetName = s.Name
				break
			}
		}
	}

	streamFn := func(onHeader func([]string, [][]string) error, onRow func([]string) error) error {
		return handler.ForEachSheetDataRow(ctx, path, sheetName, onHeader, onRow)
	}
	colTypes, err := resolveSheetColTypesForStream(ctx, path, sheetName, samples[sheetName], streamFn)
	if err != nil {
		return nil, err
	}
	personIdx, err := buildFullSheetPersonIndex(ctx, sheetName, colTypes, disabledCols, freeTextCols, exclusions, streamFn)
	if err != nil {
		return nil, err
	}

	return paginateSampleRows(sheetName, samples[sheetName], colTypes, offset, limit, salt, disabledCols, freeTextCols, exclusions, personIdx)
}

func getODSRowsForSheet(ctx context.Context, path, targetSheet string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open ods file: %w", err)
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to stat ods file: %w", err)
	}

	handler := formats.NewODSHandler(nil)
	fetchLimit := offset + limit + 100
	sheets, samples, err := handler.InspectRows(f, stat.Size(), fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect ods: %w", err)
	}
	if len(sheets) == 0 {
		return nil, errors.New("ods file has no sheets")
	}

	sheetName := sheets[0].Name
	if targetSheet != "" {
		for _, s := range sheets {
			if s.Name == targetSheet {
				sheetName = s.Name
				break
			}
		}
	}

	streamFn := func(onHeader func([]string, [][]string) error, onRow func([]string) error) error {
		return handler.ForEachSheetDataRow(ctx, f, stat.Size(), sheetName, onHeader, onRow)
	}
	colTypes, err := resolveSheetColTypesForStream(ctx, path, sheetName, samples[sheetName], streamFn)
	if err != nil {
		return nil, err
	}
	personIdx, err := buildFullSheetPersonIndex(ctx, sheetName, colTypes, disabledCols, freeTextCols, exclusions, streamFn)
	if err != nil {
		return nil, err
	}

	return paginateSampleRows(sheetName, samples[sheetName], colTypes, offset, limit, salt, disabledCols, freeTextCols, exclusions, personIdx)
}

func paginateSampleRows(sheetName string, sampleRows [][]string, resolvedColTypes []formats.ColumnType, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool, personIdx *detector.PersonIndex) ([]domain.PreviewRow, error) {
	if len(sampleRows) == 0 {
		return nil, nil
	}

	bounds := formats.DetectHeaderBounds(sampleRows, nil)
	headers := formats.BuildHierarchicalHeaders(sampleRows, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	var sampleData [][]string
	if bounds.DataStartIdx < len(sampleRows) {
		sampleData = sampleRows[bounds.DataStartIdx:]
	}
	var colTypes []formats.ColumnType
	if len(resolvedColTypes) > 0 {
		colTypes = make([]formats.ColumnType, len(resolvedColTypes))
		copy(colTypes, resolvedColTypes)
	} else {
		colTypes = formats.ResolveColumnTypesWithSamples(headers, sampleData, nil)
	}
	applyFreeTextModes(sheetName, colTypes, freeTextCols)

	disabledMap := make(map[int]bool, len(disabledCols))
	for _, col := range disabledCols {
		disabledMap[col] = true
	}

	ts := anonymizer.NewTokenSession(salt)
	startRow := bounds.DataStartIdx + offset

	// Warm the token session with skipped rows so token numbering matches the full file.
	for r := bounds.DataStartIdx; r < startRow && r < len(sampleRows); r++ {
		cols := sampleRows[r]
		for j := 0; j < len(headers) && j < len(cols); j++ {
			col1Based := j + 1
			if j < len(colTypes) && !disabledMap[col1Based] {
				ct := colTypes[j]
				if ct != formats.ColUnknown {
					_, _ = formats.ApplyCellExcludingInContext(ts, ct, cols[j], nil, exclusions[col1Based], personIdx)
				}
			}
		}
	}

	var result []domain.PreviewRow
	for r := startRow; r < len(sampleRows) && len(result) < limit; r++ {
		cols := sampleRows[r]
		before := make([]string, len(headers))
		after := make([]string, len(headers))
		for j := 0; j < len(headers); j++ {
			val := ""
			if j < len(cols) {
				val = cols[j]
			}
			before[j] = val
			var ct formats.ColumnType
			col1Based := j + 1
			if j < len(colTypes) && !disabledMap[col1Based] {
				ct = colTypes[j]
			}
			after[j] = previewCellValue(ts, ct, val, exclusions[col1Based], personIdx)
		}

		result = append(result, domain.PreviewRow{
			Index:  offset + len(result) + 1,
			Before: before,
			After:  after,
		})
	}

	return result, nil
}

// GetFreeTextCategories scans every data row of the 1-based column colIndex in sheetName
// and returns detected PII categories with fragment counts sorted descending by count.
func (s *PreviewService) GetFreeTextCategories(ctx context.Context, path, sheetName string, colIndex int) ([]domain.CategoryCount, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("file path cannot be empty")
	}
	if colIndex < 1 {
		return nil, fmt.Errorf("invalid column index: %d", colIndex)
	}

	stat, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("file not found: %w", err)
	}
	if stat.IsDir() {
		return nil, fmt.Errorf("%w: path is a directory", domain.ErrUnsupportedFormat)
	}

	personIdx := detector.NewPersonIndex()
	counts := make(map[string]int)
	countCell := func(val string) error {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		for _, m := range formats.FindFreeTextMatchesInContext(val, personIdx) {
			if key := formats.NormalizeCategoryKey(string(m.EntityType)); key != "" {
				counts[key]++
			}
		}
		return nil
	}

	col0 := colIndex - 1
	indexViaStream := func(streamFn func(onHeader func([]string, [][]string) error, onRow func([]string) error) error) error {
		var colTypes []formats.ColumnType
		return streamFn(
			func(headers []string, sampleData [][]string) error {
				colTypes = formats.ResolveColumnTypesWithSamples(headers, sampleData, nil)
				for len(colTypes) <= col0 {
					colTypes = append(colTypes, formats.ColUnknown)
				}
				colTypes[col0] = formats.ColFreeText
				return nil
			},
			func(row []string) error {
				if ctx != nil && ctx.Err() != nil {
					return ctx.Err()
				}
				formats.IndexSheetRow(personIdx, colTypes, nil, row)
				return nil
			},
		)
	}

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".csv", ".tsv":
		if err = scanCSVColumn(ctx, path, colIndex, personIdx, nil); err != nil {
			return nil, err
		}
		err = scanCSVColumn(ctx, path, colIndex, nil, countCell)
	case ".xlsx", ".xlsm", ".xltx", ".xltm":
		if err = scanXLSXColumn(ctx, path, sheetName, colIndex, personIdx, nil); err != nil {
			return nil, err
		}
		err = scanXLSXColumn(ctx, path, sheetName, colIndex, nil, countCell)
	case ".xls":
		hXLS := formats.NewXLSHandler(nil)
		if err = indexViaStream(func(oh func([]string, [][]string) error, or func([]string) error) error {
			return hXLS.ForEachSheetDataRow(ctx, path, sheetName, oh, or)
		}); err != nil {
			return nil, err
		}
		err = hXLS.ForEachColumnValue(ctx, path, sheetName, colIndex, countCell)
	case ".xlsb":
		hXLSB := formats.NewXLSBHandler(nil)
		if err = indexViaStream(func(oh func([]string, [][]string) error, or func([]string) error) error {
			return hXLSB.ForEachSheetDataRow(ctx, path, sheetName, oh, or)
		}); err != nil {
			return nil, err
		}
		err = hXLSB.ForEachColumnValue(ctx, path, sheetName, colIndex, countCell)
	case ".ods", ".xods":
		f, openErr := os.Open(path)
		if openErr != nil {
			return nil, fmt.Errorf("failed to open ods file: %w", openErr)
		}
		defer f.Close()
		hODS := formats.NewODSHandler(nil)
		if err = indexViaStream(func(oh func([]string, [][]string) error, or func([]string) error) error {
			return hODS.ForEachSheetDataRow(ctx, f, stat.Size(), sheetName, oh, or)
		}); err != nil {
			return nil, err
		}
		err = hODS.ForEachColumnValue(ctx, f, stat.Size(), sheetName, colIndex, countCell)
	default:
		return nil, fmt.Errorf("%w: подсчёт категорий поддерживается только для таблиц: %s", domain.ErrUnsupportedFormat, ext)
	}
	if err != nil {
		return nil, err
	}

	result := make([]domain.CategoryCount, 0, len(counts))
	for k, c := range counts {
		result = append(result, domain.CategoryCount{Type: k, Count: c})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Count != result[j].Count {
			return result[i].Count > result[j].Count
		}
		return result[i].Type < result[j].Type
	})
	return result, nil
}

func resolveScanColumnTypes(headers []string, sample [][]string, dataStart int, col0 int) []formats.ColumnType {
	var sampleData [][]string
	if dataStart < len(sample) {
		sampleData = sample[dataStart:]
	}
	colTypes := formats.ResolveColumnTypesWithSamples(headers, sampleData, nil)
	for len(colTypes) <= col0 {
		colTypes = append(colTypes, formats.ColUnknown)
	}
	colTypes[col0] = formats.ColFreeText
	return colTypes
}

func scanCSVColumn(ctx context.Context, path string, colIndex int, personIdx *detector.PersonIndex, fn func(string) error) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("failed to open csv file: %w", err)
	}
	defer file.Close()

	csvReader, _, err := formats.NewEncodingAwareCSVReader(file, 0)
	if err != nil {
		return fmt.Errorf("failed to open csv reader: %w", err)
	}

	var sample [][]string
	for len(sample) < 40 {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		rec, err := csvReader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("failed to read csv rows: %w", err)
		}
		sample = append(sample, rec)
	}
	if len(sample) == 0 {
		return nil
	}

	bounds := formats.DetectHeaderBounds(sample, nil)
	headers := formats.BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	col0 := colIndex - 1
	colTypes := resolveScanColumnTypes(headers, sample, bounds.DataStartIdx, col0)

	for r := bounds.DataStartIdx; r < len(sample); r++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		formats.IndexSheetRow(personIdx, colTypes, nil, sample[r])
		if fn != nil && col0 < len(sample[r]) && strings.TrimSpace(sample[r][col0]) != "" {
			if err := fn(sample[r][col0]); err != nil {
				return err
			}
		}
	}

	for {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		rec, err := csvReader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("failed to read csv row: %w", err)
		}
		formats.IndexSheetRow(personIdx, colTypes, nil, rec)
		if fn != nil && col0 < len(rec) && strings.TrimSpace(rec[col0]) != "" {
			if err := fn(rec[col0]); err != nil {
				return err
			}
		}
	}
	return nil
}

func scanXLSXColumn(ctx context.Context, path, targetSheet string, colIndex int, personIdx *detector.PersonIndex, fn func(string) error) error {
	xl, err := excelize.OpenFile(path)
	if err != nil {
		return fmt.Errorf("failed to open xlsx file: %w", err)
	}
	defer xl.Close()

	sheets := xl.GetSheetList()
	if len(sheets) == 0 {
		return errors.New("xlsx file has no sheets")
	}

	sheetName := sheets[0]
	if targetSheet != "" {
		for _, s := range sheets {
			if s == targetSheet {
				sheetName = s
				break
			}
		}
	}

	sampleIter, err := xl.Rows(sheetName)
	if err != nil {
		return fmt.Errorf("failed to read rows: %w", err)
	}
	var sample [][]string
	for sampleIter.Next() && len(sample) < 40 {
		if ctx != nil && ctx.Err() != nil {
			_ = sampleIter.Close()
			return ctx.Err()
		}
		cols, err := sampleIter.Columns()
		if err != nil {
			_ = sampleIter.Close()
			return fmt.Errorf("failed to read columns in sheet %s: %w", sheetName, err)
		}
		sample = append(sample, cols)
	}
	if err := sampleIter.Error(); err != nil {
		_ = sampleIter.Close()
		return fmt.Errorf("failed to read rows in sheet %s: %w", sheetName, err)
	}
	_ = sampleIter.Close()

	if len(sample) == 0 {
		return nil
	}

	merges := formats.ExtractMergeRanges(xl, sheetName, sample)
	bounds := formats.DetectHeaderBounds(sample, merges)
	headers := formats.BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, merges)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	col0 := colIndex - 1
	colTypes := resolveScanColumnTypes(headers, sample, bounds.DataStartIdx, col0)

	for r := bounds.DataStartIdx; r < len(sample); r++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		formats.IndexSheetRow(personIdx, colTypes, nil, sample[r])
		if fn != nil && col0 < len(sample[r]) && strings.TrimSpace(sample[r][col0]) != "" {
			if err := fn(sample[r][col0]); err != nil {
				return err
			}
		}
	}

	if len(sample) < 40 {
		return nil
	}

	rowsIter, err := xl.Rows(sheetName)
	if err != nil {
		return fmt.Errorf("failed to iterate rows: %w", err)
	}
	defer rowsIter.Close()

	rowIdx := 0
	for rowsIter.Next() {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		rowIdx++
		if rowIdx <= len(sample) {
			continue
		}
		cols, err := rowsIter.Columns()
		if err != nil {
			return fmt.Errorf("failed to read columns in sheet %s: %w", sheetName, err)
		}
		formats.IndexSheetRow(personIdx, colTypes, nil, cols)
		if fn != nil && col0 < len(cols) && strings.TrimSpace(cols[col0]) != "" {
			if err := fn(cols[col0]); err != nil {
				return err
			}
		}
	}
	return rowsIter.Error()
}
