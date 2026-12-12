package formats

import (
	"github.com/extrame/xls"

	"dep_service/pkg/workload"
)

// xlsRowsBlock is how many rows of an .xls sheet go to a worker at once.
const xlsRowsBlock = 512

// xlsSheetSource adapts a parsed .xls worksheet to the sheet pipeline.
type xlsSheetSource struct {
	sheet   *xls.WorkSheet
	rows    int
	workers int
	err     error
}

func newXLSSheetSource(sheet *xls.WorkSheet) *xlsSheetSource {
	rows := 0
	if int(sheet.MaxRow) > 0 || safeGetXLSRow(sheet, 0) != nil {
		rows = int(sheet.MaxRow) + 1
	}
	return &xlsSheetSource{sheet: sheet, rows: rows}
}

func (s *xlsSheetSource) Err() error       { return s.err }
func (s *xlsSheetSource) SetWorkers(n int) { s.workers = n }

func (s *xlsSheetSource) row(r int) []string {
	return getXLSRowValues(safeGetXLSRow(s.sheet, r))
}

// sample returns the leading rows: n of them when n > 0, otherwise the sample the columns
// are typed from (see SampleFill).
func (s *xlsSheetSource) sample(n int) [][]string {
	var out [][]string
	cut := sampleCut{limit: n}
	for r := 0; r < s.rows && !cut.Done(); r++ {
		row := s.row(r)
		out = append(out, row)
		cut.Add(row)
	}
	return out
}

// RowsPrepared iterates over the rows in order. The workbook is read on the
// calling goroutine; prepare (the free-text prefetch) runs on blocks of rows in
// parallel. need is not used: an .xls sheet is already decoded in memory.
func (s *xlsSheetSource) RowsPrepared(_ func(col int) bool, prepare func(rows [][]string)) func(yield func([]string) bool) {
	return func(yield func([]string) bool) {
		s.err = nil
		if prepare == nil {
			for r := 0; r < s.rows; r++ {
				if !yield(s.row(r)) {
					return
				}
			}
			return
		}
		workers := s.workers
		if workers == 0 {
			workers = workload.Workers()
		}
		s.err = workload.Ordered(workers, func(emit func([][]string) bool) error {
			block := make([][]string, 0, xlsRowsBlock)
			for r := 0; r < s.rows; r++ {
				block = append(block, s.row(r))
				if len(block) == xlsRowsBlock {
					if !emit(block) {
						return nil
					}
					block = make([][]string, 0, xlsRowsBlock)
				}
			}
			if len(block) > 0 {
				emit(block)
			}
			return nil
		}, func(b [][]string) [][]string {
			prepare(b)
			return b
		}, func(b [][]string) bool {
			for _, row := range b {
				if !yield(row) {
					return false
				}
			}
			return true
		})
	}
}
