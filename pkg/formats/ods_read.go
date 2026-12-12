package formats

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// Inspect examines the sheets in the ODS document, detecting headers and row counts.
func (h *ODSHandler) Inspect(r io.ReaderAt, size int64) ([]ODSSheetInfo, error) {
	sheets, _, err := h.InspectRows(r, size, 0)
	return sheets, err
}

// InspectRows returns sheet metadata and the leading rows of each sheet: sampleLimit of them
// when sampleLimit > 0, otherwise the sample the columns are typed from (see SampleFill).
// content.xml is streamed once; only the sampled rows stay in memory.
func (h *ODSHandler) InspectRows(r io.ReaderAt, size int64, sampleLimit int) ([]ODSSheetInfo, map[string][][]string, error) {
	var sheets []ODSSheetInfo
	samples := make(map[string][][]string)
	var cur [][]string
	var cut sampleCut

	err := streamODSSheets(r, size, odsScanVisitor{
		onSheet: func(_ int, _ string) error {
			cur = nil
			cut = sampleCut{limit: sampleLimit}
			return nil
		},
		onRow: func(_ int, _ string, _ int, row *odsRow) error {
			values := rowToStrings(*row)
			cur = append(cur, values)
			if cut.Add(values); cut.Done() {
				return errCountODSRows // the rest of the sheet only needs counting
			}
			return nil
		},
		onSheetEnd: func(idx int, name string, rows int) error {
			samples[name] = cur
			_, headers := FindHeaderRow(cur)
			sheets = append(sheets, ODSSheetInfo{
				Index:    idx,
				Name:     name,
				Columns:  headers,
				Headers:  headers,
				RowCount: rows,
			})
			return nil
		},
	})
	if err != nil {
		return nil, nil, err
	}
	return sheets, samples, nil
}

// streamODSSheetRows streams one sheet (the first when sheetName is empty):
// it resolves the header block from the first rows, reports it to onHeader,
// then passes every data row to onRow. Reading stops at the end of the sheet.
func streamODSSheetRows(
	ctx context.Context,
	r io.ReaderAt,
	size int64,
	sheetName string,
	onHeader SheetHeaderFunc,
	onRow func(row *odsRow, values []string) error,
) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	found := false
	var sample [][]string
	var fill SampleFill
	var sampleRows []*odsRow
	dataStart := -1

	resolve := func() error {
		bounds := DetectHeaderBounds(sample, nil)
		dataStart = bounds.DataStartIdx
		if onHeader != nil {
			headers := BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, nil)
			if len(headers) > 0 {
				headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
			}
			var sampleData [][]string
			if dataStart < len(sample) {
				sampleData = sample[dataStart:]
			}
			if err := onHeader(headers, sampleData, sample[:min(dataStart, len(sample))]); err != nil {
				return err
			}
		}
		if onRow != nil {
			for i := dataStart; i < len(sample); i++ {
				if err := onRow(sampleRows[i], sample[i]); err != nil {
					return err
				}
			}
		}
		sample, sampleRows = nil, nil
		return nil
	}

	var callErr error
	err := streamODSSheets(r, size, odsScanVisitor{
		onSheet: func(idx int, name string) error {
			if found {
				return errStopODSScan
			}
			found = sheetName == "" || name == sheetName
			return nil
		},
		onRow: func(_ int, _ string, _ int, row *odsRow) error {
			if !found {
				return nil
			}
			if ctx != nil && ctx.Err() != nil {
				callErr = ctx.Err()
				return errStopODSScan
			}
			values := rowToStrings(*row)
			if dataStart < 0 {
				sample = append(sample, values)
				sampleRows = append(sampleRows, row)
				if fill.Add(values); !fill.Full() {
					return nil
				}
				if err := resolve(); err != nil {
					callErr = err
					return errStopODSScan
				}
				return nil
			}
			if onRow != nil {
				if err := onRow(row, values); err != nil {
					callErr = err
					return errStopODSScan
				}
			}
			return nil
		},
		onSheetEnd: func(_ int, _ string, _ int) error {
			if !found {
				return nil
			}
			if dataStart < 0 && len(sample) > 0 {
				if err := resolve(); err != nil {
					callErr = err
				}
			}
			return errStopODSScan
		},
	})
	if callErr != nil {
		return callErr
	}
	if err != nil {
		return err
	}
	if !found && sheetName != "" {
		return fmt.Errorf("sheet %q not found in workbook", sheetName)
	}
	return nil
}

// ForEachColumnValue streams all data-row cell values in the given 1-based column of sheetName.
func (h *ODSHandler) ForEachColumnValue(ctx context.Context, r io.ReaderAt, size int64, sheetName string, colIndex int, fn func(string) error) error {
	if colIndex < 1 {
		return fmt.Errorf("invalid column index: %d", colIndex)
	}
	col0 := colIndex - 1
	return streamODSSheetRows(ctx, r, size, sheetName, nil, func(row *odsRow, _ []string) error {
		for _, c := range row.cells {
			if col0 >= c.colIdx && col0 < c.colIdx+c.repeat && strings.TrimSpace(c.fullText) != "" {
				return fn(c.fullText)
			}
		}
		return nil
	})
}

// ForEachSheetDataRow resolves headers/sample on sheetName and streams all data rows in order.
func (h *ODSHandler) ForEachSheetDataRow(
	ctx context.Context,
	r io.ReaderAt,
	size int64,
	sheetName string,
	onHeader SheetHeaderFunc,
	onRow func(row []string) error,
) error {
	var rowFn func(*odsRow, []string) error
	if onRow != nil {
		rowFn = func(_ *odsRow, values []string) error { return onRow(values) }
	}
	return streamODSSheetRows(ctx, r, size, sheetName, onHeader, rowFn)
}

