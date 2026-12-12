package formats

import (
	"slices"
	"sort"
	"strings"
	"sync"

	"dep_service/pkg/detector"
	"dep_service/pkg/workload"
)

// ColumnTextHint reports PII found inside the sample cells of a column whose type was not
// recognized. Such a column stays untouched in the «Авто» mode; the hint lets the user
// switch it to free-text search («Текст») knowingly. Only the counts and the categories are
// kept, never the values.
type ColumnTextHint struct {
	ColumnIndex int      `json:"columnIndex"` // 1-based
	Cells       int      `json:"cells"`       // sample cells with PII
	Sampled     int      `json:"sampled"`     // non-empty sample cells
	Categories  []string `json:"categories"`  // canonical categories, the most frequent first
}

// hintMinDateCells is how many cells must hold a date for dates alone to raise a hint:
// a column of event dates is not personal by itself.
const hintMinDateCells = 3

// sampleScan holds the detector's matches for the non-empty sample cells of one column. It
// is computed at most once and shared by the content-based typing (detectFallbackColumnType)
// and the free-text hint, so the hint costs no extra detection pass.
type sampleScan struct {
	samples []string
	done    bool
	idx     *detector.PersonIndex
	cells   []string               // trimmed non-empty samples
	matches [][]detector.TextMatch // detector matches, aligned with cells
}

func newSampleScan(samples []string) *sampleScan {
	return &sampleScan{samples: samples}
}

func (s *sampleScan) run() {
	if s.done {
		return
	}
	s.done = true
	s.idx = detector.NewPersonIndex()
	for _, v := range s.samples {
		if v = strings.TrimSpace(v); v != "" {
			s.cells = append(s.cells, v)
			s.idx.AddText(v)
		}
	}
	s.matches = make([][]detector.TextMatch, len(s.cells))
	for i, v := range s.cells {
		s.matches[i] = detector.FindTextMatchesInContext(v, nil, s.idx)
	}
}

// textHint counts the cells where free-text search would find PII: the detector's matches
// refined the way the «Текст» mode refines them. Dates alone need hintMinDateCells cells.
func (s *sampleScan) textHint() (ColumnTextHint, bool) {
	s.run()
	var h ColumnTextHint
	h.Sampled = len(s.cells)
	cellsByCat := make(map[string]int)
	dateOnlyCells := 0
	for i, v := range s.cells {
		found := refineTextMatches(v, slices.Clone(s.matches[i]), nil, s.idx)
		if len(found) == 0 {
			continue
		}
		seen := make(map[string]bool)
		nonDate := false
		for _, m := range found {
			cat := NormalizeCategoryKey(string(m.EntityType))
			if cat != string(detector.EntityDate) {
				nonDate = true
			}
			if !seen[cat] {
				seen[cat] = true
				cellsByCat[cat]++
			}
		}
		h.Cells++
		if !nonDate {
			dateOnlyCells++
		}
	}
	if h.Cells == 0 || (h.Cells == dateOnlyCells && dateOnlyCells < hintMinDateCells) {
		return ColumnTextHint{}, false
	}
	for cat := range cellsByCat {
		h.Categories = append(h.Categories, cat)
	}
	sort.Slice(h.Categories, func(i, j int) bool {
		a, b := h.Categories[i], h.Categories[j]
		if cellsByCat[a] != cellsByCat[b] {
			return cellsByCat[a] > cellsByCat[b]
		}
		return a < b
	})
	return h, true
}

// columnSamples returns the first SheetSampleRows trimmed non-empty values of column i in rows.
func columnSamples(rows [][]string, i int) []string {
	var samples []string
	for _, row := range rows {
		if len(samples) >= SheetSampleRows {
			break
		}
		if i < len(row) {
			if v := strings.TrimSpace(row[i]); v != "" {
				samples = append(samples, v)
			}
		}
	}
	return samples
}

// forEachColumn calls fn for columns 0..n-1 on up to workload.Workers() goroutines.
func forEachColumn(n int, fn func(i int)) {
	workers := min(workload.Workers(), n)
	if workers <= 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				fn(i)
			}
		}()
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}
