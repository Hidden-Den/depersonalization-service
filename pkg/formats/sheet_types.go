package formats

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"

	"dep_service/pkg/detector"
)

const (
	sheetScanMinHits         = 3
	sheetScanSeenCapPerCol   = 4096
	sheetScanCtxCheckModRows = 256
)

func shouldScanCellForPII(v string) bool {
	if len(v) < 5 {
		return false
	}
	letter, hint := false, false
	digits := 0
	for _, r := range v {
		switch {
		case r >= 'а' && r <= 'я' || r >= 'a' && r <= 'z':
			letter = true
		case r >= 'А' && r <= 'Я' || r >= 'A' && r <= 'Z':
			letter, hint = true, true
		case r >= '0' && r <= '9':
			digits++
			hint = true
		case r == '@' || r == '.' || r == ' ':
			hint = true
		case unicode.IsLetter(r):
			letter = true
			hint = hint || unicode.IsUpper(r)
		case unicode.IsDigit(r):
			digits++
			hint = true
		case unicode.IsSpace(r):
			hint = true
		}
		if hint && (letter || digits >= 6) {
			return true
		}
	}
	return false
}

func hasModeForCol(raw interface{}, col1Based int) bool {
	colStr := strconv.Itoa(col1Based)
	switch m := raw.(type) {
	case map[int]string:
		return strings.TrimSpace(m[col1Based]) != ""
	case map[string]string:
		return strings.TrimSpace(m[colStr]) != ""
	case map[string]interface{}:
		if v, ok := m[colStr].(string); ok && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func hasExplicitColumnOverride(sheetName string, headers []string, colIdx int, options map[string]interface{}) bool {
	if options == nil || colIdx < 0 || colIdx >= len(headers) {
		return false
	}
	col1Based := colIdx + 1
	if bySheet, ok := options["column_modes_by_sheet"].(map[string]map[int]string); ok && len(bySheet) > 0 {
		if m, found := bySheet[sheetName]; found && hasModeForCol(m, col1Based) {
			return true
		}
	} else if bySheetIntf, ok := options["column_modes_by_sheet"].(map[string]interface{}); ok && len(bySheetIntf) > 0 {
		if sheetVal, found := bySheetIntf[sheetName]; found && hasModeForCol(sheetVal, col1Based) {
			return true
		}
	}
	if hasModeForCol(options["column_modes"], col1Based) {
		return true
	}
	rawH := headers[colIdx]
	h := strings.TrimPrefix(rawH, "\ufeff")
	cleanLower := strings.ToLower(strings.TrimSpace(h))
	if m, ok := options["columns"].(map[string]string); ok {
		if _, found := m[h]; found {
			return true
		}
		if _, found := m[rawH]; found {
			return true
		}
		if _, found := m[cleanLower]; found {
			return true
		}
	} else if m, ok := options["columns"].(map[string]interface{}); ok {
		if _, found := m[h]; found {
			return true
		}
		if _, found := m[rawH]; found {
			return true
		}
		if _, found := m[cleanLower]; found {
			return true
		}
	}
	return false
}

// ResolveSheetColumnTypes resolves column types using headers and sampleRows,
// and for any remaining ColUnknown columns scans the rest of the sheet via iterRemaining.
// Columns with >= 3 PII cells or >= 20% non-empty PII cells become ColFreeText.
// Disabled columns (1-based) and version headers are never promoted.
func ResolveSheetColumnTypes(
	ctx context.Context,
	sheetName string,
	headers []string,
	sampleRows [][]string,
	iterRemaining func(yield func(row []string) bool) error,
	options map[string]interface{},
	disabledCols map[int]bool,
) ([]ColumnType, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	colTypes := ResolveColumnTypesWithSamples(headers, sampleRows, options)
	ApplyColumnModes(sheetName, colTypes, options)

	if len(headers) == 0 {
		return colTypes, nil
	}

	type colScanState struct {
		active   bool
		nonEmpty int
		hits     int
		seen     map[string]bool
	}

	states := make([]colScanState, len(headers))
	activeCount := 0
	for i := range headers {
		col1Based := i + 1
		if i < len(colTypes) && colTypes[i] == ColUnknown &&
			!(disabledCols != nil && disabledCols[col1Based]) &&
			!hasExplicitColumnOverride(sheetName, headers, i, options) &&
			!isVersionHeader(headers[i]) {
			states[i] = colScanState{
				active: true,
				seen:   make(map[string]bool, 64),
			}
			activeCount++
		}
	}

	if activeCount == 0 {
		return colTypes, nil
	}

	processRow := func(row []string) bool {
		for i := range states {
			st := &states[i]
			if !st.active || i >= len(row) {
				continue
			}
			v := strings.TrimSpace(row[i])
			if v == "" {
				continue
			}
			st.nonEmpty++
			if !shouldScanCellForPII(v) {
				continue
			}
			hadPII, cached := st.seen[v]
			if !cached {
				hadPII = len(detector.FindTextMatches(v)) > 0
				if len(st.seen) < sheetScanSeenCapPerCol {
					st.seen[v] = hadPII
				}
			}
			if hadPII {
				st.hits++
				if st.hits >= sheetScanMinHits {
					colTypes[i] = ColFreeText
					st.active = false
					st.seen = nil
					activeCount--
					if activeCount == 0 {
						return false
					}
				}
			}
		}
		return activeCount > 0
	}

	for _, row := range sampleRows {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !processRow(row) {
			break
		}
	}

	if activeCount > 0 && iterRemaining != nil {
		rowNum := 0
		err := iterRemaining(func(row []string) bool {
			rowNum++
			if ctx != nil && rowNum%sheetScanCtxCheckModRows == 0 && ctx.Err() != nil {
				return false
			}
			return processRow(row)
		})
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
	}

	for i := range states {
		st := &states[i]
		if !st.active {
			continue
		}
		if st.hits >= sheetScanMinHits || (st.nonEmpty > 0 && st.hits*5 >= st.nonEmpty) {
			colTypes[i] = ColFreeText
		}
	}

	ApplyColumnModes(sheetName, colTypes, options)
	return colTypes, nil
}

var errStopSheetTypeScan = errors.New("stop sheet type scan")

// ResolveSheetTypesViaStream resolves and caches column types for stream-based formats (XLS, XLSB, ODS).
func ResolveSheetTypesViaStream(
	ctx context.Context,
	path, sheetName string,
	sampleRows [][]string,
	streamFn func(onHeader func(headers []string, sampleData [][]string) error, onRow func(row []string) error) error,
) ([]ColumnType, error) {
	if cached, ok := GetCachedSheetColumnTypes(path, sheetName); ok {
		return cached, nil
	}
	if len(sampleRows) == 0 {
		return nil, nil
	}
	bounds := DetectHeaderBounds(sampleRows, nil)
	headers := BuildHierarchicalHeaders(sampleRows, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	var sampleData [][]string
	if bounds.DataStartIdx < len(sampleRows) {
		sampleData = sampleRows[bounds.DataStartIdx:]
	}
	colTypes, err := ResolveSheetColumnTypes(ctx, sheetName, headers, sampleData, func(yield func([]string) bool) error {
		seenSample := 0
		sErr := streamFn(
			func(_ []string, _ [][]string) error { return nil },
			func(row []string) error {
				seenSample++
				if seenSample <= len(sampleData) {
					return nil
				}
				if !yield(row) {
					return errStopSheetTypeScan
				}
				return nil
			},
		)
		if errors.Is(sErr, errStopSheetTypeScan) {
			return nil
		}
		return sErr
	}, nil, nil)
	if err != nil {
		return nil, err
	}
	SetCachedSheetColumnTypes(path, sheetName, colTypes)
	return colTypes, nil
}
