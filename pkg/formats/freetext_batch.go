package formats

import (
	"strings"
	"sync"
	"sync/atomic"

	"dep_service/pkg/detector"
	"dep_service/pkg/workload"
)

const (
	// freeTextBatchRows is how many rows are held back so their free-text cells
	// can be analyzed in parallel before the rows are written in order.
	freeTextBatchRows = 512
	// freeTextMinParallel is the smallest number of new values worth spreading
	// over several goroutines.
	freeTextMinParallel = 32
)

// FreeTextWorkers is the number of goroutines that analyze free-text cells. It follows
// the application-wide policy of workload.Workers, so the computer stays usable.
func FreeTextWorkers() int {
	return workload.Workers()
}

// FreeTextBatch defers per-row work so the free-text cells of a whole batch are
// analyzed in parallel first; the deferred work then runs in the original order
// and finds every detection result in the PersonIndex cache. Rows of sheets
// without free-text columns are handled at once, with no buffering.
type FreeTextBatch struct {
	idx   *detector.PersonIndex
	cols  []int // 0-based free-text columns
	work  []func() error
	texts []string
}

// NewFreeTextBatch prepares batching for a sheet. It returns the index the caller
// must pass to ApplyCellExcludingInContext: idx itself, or a new empty one when
// idx is nil and the sheet has free-text columns (an empty index finds the same
// matches as nil, and it carries the cache).
func NewFreeTextBatch(colTypes []ColumnType, disabled map[int]bool, idx *detector.PersonIndex) (*FreeTextBatch, *detector.PersonIndex) {
	b := &FreeTextBatch{idx: idx}
	for i, ct := range colTypes {
		if ct == ColFreeText && !disabled[i+1] {
			b.cols = append(b.cols, i)
		}
	}
	if len(b.cols) == 0 {
		return b, idx
	}
	if b.idx == nil {
		b.idx = detector.NewPersonIndex()
	}
	return b, b.idx
}

// Active reports whether the sheet has free-text columns, i.e. whether Do defers work.
func (b *FreeTextBatch) Active() bool {
	return b != nil && len(b.cols) > 0
}

// Do runs fn for a row with the given cell values, now or at the next Flush.
// cells must not be modified until then.
func (b *FreeTextBatch) Do(cells []string, fn func() error) error {
	if b == nil || len(b.cols) == 0 {
		return fn()
	}
	for _, c := range b.cols {
		if c < len(cells) {
			b.texts = append(b.texts, cells[c])
		}
	}
	b.work = append(b.work, fn)
	if len(b.work) >= freeTextBatchRows {
		return b.Flush()
	}
	return nil
}

// Flush analyzes the pending free-text cells and runs the deferred row work in order.
func (b *FreeTextBatch) Flush() error {
	if b == nil || len(b.work) == 0 {
		return nil
	}
	PrefetchFreeText(b.idx, b.texts)
	work := b.work
	b.work = b.work[:0]
	clear(b.texts)
	b.texts = b.texts[:0]
	for i, fn := range work {
		work[i] = nil
		if err := fn(); err != nil {
			return err
		}
	}
	return nil
}

// PrefetchFreeText analyzes the distinct, not yet cached values of texts in
// parallel, filling idx's cache for the sequential pass that follows.
func PrefetchFreeText(idx *detector.PersonIndex, texts []string) {
	if idx == nil || len(texts) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(texts))
	todo := make([]string, 0, len(texts))
	for _, t := range texts {
		if strings.TrimSpace(t) == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		if !idx.CachedTextMatches(t) {
			todo = append(todo, t)
		}
	}
	workers := min(FreeTextWorkers(), len(todo))
	if len(todo) < freeTextMinParallel || workers < 2 {
		return // the sequential pass analyzes them as it goes
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(todo) {
					return
				}
				detector.FindTextMatchesInContext(todo[i], nil, idx)
			}
		}()
	}
	wg.Wait()
}
