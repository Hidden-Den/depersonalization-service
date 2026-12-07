package preview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/detector"
	"dep_service/pkg/formats"
)

const (
	defaultSalt          = "152fz-secure-salt"
	defaultLimit         = 20
	maxLimit             = 100
	maxPersonCachePerDoc = 16
)

type personIndexCacheKey struct {
	path            string
	size            int64
	modTimeUnixNano int64
	sheetName       string
	disabledCols    string
	colSig          string
}

// PreviewService provides row-level preview and dynamic pagination for tabular files.
type PreviewService struct {
	mu                    sync.Mutex
	cacheGen              uint64
	cachedPath            string
	cachedSize            int64
	cachedModTimeUnixNano int64
	personCache           map[personIndexCacheKey]*detector.PersonIndex
}

// New creates a new PreviewService instance.
func New() *PreviewService {
	return &PreviewService{}
}

// ClearCache removes all cached PersonIndex entries from memory.
// Safe to call concurrently and on nil receiver.
func (s *PreviewService) ClearCache() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cacheGen++
	s.cachedPath = ""
	s.cachedSize = 0
	s.cachedModTimeUnixNano = 0
	s.personCache = nil
	s.mu.Unlock()
}

func (s *PreviewService) isSameCachedFileLocked(cleanPath string, size, modNano int64) bool {
	if s.cachedPath == "" {
		return true
	}
	return s.cachedPath == cleanPath && s.cachedSize == size && s.cachedModTimeUnixNano == modNano
}

func (s *PreviewService) evictIfFileChanged(cleanPath string, stat os.FileInfo) {
	if s == nil || stat == nil {
		return
	}
	size := stat.Size()
	modNano := stat.ModTime().UnixNano()
	s.mu.Lock()
	if !s.isSameCachedFileLocked(cleanPath, size, modNano) {
		s.cacheGen++
		s.cachedPath = ""
		s.cachedSize = 0
		s.cachedModTimeUnixNano = 0
		s.personCache = nil
	}
	s.mu.Unlock()
}

func (s *PreviewService) getOrBuildPersonIndex(
	ctx context.Context,
	key personIndexCacheKey,
	buildFn func(context.Context) (*detector.PersonIndex, error),
) (*detector.PersonIndex, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	s.mu.Lock()
	if !s.isSameCachedFileLocked(key.path, key.size, key.modTimeUnixNano) {
		s.cacheGen++
		s.cachedPath = ""
		s.cachedSize = 0
		s.cachedModTimeUnixNano = 0
		s.personCache = nil
	}
	if idx, ok := s.personCache[key]; ok {
		s.mu.Unlock()
		return idx, nil
	}
	gen := s.cacheGen
	s.mu.Unlock()

	idx, err := buildFn(ctx)
	if err != nil {
		return nil, err
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	s.mu.Lock()
	if s.cacheGen == gen && s.isSameCachedFileLocked(key.path, key.size, key.modTimeUnixNano) {
		if s.personCache == nil {
			s.personCache = make(map[personIndexCacheKey]*detector.PersonIndex)
		} else if _, exists := s.personCache[key]; !exists && len(s.personCache) >= maxPersonCachePerDoc {
			for k := range s.personCache {
				delete(s.personCache, k)
				break
			}
		}
		s.cachedPath = key.path
		s.cachedSize = key.size
		s.cachedModTimeUnixNano = key.modTimeUnixNano
		s.personCache[key] = idx
	}
	s.mu.Unlock()

	return idx, nil
}

func canonicalDisabledColsKey(disabledCols []int) string {
	if len(disabledCols) == 0 {
		return ""
	}
	cp := make([]int, len(disabledCols))
	copy(cp, disabledCols)
	sort.Ints(cp)
	var b strings.Builder
	prev := 0
	for i, c := range cp {
		if i > 0 && c == prev {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(c))
		prev = c
	}
	return b.String()
}

func canonicalPersonColSig(colTypes []formats.ColumnType) string {
	var b strings.Builder
	for i, ct := range colTypes {
		switch ct {
		case formats.ColFIO, formats.ColLastName, formats.ColFreeText:
			if b.Len() > 0 {
				b.WriteByte(',')
			}
			b.WriteString(strconv.Itoa(i))
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(int(ct)))
		}
	}
	return b.String()
}

