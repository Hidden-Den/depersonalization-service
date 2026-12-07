package formats

import (
	"context"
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
	letters := 0
	digits := 0
	hasAtOrDot := false
	hasUpper := false
	hasSpace := false
	for _, r := range v {
		switch {
		case unicode.IsLetter(r):
			letters++
			if unicode.IsUpper(r) {
				hasUpper = true
			}
		case unicode.IsDigit(r):
			digits++
		case r == '@' || r == '.':
			hasAtOrDot = true
		case unicode.IsSpace(r):
			hasSpace = true
		}
	}
	if letters == 0 && digits < 6 {
		return false
	}
	if digits == 0 && !hasAtOrDot && !hasSpace && !hasUpper {
		return false
	}
	return true
}

func hasExplicitColumnOverride(sheetName string, headers []string, colIdx int, options map[string]interface{}) bool {
	if options == nil || colIdx < 0 || colIdx >= len(headers) {
		return false
	}
	col1Based := colIdx + 1
	if bySheet, ok := options["column_modes_by_sheet"].(map[string]map[int]string); ok && len(bySheet) > 0 {
		if m, found := bySheet[sheetName]; found {
			if mode, exists := m[col1Based]; exists && mode != "" {
				return true
			}
		}
	} else if bySheetIntf, ok := options["column_modes_by_sheet"].(map[string]interface{}); ok && len(bySheetIntf) > 0 {
		if sheetVal, found := bySheetIntf[sheetName]; found {
			if m, ok := sheetVal.(map[int]string); ok {
				if mode, exists := m[col1Based]; exists && mode != "" {
					return true
				}
			}
		}
	}
	if m, ok := options["column_modes"].(map[int]string); ok {
		if mode, exists := m[col1Based]; exists && mode != "" {
			return true
		}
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
