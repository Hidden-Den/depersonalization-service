package detector

import (
	"runtime"
	"sync"
	"sync/atomic"
)

const (
	// personIndexBatchTexts and personIndexBatchBytes bound the texts queued before they are analyzed.
	personIndexBatchTexts = 2048
	personIndexBatchBytes = 1 << 20
	// personIndexMinParallel is the smallest batch worth spreading over several goroutines.
	personIndexMinParallel = 16
)

// personTextQueue collects texts passed to AddText so they are analyzed in parallel batches.
// Building an index is single-goroutine; reading a built one may be concurrent,
// so the first reader drains the queue under mu.
type personTextQueue struct {
	mu      sync.Mutex
	pending atomic.Bool
	texts   []string
	bytes   int
}

func (idx *PersonIndex) enqueueText(text string) {
	q := &idx.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	q.texts = append(q.texts, text)
	q.bytes += len(text)
	q.pending.Store(true)
	if len(q.texts) >= personIndexBatchTexts || q.bytes >= personIndexBatchBytes {
		idx.drainLocked()
	}
}

// flush analyzes all queued texts. It must run before any read of the index.
func (idx *PersonIndex) flush() {
	if !idx.queue.pending.Load() {
		return
	}
	idx.queue.mu.Lock()
	defer idx.queue.mu.Unlock()
	idx.drainLocked()
}

func (idx *PersonIndex) drainLocked() {
	q := &idx.queue
	texts := q.texts
	if len(texts) == 0 {
		return
	}
	found := make([][]string, len(texts))
	workers := min(runtime.GOMAXPROCS(0), len(texts))
	if len(texts) < personIndexMinParallel {
		workers = 1
	}
	if workers == 1 {
		for i, t := range texts {
			found[i] = findFIOAnchors(t)
		}
	} else {
		var next atomic.Int64
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					i := int(next.Add(1)) - 1
					if i >= len(texts) {
						return
					}
					found[i] = findFIOAnchors(texts[i])
				}
			}()
		}
		wg.Wait()
	}
	for _, anchors := range found {
		for _, a := range anchors {
			idx.addFIOString(a)
		}
	}
	clear(q.texts)
	q.texts = q.texts[:0]
	q.bytes = 0
	q.pending.Store(false)
}

// findFIOAnchors returns the FIO values in text confident enough to be indexed.
func findFIOAnchors(text string) []string {
	var anchors []scoredCandidate
	for _, c := range findScoredCandidates(text, fioIndexDisabledMap, false) {
		if c.Type == EntityFIO && c.Score >= 0.8 {
			anchors = append(anchors, c)
		}
	}
	if len(anchors) == 0 {
		return nil
	}
	anchors = resolveCandidateOverlaps(anchors)
	out := make([]string, len(anchors))
	for i, a := range anchors {
		out[i] = a.Value
	}
	return out
}