// odsSheetPlan is what a processing pass needs to know about one sheet before
// it rewrites the rows: the header block, column types and name index.
type odsSheetPlan struct {
	headerRowIndex int
	headers        []string
	colTypes       []ColumnType
	disabledMap    map[int]bool
	exclusions     map[int]map[string]bool
	personIdx      *detector.PersonIndex
	batch          *FreeTextBatch
	late           *lateColumnCheck
}

// leading returns the plan for a row above the data (title or header): every cell is
// searched as free text, see AnonymizeLeadingRow.
func (p *odsSheetPlan) leading(row *odsRow) *odsSheetPlan {
	width := 0
	for _, c := range row.cells {
		if c.colIdx >= width && strings.TrimSpace(c.fullText) != "" {
			width = c.colIdx + 1
		}
	}
	types := make([]ColumnType, width)
	for i := range types {
		types[i] = ColFreeText
	}
	return &odsSheetPlan{headerRowIndex: p.headerRowIndex, colTypes: types, personIdx: p.personIdx}
}

// rowCells returns the row values the free-text batch needs, or nil when the
// sheet has no free-text columns.
func (p *odsSheetPlan) rowCells(row *odsRow) []string {
	if !p.batch.Active() {
		return nil
	}
	return rowToStrings(*row)
}

// odsProcessSetup reads the options shared by Process and ProcessToXLSX.
func odsProcessSetup(options map[string]interface{}) (dm *depmap.DepMap, ts *anonymizer.TokenSession, targetSheet string, progressFn func(int)) {
	origFileName := "document.ods"
	salt := ""
	if options != nil {
		if fn, ok := options["filename"].(string); ok && fn != "" {
			origFileName = fn
		} else if fn, ok := options["file_name"].(string); ok && fn != "" {
			origFileName = fn
		}
		if s, ok := options["salt"].(string); ok {
			salt = s
		}
		if d, ok := options["depmap"].(*depmap.DepMap); ok {
			dm = d
		} else if d, ok := options["depMap"].(*depmap.DepMap); ok {
			dm = d
		}
		if s, ok := options["sheet"].(string); ok {
			targetSheet = s
		}
		if cb, ok := options["progress_callback"].(func(int)); ok {
			progressFn = cb
		}
	}
	if dm == nil {
		dm = depmap.New(origFileName)
	}
	dm.Mode = string(domain.StrategySemanticTokens)
	return dm, anonymizer.NewTokenSession(salt), targetSheet, progressFn
}

// odsAnonymizeRow returns the content.xml edits that anonymize one data row.
func odsAnonymizeRow(row *odsRow, plan *odsSheetPlan, ts *anonymizer.TokenSession, dm *depmap.DepMap) []textReplacement {
	var reps []textReplacement
	for _, cell := range row.cells {
		col1Based := cell.colIdx + 1
		if cell.colIdx >= len(plan.colTypes) || plan.disabledMap[col1Based] {
			continue
		}
		val := cell.fullText
		if strings.TrimSpace(val) == "" {
			continue
		}
		newVal, changed := ApplyCellExcludingInContext(ts, plan.colTypes[cell.colIdx], val, dm, plan.exclusions[col1Based], plan.personIdx)
		if !changed {
			continue
		}
		var headerName string
		if cell.colIdx < len(plan.headers) {
			headerName = plan.headers[cell.colIdx]
		}
		dm.AddTargetHeader(headerName)

		if len(cell.paragraphs) > 0 {
			p := cell.paragraphs[0]
			var buf bytes.Buffer
			_ = xml.EscapeText(&buf, []byte(newVal))
			reps = append(reps, textReplacement{start: p.startOffset, end: p.endOffset, newText: buf.Bytes()})
			for _, extraP := range cell.paragraphs[1:] {
				reps = append(reps, textReplacement{start: extraP.startOffset, end: extraP.endOffset})
			}
		}

		if len(cell.tagBytes) == 0 {
			continue
		}
		newTag := cell.tagBytes
		tagModified := false
		tagStr := string(cell.tagBytes)
		if strings.Contains(tagStr, "office:string-value") {
			if oldAttr := extractAttrValue(cell.tagBytes, "office:string-value"); oldAttr != "" {
				newTag = updateAttrInTag(newTag, "office:string-value", oldAttr, newVal)
				tagModified = true
			}
		}
		if strings.Contains(tagStr, "office:date-value") {
			if oldDateAttr := extractAttrValue(cell.tagBytes, "office:date-value"); oldDateAttr != "" {
				// The machine-readable date would carry the original value next to the
				// token, so the cell becomes a plain string holding only the token.
				// The exact value goes to the key for a lossless restore.
				dm.PutDateValue(newVal, oldDateAttr)
				newTag = removeAttrFromTag(newTag, "office:date-value")
				newTag = updateAttrInTag(newTag, "office:value-type", "date", "string")
				if len(cell.paragraphs) == 0 && !strings.Contains(tagStr, "office:string-value") {
					// Without a text:p the date value was the cell's only content: keep the token.
					newTag = addAttrToTag(newTag, "office:string-value", newVal)
				}
				tagModified = true
			}
		}
		if tagModified {
			reps = append(reps, textReplacement{
				start:   cell.startOffset,
				end:     cell.startOffset + len(cell.tagBytes),
				newText: newTag,
			})
		}
	}
	return reps
}