func makePersonIndexCacheKey(path string, stat os.FileInfo, sheetName string, disabledCols []int, colTypes []formats.ColumnType) personIndexCacheKey {
	return personIndexCacheKey{
		path:            filepath.Clean(path),
		size:            stat.Size(),
		modTimeUnixNano: stat.ModTime().UnixNano(),
		sheetName:       sheetName,
		disabledCols:    canonicalDisabledColsKey(disabledCols),
		colSig:          canonicalPersonColSig(colTypes),
	}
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
	s.evictIfFileChanged(filepath.Clean(path), stat)

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".csv", ".tsv":
		return s.getCSVRows(ctx, path, stat, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	case ".xlsx", ".xlsm", ".xltx", ".xltm":
		return s.getXLSXRowsForSheet(ctx, path, stat, sheetName, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	case ".xls":
		return s.getXLSRowsForSheet(ctx, path, stat, sheetName, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	case ".xlsb":
		return s.getXLSBRowsForSheet(ctx, path, stat, sheetName, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
	case ".ods", ".xods":
		return s.getODSRowsForSheet(ctx, path, stat, sheetName, offset, limit, salt, opts.DisabledCols, opts.FreeTextCols, exclusions)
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

func (s *PreviewService) getXLSXRowsForSheet(ctx context.Context, path string, stat os.FileInfo, targetSheet string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	xl, err := formats.OpenXLSX(path)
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
	// Close reports an error that cut the sample short.
	if err := sampleIter.Close(); err != nil {
		return nil, fmt.Errorf("failed to read rows from sheet %s: %w", sheetName, err)
	}

	if len(sample) == 0 {
		return nil, nil
	}

	merges, err := formats.ExtractMergeRanges(xl, sheetName, sample)
	if err != nil {
		return nil, err
	}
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
			scanIter, scanErr := xl.RowsOf(sheetName, formats.UnknownColumns(sheetName, headers, sampleData, nil))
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
		key := makePersonIndexCacheKey(path, stat, sheetName, disabledCols, colTypes)
		personIdx, err = s.getOrBuildPersonIndex(ctx, key, func(ctx context.Context) (*detector.PersonIndex, error) {
			idx := detector.NewPersonIndex()
			for i := bounds.DataStartIdx; i < len(sample); i++ {
				if ctx != nil && ctx.Err() != nil {
					return nil, ctx.Err()
				}
				formats.IndexSheetRow(idx, colTypes, disabledMap, sample[i])
			}
			if len(sample) >= 40 {
				idxIter, iterErr := xl.RowsOf(sheetName, formats.PersonColumns(colTypes, disabledMap))
				if iterErr != nil {
					return nil, fmt.Errorf("failed to index xlsx rows: %w", iterErr)
				}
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
					cols, colErr := idxIter.Columns()
					if colErr != nil {
						_ = idxIter.Close()
						return nil, fmt.Errorf("failed to read xlsx index row: %w", colErr)
					}
					formats.IndexSheetRow(idx, colTypes, disabledMap, cols)
				}
				if iterErr := idxIter.Error(); iterErr != nil {
					_ = idxIter.Close()
					return nil, fmt.Errorf("failed to iterate xlsx index rows: %w", iterErr)
				}
				_ = idxIter.Close()
			}
			return idx, nil
		})
		if err != nil {
			return nil, err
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

	if err := rowsIter.Error(); err != nil {
		return nil, fmt.Errorf("failed to read rows from sheet %s: %w", sheetName, err)
	}
	return result, nil
}
func (s *PreviewService) getCSVRows(ctx context.Context, path string, stat os.FileInfo, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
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
		key := makePersonIndexCacheKey(path, stat, "", disabledCols, colTypes)
		personIdx, err = s.getOrBuildPersonIndex(ctx, key, func(ctx context.Context) (*detector.PersonIndex, error) {
			idx := detector.NewPersonIndex()
			for i := bounds.DataStartIdx; i < len(sample); i++ {
				if ctx != nil && ctx.Err() != nil {
					return nil, ctx.Err()
				}
				formats.IndexSheetRow(idx, colTypes, disabledMap, sample[i])
			}
			for {
				if ctx != nil && ctx.Err() != nil {
					return nil, ctx.Err()
				}
				rec, readErr := csvReader.Read()
				if readErr != nil {
					if errors.Is(readErr, io.EOF) {
						break
					}
					return nil, fmt.Errorf("failed to read csv row: %w", readErr)
				}
				formats.IndexSheetRow(idx, colTypes, disabledMap, rec)
			}
			return idx, nil
		})
		if err != nil {
			return nil, err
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

func (s *PreviewService) buildFullSheetPersonIndex(
	ctx context.Context,
	path string,
	stat os.FileInfo,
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
	if len(resolvedColTypes) > 0 {
		colTypes := make([]formats.ColumnType, len(resolvedColTypes))
		copy(colTypes, resolvedColTypes)
		applyFreeTextModes(sheetName, colTypes, freeTextCols)
		if !formats.SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, nil) {
			return nil, nil
		}
		key := makePersonIndexCacheKey(path, stat, sheetName, disabledCols, colTypes)
		return s.getOrBuildPersonIndex(ctx, key, func(ctx context.Context) (*detector.PersonIndex, error) {
			idx := detector.NewPersonIndex()
			err := streamFn(
				func(headers []string, sampleData [][]string) error {
					return nil
				},
				func(row []string) error {
					if ctx != nil && ctx.Err() != nil {
						return ctx.Err()
					}
					formats.IndexSheetRow(idx, colTypes, disabledMap, row)
					return nil
				},
			)
			if err != nil {
				return nil, err
			}
			return idx, nil
		})
	}

	var (
		colTypes  []formats.ColumnType
		personIdx *detector.PersonIndex
	)
	err := streamFn(
		func(headers []string, sampleData [][]string) error {
			colTypes = formats.ResolveColumnTypesWithSamples(headers, sampleData, nil)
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

func (s *PreviewService) getXLSRowsForSheet(ctx context.Context, path string, stat os.FileInfo, targetSheet string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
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
	colTypes, err := formats.ResolveSheetTypesViaStream(ctx, path, sheetName, samples[sheetName], streamFn)
	if err != nil {
		return nil, err
	}
	personIdx, err := s.buildFullSheetPersonIndex(ctx, path, stat, sheetName, colTypes, disabledCols, freeTextCols, exclusions, streamFn)
	if err != nil {
		return nil, err
	}

	return paginateSampleRows(sheetName, samples[sheetName], colTypes, offset, limit, salt, disabledCols, freeTextCols, exclusions, personIdx)
}

func (s *PreviewService) getXLSBRowsForSheet(ctx context.Context, path string, stat os.FileInfo, targetSheet string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	handler := formats.NewXLSBHandler(nil)
	fetchLimit := offset + limit + 100
	sheetName, sample, err := handler.SampleSheet(path, targetSheet, fetchLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect xlsb: %w", err)
	}

	streamFn := func(onHeader func([]string, [][]string) error, onRow func([]string) error) error {
		return handler.ForEachSheetDataRow(ctx, path, sheetName, onHeader, onRow)
	}
	colTypes, err := formats.ResolveSheetTypesViaStream(ctx, path, sheetName, sample, streamFn)
	if err != nil {
		return nil, err
	}
	personIdx, err := s.buildFullSheetPersonIndex(ctx, path, stat, sheetName, colTypes, disabledCols, freeTextCols, exclusions, streamFn)
	if err != nil {
		return nil, err
	}

	return paginateSampleRows(sheetName, sample, colTypes, offset, limit, salt, disabledCols, freeTextCols, exclusions, personIdx)
}

func (s *PreviewService) getODSRowsForSheet(ctx context.Context, path string, stat os.FileInfo, targetSheet string, offset, limit int, salt string, disabledCols, freeTextCols []int, exclusions map[int]map[string]bool) ([]domain.PreviewRow, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open ods file: %w", err)
	}
	defer f.Close()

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
	colTypes, err := formats.ResolveSheetTypesViaStream(ctx, path, sheetName, samples[sheetName], streamFn)
	if err != nil {
		return nil, err
	}
	personIdx, err := s.buildFullSheetPersonIndex(ctx, path, stat, sheetName, colTypes, disabledCols, freeTextCols, exclusions, streamFn)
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

	s.evictIfFileChanged(filepath.Clean(path), stat)

	var personIdx *detector.PersonIndex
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
	forceFreeTextCol := func(base []formats.ColumnType) []formats.ColumnType {
		ct := make([]formats.ColumnType, len(base))
		copy(ct, base)
		for len(ct) <= col0 {
			ct = append(ct, formats.ColUnknown)
		}
		ct[col0] = formats.ColFreeText
		return ct
	}
	indexViaStream := func(resolvedSheet string, streamFn func(onHeader func([]string, [][]string) error, onRow func([]string) error) error) (*detector.PersonIndex, error) {
		if cachedCols, ok := formats.GetCachedSheetColumnTypes(path, resolvedSheet); ok && len(cachedCols) > 0 {
			colTypes := forceFreeTextCol(cachedCols)
			key := makePersonIndexCacheKey(path, stat, resolvedSheet, nil, colTypes)
			return s.getOrBuildPersonIndex(ctx, key, func(ctx context.Context) (*detector.PersonIndex, error) {
				idx := detector.NewPersonIndex()
				err := streamFn(
					func(headers []string, sampleData [][]string) error { return nil },
					func(row []string) error {
						if ctx != nil && ctx.Err() != nil {
							return ctx.Err()
						}
						formats.IndexSheetRow(idx, colTypes, nil, row)
						return nil
					},
				)
				if err != nil {
					return nil, err
				}
				return idx, nil
			})
		}

		idx := detector.NewPersonIndex()
		var colTypes []formats.ColumnType
		if err := streamFn(
			func(headers []string, sampleData [][]string) error {
				colTypes = forceFreeTextCol(formats.ResolveColumnTypesWithSamples(headers, sampleData, nil))
				return nil
			},
			func(row []string) error {
				if ctx != nil && ctx.Err() != nil {
					return ctx.Err()
				}
				formats.IndexSheetRow(idx, colTypes, nil, row)
				return nil
			},
		); err != nil {
			return nil, err
		}
		if len(colTypes) > 0 && (ctx == nil || ctx.Err() == nil) {
			key := makePersonIndexCacheKey(path, stat, resolvedSheet, nil, colTypes)
			return s.getOrBuildPersonIndex(ctx, key, func(context.Context) (*detector.PersonIndex, error) {
				return idx, nil
			})
		}
		return idx, nil
	}

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".csv", ".tsv":
		baseCols, ok := formats.GetCachedSheetColumnTypes(path, "")
		if !ok {
			baseCols, err = resolveCSVBaseColumnTypes(ctx, path)
			if err != nil {
				return nil, err
			}
		}
		if len(baseCols) > 0 {
			colTypes := forceFreeTextCol(baseCols)
			key := makePersonIndexCacheKey(path, stat, "", nil, colTypes)
			personIdx, err = s.getOrBuildPersonIndex(ctx, key, func(ctx context.Context) (*detector.PersonIndex, error) {
				idx := detector.NewPersonIndex()
				if err := scanCSVColumn(ctx, path, colIndex, colTypes, idx, nil); err != nil {
					return nil, err
				}
				return idx, nil
			})
			if err != nil {
				return nil, err
			}
		}
		err = scanCSVColumn(ctx, path, colIndex, nil, nil, countCell)
	case ".xlsx", ".xlsm", ".xltx", ".xltm":
		resolvedSheet, baseCols, ok, resErr := resolveXLSXSheetAndCachedTypes(ctx, path, sheetName)
		if resErr != nil {
			return nil, resErr
		}
		if !ok {
			baseCols, resErr = resolveXLSXBaseColumnTypes(ctx, path, resolvedSheet)
			if resErr != nil {
				return nil, resErr
			}
		}
		if len(baseCols) > 0 {
			colTypes := forceFreeTextCol(baseCols)
			key := makePersonIndexCacheKey(path, stat, resolvedSheet, nil, colTypes)
			personIdx, err = s.getOrBuildPersonIndex(ctx, key, func(ctx context.Context) (*detector.PersonIndex, error) {
				idx := detector.NewPersonIndex()
				if err := scanXLSXColumn(ctx, path, resolvedSheet, colIndex, colTypes, idx, nil); err != nil {
					return nil, err
				}
				return idx, nil
			})
			if err != nil {
				return nil, err
			}
		}
		err = scanXLSXColumn(ctx, path, resolvedSheet, colIndex, nil, nil, countCell)
	case ".xls":
		hXLS := formats.NewXLSHandler(nil)
		personIdx, err = indexViaStream(sheetName, func(oh func([]string, [][]string) error, or func([]string) error) error {
			return hXLS.ForEachSheetDataRow(ctx, path, sheetName, oh, or)
		})
		if err != nil {
			return nil, err
		}
		err = hXLS.ForEachColumnValue(ctx, path, sheetName, colIndex, countCell)
	case ".xlsb":
		hXLSB := formats.NewXLSBHandler(nil)
		personIdx, err = indexViaStream(sheetName, func(oh func([]string, [][]string) error, or func([]string) error) error {
			return hXLSB.ForEachSheetDataRow(ctx, path, sheetName, oh, or)
		})
		if err != nil {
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
		personIdx, err = indexViaStream(sheetName, func(oh func([]string, [][]string) error, or func([]string) error) error {
			return hODS.ForEachSheetDataRow(ctx, f, stat.Size(), sheetName, oh, or)
		})
		if err != nil {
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

func scanCSVColumn(ctx context.Context, path string, colIndex int, resolvedColTypes []formats.ColumnType, personIdx *detector.PersonIndex, fn func(string) error) error {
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
	var colTypes []formats.ColumnType
	if len(resolvedColTypes) > 0 {
		colTypes = resolvedColTypes
	} else {
		colTypes = resolveScanColumnTypes(headers, sample, bounds.DataStartIdx, col0)
	}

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

func scanXLSXColumn(ctx context.Context, path, targetSheet string, colIndex int, resolvedColTypes []formats.ColumnType, personIdx *detector.PersonIndex, fn func(string) error) error {
	xl, err := formats.OpenXLSX(path)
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

	merges, err := formats.ExtractMergeRanges(xl, sheetName, sample)
	if err != nil {
		return err
	}
	bounds := formats.DetectHeaderBounds(sample, merges)
	headers := formats.BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, merges)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	col0 := colIndex - 1
	var colTypes []formats.ColumnType
	if len(resolvedColTypes) > 0 {
		colTypes = resolvedColTypes
	} else {
		colTypes = resolveScanColumnTypes(headers, sample, bounds.DataStartIdx, col0)
	}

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

func resolveCSVBaseColumnTypes(ctx context.Context, path string) ([]formats.ColumnType, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open csv file: %w", err)
	}
	defer file.Close()

	csvReader, _, err := formats.NewEncodingAwareCSVReader(file, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to open csv reader: %w", err)
	}

	var sample [][]string
	for len(sample) < 40 {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rec, readErr := csvReader.Read()
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, fmt.Errorf("failed to read csv rows: %w", readErr)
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
	return formats.ResolveColumnTypesWithSamples(headers, sampleData, nil), nil
}

func resolveXLSXSheetAndCachedTypes(ctx context.Context, path, targetSheet string) (string, []formats.ColumnType, bool, error) {
	if ctx != nil && ctx.Err() != nil {
		return "", nil, false, ctx.Err()
	}
	xl, err := formats.OpenXLSX(path)
	if err != nil {
		return "", nil, false, fmt.Errorf("failed to open xlsx file: %w", err)
	}
	defer xl.Close()

	sheets := xl.GetSheetList()
	if len(sheets) == 0 {
		return "", nil, false, errors.New("xlsx file has no sheets")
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
	cachedCols, ok := formats.GetCachedSheetColumnTypes(path, sheetName)
	return sheetName, cachedCols, ok, nil
}

func resolveXLSXBaseColumnTypes(ctx context.Context, path, sheetName string) ([]formats.ColumnType, error) {
	xl, err := formats.OpenXLSX(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open xlsx file: %w", err)
	}
	defer xl.Close()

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
		cols, colErr := sampleIter.Columns()
		if colErr != nil {
			_ = sampleIter.Close()
			return nil, fmt.Errorf("failed to read columns in sheet %s: %w", sheetName, colErr)
		}
		sample = append(sample, cols)
	}
	if err := sampleIter.Error(); err != nil {
		_ = sampleIter.Close()
		return nil, fmt.Errorf("failed to read rows in sheet %s: %w", sheetName, err)
	}
	_ = sampleIter.Close()
	if len(sample) == 0 {
		return nil, nil
	}
	merges, err := formats.ExtractMergeRanges(xl, sheetName, sample)
	if err != nil {
		return nil, err
	}
	bounds := formats.DetectHeaderBounds(sample, merges)
	headers := formats.BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, merges)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	var sampleData [][]string
	if bounds.DataStartIdx < len(sample) {
		sampleData = sample[bounds.DataStartIdx:]
	}
	return formats.ResolveColumnTypesWithSamples(headers, sampleData, nil), nil
}
