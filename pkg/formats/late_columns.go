package formats

import (
	"slices"
	"strings"
	"sync"
)

// UncheckedColumn is a column that was empty in the whole leading sample of a sheet (see
// SampleFill), so it stayed untouched, while its later cells hold personal data. The saved
// file still has those values: the user is told to switch the column to «Текст» or hide it.
// Only the counts and categories are kept, never the values.
type UncheckedColumn struct {
	Sheet      string   `json:"sheet"`
	Column     int      `json:"column"` // 1-based
	Header     string   `json:"header"`
	Cells      int      `json:"cells"`      // checked cells with PII
	Checked    int      `json:"checked"`    // non-empty cells checked
	Categories []string `json:"categories"` // canonical categories, the most frequent first
}

// UncheckedColumns collects UncheckedColumn reports while a file is processed. Pass it in the
// processing options under "unchecked_columns"; it is safe for concurrent use.
type UncheckedColumns struct {
	mu   sync.Mutex
	cols []UncheckedColumn
}

func (u *UncheckedColumns) add(c UncheckedColumn) {
	u.mu.Lock()
	u.cols = append(u.cols, c)
	u.mu.Unlock()
}

// List returns the collected reports.
func (u *UncheckedColumns) List() []UncheckedColumn {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]UncheckedColumn(nil), u.cols...)
}

// lateColumnCheck watches, while a sheet is written, the columns the sample said nothing
// about: untouched columns with no filled cell in a sample that was cut at
// SheetSampleMaxRows. It keeps the first SheetSampleRows values of each and, at the end,
// reports the ones where they hold PII. It costs nothing when there are no such columns.
type lateColumnCheck struct {
	sheet   string
	headers []string
	values  map[int][]string // column index -> first non-empty values
}

func newLateColumnCheck(sheet string, headers []string, colTypes []ColumnType, disabled map[int]bool, sample [][]string, dataStart int, options map[string]interface{}) *lateColumnCheck {
	if _, ok := options["unchecked_columns"].(*UncheckedColumns); !ok {
		return nil
	}
	if len(sample) < SheetSampleMaxRows {
		return nil // the sample is the whole sheet or filled every column
	}
	filled := make(map[int]bool)
	for _, row := range sample[min(dataStart, len(sample)):] {
		for i, v := range row {
			if strings.TrimSpace(v) != "" {
				filled[i] = true
			}
		}
	}
	c := &lateColumnCheck{sheet: sheet, headers: headers, values: make(map[int][]string)}
	for i := range headers {
		if filled[i] || disabled[i+1] || (i < len(colTypes) && colTypes[i] != ColUnknown) {
			continue
		}
		c.values[i] = nil
	}
	if len(c.values) == 0 {
		return nil
	}
	return c
}

// row looks at a data row before it is anonymized.
func (c *lateColumnCheck) row(row []string) {
	if c == nil {
		return
	}
	for i, vals := range c.values {
		if i < len(row) && len(vals) < SheetSampleRows {
			if v := strings.TrimSpace(row[i]); v != "" {
				c.values[i] = append(vals, v)
			}
		}
	}
}

// report adds the columns whose values hold PII to the "unchecked_columns" collector.
func (c *lateColumnCheck) report(options map[string]interface{}) {
	if c == nil {
		return
	}
	out, _ := options["unchecked_columns"].(*UncheckedColumns)
	cols := make([]int, 0, len(c.values))
	for i := range c.values {
		cols = append(cols, i)
	}
	slices.Sort(cols)
	for _, i := range cols {
		vals := c.values[i]
		if len(vals) == 0 {
			continue
		}
		scan := newSampleScan(vals)
		header := ""
		if i < len(c.headers) {
			header = c.headers[i]
		}
		col := UncheckedColumn{Sheet: c.sheet, Column: i + 1, Header: header, Checked: len(vals)}
		// A mixed column (ColFreeText) is described by what the search finds in it.
		if ct := detectColumnType(header, vals, scan); ct != ColUnknown && ct != ColFreeText {
			col.Cells = len(vals)
			col.Categories = []string{ct.String()}
		} else if hint, ok := scan.textHint(); ok {
			col.Cells = hint.Cells
			col.Categories = hint.Categories
		} else {
			continue
		}
		out.add(col)
	}
}
