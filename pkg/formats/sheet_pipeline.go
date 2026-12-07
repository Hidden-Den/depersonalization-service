package formats

import (
	"context"
	"fmt"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
	"dep_service/pkg/workload"
)

// sheetSource is a worksheet that can be streamed any number of times.
type sheetSource interface {
	// RowsPrepared iterates over the rows; see xlsbSheet.RowsPrepared.
	RowsPrepared(need func(col int) bool, prepare func(rows [][]string)) func(yield func([]string) bool)
	// Err returns the error of the latest iteration.
	Err() error
	// SetWorkers sets the number of decoding goroutines.
	SetWorkers(n int)
}

// sheetJob anonymizes one worksheet into an .xlsx part, reading it in up to three streaming passes
// so that memory use does not depend on its size.
type sheetJob struct {
	src     sheetSource
	name    string
	sample  [][]string // leading rows, up to sheetSampleRows
	headers []string
	// dataStart is the number of leading rows that are copied as they are.
	dataStart int
	options   map[string]interface{}

	out    *xlsxZip
	part   string
	merges []string

	anon   *anonymizer.Anonymizer
	tokens *anonymizer.TokenSession
	depMap *depmap.DepMap // may be nil
	onRow  func()         // may be nil
}

// sheetSampleRows is how many leading rows are used to find the header.
const sheetSampleRows = 40

func (j *sheetJob) run(ctx context.Context) error {
	disabled := BuildDisabledMap(j.name, j.options)
	var sampleData [][]string
	if j.dataStart < len(j.sample) {
		sampleData = j.sample[j.dataStart:]
	}
	unknown := UnknownColumns(j.name, j.headers, sampleData, j.options)
	colTypes, err := ResolveSheetColumnTypes(ctx, j.name, j.headers, sampleData, func(yield func([]string) bool) error {
		if len(j.sample) < sheetSampleRows {
			return nil
		}
		n := 0
		for row := range j.src.RowsPrepared(unknown, nil) {
			if n++; n <= len(j.sample) {
				continue
			}
			if !yield(row) {
				break
			}
		}
		return j.src.Err()
	}, j.options, disabled)
	if err != nil {
		return err
	}
	exclusions := FreeTextExclusions(j.name, j.options)

	// Without people to look for the index still caches what each repeated text contains.
	people := detector.NewPersonIndex()
	if SheetNeedsPersonIndex(colTypes, disabled, exclusions, j.options) {
		names := PersonColumns(colTypes, disabled)
		n := 0
		for row := range j.src.RowsPrepared(names, nil) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if n++; n > j.dataStart {
				IndexSheetRow(people, colTypes, disabled, row)
			}
		}
		if err := j.src.Err(); err != nil {
			return fmt.Errorf("error reading sheet %s: %w", j.name, err)
		}
	}

	// Find PII in free text ahead of time, in parallel: tokens are then assigned in row order.
	var freeText []int
	for i, ct := range colTypes {
		if ct == ColFreeText && !disabled[i+1] {
			freeText = append(freeText, i)
		}
	}
	prepare := func(rows [][]string) {
		for _, row := range rows {
			for _, i := range freeText {
				if i < len(row) {
					_ = detector.FindTextMatchesInContext(row[i], nil, people)
				}
			}
		}
	}
	anonymizeRow := func(row []string) {
		for i, v := range row {
			var colType ColumnType
			if i < len(colTypes) && !disabled[i+1] {
				colType = colTypes[i]
			}
			val, changed := ApplyCellExcludingInContext(j.tokens, colType, v, j.depMap, exclusions[i+1], people)
			row[i] = val
			if changed && j.depMap != nil && i < len(j.headers) {
				j.depMap.AddTargetHeader(j.headers[i])
			}
		}
	}
	countRow := func() {
		if j.onRow != nil {
			j.onRow()
		}
	}

	shuffle := isShuffleRows(j.options)
	// Two pipelines run at once here, decoding and compression: share the cores.
	half := (workload.Workers() + 1) / 2
	j.src.SetWorkers(half)
	return j.out.writeSheet(j.part, half, j.merges, func(add func(int, []string) error) error {
		var pending [][]string
		n := 0
		for row := range j.src.RowsPrepared(nil, prepare) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n++
			if n > j.dataStart {
				anonymizeRow(row)
				if shuffle {
					pending = append(pending, row)
					continue
				}
			}
			if err := add(n, row); err != nil {
				return err
			}
			countRow()
		}
		if err := j.src.Err(); err != nil {
			return fmt.Errorf("error reading sheet %s: %w", j.name, err)
		}
		if len(pending) > 0 {
			ShuffleRows(j.anon, pending)
		}
		for i, row := range pending {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := add(j.dataStart+1+i, row); err != nil {
				return err
			}
			countRow()
		}
		return nil
	})
}

// addOutputSheet creates sheet number index in f, a new workbook.
func addOutputSheet(f *excelize.File, index int, name string) error {
	if index == 0 {
		if name == "Sheet1" || f.SetSheetName("Sheet1", name) == nil {
			return nil
		}
	}
	if _, err := f.NewSheet(name); err != nil {
		return fmt.Errorf("failed to create sheet %s: %w", name, err)
	}
	return nil
}

// UnknownColumns reports which columns (0-based) ResolveSheetColumnTypes will look into.
func UnknownColumns(sheetName string, headers []string, sampleRows [][]string, options map[string]interface{}) func(col int) bool {
	known := ResolveColumnTypesWithSamples(headers, sampleRows, options)
	ApplyColumnModes(sheetName, known, options)
	return func(col int) bool { return col >= len(known) || known[col] == ColUnknown }
}

// PersonColumns reports which columns (0-based) IndexSheetRow looks into.
func PersonColumns(colTypes []ColumnType, disabled map[int]bool) func(col int) bool {
	return func(col int) bool {
		return col < len(colTypes) && !disabled[col+1] &&
			(colTypes[col] == ColFIO || colTypes[col] == ColLastName || colTypes[col] == ColFreeText)
	}
}
