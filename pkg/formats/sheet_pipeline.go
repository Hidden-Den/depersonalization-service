package formats

import (
	"context"
	"fmt"
	"strings"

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
	sample  [][]string // leading rows, see SampleFill
	headers []string
	// dataStart is the number of leading rows (title, header) before the data: they are
	// searched as free text, see AnonymizeLeadingRow.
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

// SheetSampleRows is how many filled cells of each column the column types and the
// free-text hints are found from (at least this many leading rows are read; see SampleFill).
// The header is looked for in the first headerSearchRows rows. With PII in 2 %
// of a column's rows, a 40-row sample misses the column in 45 % of files, 200 rows in 2 %.
const SheetSampleRows = 200

// SheetSampleMaxRows caps the leading sample of a sheet. Reading goes on past
// SheetSampleRows while some column still has fewer than SheetSampleRows filled cells, so a
// column whose data starts below the first rows is still typed (and hinted) from its content.
const SheetSampleMaxRows = 5000

// SampleFill tracks the leading sample of a sheet as it is read: Add each row, stop once Full.
// Every reader (open, preview, save) uses it, so the columns are typed from the same rows.
type SampleFill struct {
	rows   int
	filled []int // filled cells per column
}

// Add counts the filled cells of the next sample row.
func (f *SampleFill) Add(row []string) {
	f.rows++
	for i, v := range row {
		if i >= len(f.filled) {
			f.filled = append(f.filled, make([]int, i+1-len(f.filled))...)
		}
		if f.filled[i] < SheetSampleRows && strings.TrimSpace(v) != "" {
			f.filled[i]++
		}
	}
}

// Full reports whether the sample is complete: SheetSampleMaxRows rows, or at least
// SheetSampleRows rows with SheetSampleRows filled cells in every column seen so far.
func (f *SampleFill) Full() bool {
	if f.rows >= SheetSampleMaxRows {
		return true
	}
	if f.rows < SheetSampleRows {
		return false
	}
	for _, n := range f.filled {
		if n < SheetSampleRows {
			return false
		}
	}
	return true
}

// sampleCut ends a sample being read: after limit rows when limit > 0, otherwise by the
// SampleFill rule.
type sampleCut struct {
	limit int
	rows  int
	fill  SampleFill
}

func (c *sampleCut) Add(row []string) {
	c.rows++
	if c.limit <= 0 {
		c.fill.Add(row)
	}
}

func (c *sampleCut) Done() bool {
	if c.limit > 0 {
		return c.rows >= c.limit
	}
	return c.fill.Full()
}

// SampleFull reports whether rows already form a complete sample (see SampleFill). It rescans
// rows, so a reader adding one row at a time should keep a SampleFill instead.
func SampleFull(rows [][]string) bool {
	var f SampleFill
	for _, r := range rows {
		f.Add(r)
	}
	return f.Full()
}

func (j *sheetJob) run(ctx context.Context) error {
	disabled := BuildDisabledMap(j.name, j.options)
	var sampleData [][]string
	if j.dataStart < len(j.sample) {
		sampleData = j.sample[j.dataStart:]
	}
	colTypes, err := ResolveSheetColumnTypes(ctx, j.name, j.headers, sampleData, nil, j.options, disabled)
	if err != nil {
		return err
	}
	exclusions := FreeTextExclusions(j.name, j.options)
	late := newLateColumnCheck(j.name, j.headers, colTypes, disabled, j.sample, j.dataStart, j.options)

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
	err = j.out.writeSheet(j.part, half, j.merges, func(add func(int, []string) error) error {
		var pending [][]string
		n := 0
		for row := range j.src.RowsPrepared(nil, prepare) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			n++
			if n > j.dataStart {
				late.row(row)
				anonymizeRow(row)
				if shuffle {
					pending = append(pending, row)
					continue
				}
			} else {
				AnonymizeLeadingRow(j.tokens, row, j.depMap, people)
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
	if err == nil {
		late.report(j.options)
	}
	return err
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

// PersonColumns reports which columns (0-based) IndexSheetRow looks into.
func PersonColumns(colTypes []ColumnType, disabled map[int]bool) func(col int) bool {
	return func(col int) bool {
		return col < len(colTypes) && !disabled[col+1] &&
			(colTypes[col] == ColFIO || colTypes[col] == ColLastName || colTypes[col] == ColFreeText)
	}
}
