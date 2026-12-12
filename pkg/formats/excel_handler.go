package formats

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
)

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

	// A file can be read piecewise while a stream has to be buffered whole, so the path is used
	// when the caller states it explicitly. It must keep pointing at the very file behind r:
	// verifySource guards against replacement or edits.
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

	var srcFile *XLSXFile
	var err error
	if inputFilePath != "" {
		srcFile, err = OpenXLSX(inputFilePath)
	} else {
		srcFile, err = openXLSXReader(r)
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

	out := newXLSXZip(w)
	progressFn, _ := options["progress_callback"].(func(int))
	processed := 0
	countRow := func() {
		processed++
		if progressFn != nil && processed%50 == 0 {
			progressFn(processed)
		}
	}

	for sheetIdx, sheetName := range sheetList {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := addOutputSheet(outFile, sheetIdx, sheetName); err != nil {
			return err
		}
		sheet, err := srcFile.sheet(sheetName)
		if err != nil {
			return fmt.Errorf("failed to read sheet %s: %w", sheetName, err)
		}

		// Sample leading rows to locate the header row (skipping preamble metadata if present)
		var sample [][]string
		var fill SampleFill
		for row := range sheet.RowsPrepared(nil, nil) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			sample = append(sample, row)
			if fill.Add(row); fill.Full() {
				break
			}
		}
		if err := sheet.Err(); err != nil {
			return fmt.Errorf("failed to sample rows for sheet %s: %w", sheetName, err)
		}
		mergeRefs, err := srcFile.MergeRefs(sheetName)
		if err != nil {
			return fmt.Errorf("failed to read merged cells of sheet %s: %w", sheetName, err)
		}
		merges, err := ExtractMergeRanges(srcFile, sheetName, sample)
		if err != nil {
			return err
		}
		bounds := DetectHeaderBounds(sample, merges)

		err = (&sheetJob{
			src: sheet, name: sheetName, sample: sample,
			headers:   BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, merges),
			dataStart: bounds.DataStartIdx, options: options,
			out: out, part: sheetPath(outFile, sheetName), merges: mergeRefs,
			anon: h.Anon, tokens: ts, depMap: depMap, onRow: countRow,
		}).run(ctx)
		if err != nil {
			return fmt.Errorf("failed to process sheet %s: %w", sheetName, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if progressFn != nil {
		progressFn(processed)
	}

	outFile.SetActiveSheet(0)

	// Make sure the source did not change while it was being processed.
	if err := verifySource(); err != nil {
		return err
	}

	if err := out.finish(outFile); err != nil {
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
