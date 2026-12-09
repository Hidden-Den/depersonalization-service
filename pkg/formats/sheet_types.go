package formats

import (
	"context"
	"errors"
	"strings"
)

// ResolveSheetColumnTypes resolves column types from headers and sampleRows and applies
// the user's per-column modes. Free-text columns are never detected automatically:
// a column becomes ColFreeText only when the user picks that mode in the preview.
// iterRemaining is kept for API compatibility and is not called, so opening a
// file no longer needs an extra pass over the whole sheet.
func ResolveSheetColumnTypes(
	ctx context.Context,
	sheetName string,
	headers []string,
	sampleRows [][]string,
	iterRemaining func(yield func(row []string) bool) error,
	options map[string]interface{},
	disabledCols map[int]bool,
) ([]ColumnType, error) {
	_ = iterRemaining
	_ = disabledCols
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	colTypes := ResolveColumnTypesWithSamples(headers, sampleRows, options)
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
	colTypes, err := ResolveSheetColumnTypes(ctx, sheetName, headers, sampleData, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	SetCachedSheetColumnTypes(path, sheetName, colTypes)
	return colTypes, nil
}

// ResolveSheetTypesFromStream is ResolveSheetTypesViaStream for callers that
// have no sample rows in hand: it reads the header block from the start of
// the stream and stops there.
func ResolveSheetTypesFromStream(
	ctx context.Context,
	path, sheetName string,
	streamFn func(onHeader func(headers []string, sampleData [][]string) error, onRow func(row []string) error) error,
) ([]ColumnType, error) {
	if cached, ok := GetCachedSheetColumnTypes(path, sheetName); ok {
		return cached, nil
	}
	var (
		headers    []string
		sampleData [][]string
		got        bool
	)
	err := streamFn(func(h []string, sd [][]string) error {
		headers, sampleData, got = h, sd, true
		return errStopSheetTypeScan
	}, nil)
	if err != nil && !errors.Is(err, errStopSheetTypeScan) {
		return nil, err
	}
	if !got {
		return nil, nil
	}
	colTypes, err := ResolveSheetColumnTypes(ctx, sheetName, headers, sampleData, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	SetCachedSheetColumnTypes(path, sheetName, colTypes)
	return colTypes, nil
}
