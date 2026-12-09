package detector

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"dep_service/pkg/workload"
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
	workers := min(workload.Workers(), len(texts))
	if len(texts) < personIndexMinParallel {
		workers = 1
	}
	if workers == 1 {
		for i, t := range texts {
			found[i] = findFIOAnchors(t)
		}
	} else {
		const span = 32 // texts per job
		_ = workload.Ordered(workers, func(emit func(int) bool) error {
			for i := 0; i < len(texts) && emit(i); i += span {
			}
			return nil
		}, func(start int) struct{} {
			for i := start; i < min(start+span, len(texts)); i++ {
				found[i] = findFIOAnchors(texts[i])
			}
			return struct{}{}
		}, func(struct{}) bool { return true })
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

const (
	// matchCacheMaxText is the longest text worth caching; matchCacheMaxBytes bounds the cache.
	matchCacheMaxText  = 4096
	matchCacheMaxBytes = 24 << 20
)

// matchCache remembers the matches of texts already analyzed against the current index.
// It lives in memory only, exactly as long as the index itself. It has two generations:
// when the current one is full it becomes the previous one, so values analyzed just
// before (a batch prefetched for the next rows) are not lost; the older ones are dropped.
type matchCache struct {
	mu    sync.RWMutex
	m     map[string][]TextMatch
	prev  map[string][]TextMatch
	bytes int
}

func (c *matchCache) get(text string) ([]TextMatch, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if v, ok := c.m[text]; ok {
		return v, true
	}
	v, ok := c.prev[text]
	return v, ok
}

func (c *matchCache) put(text string, v []TextMatch) {
	if len(text) > matchCacheMaxText {
		return
	}
	size := len(text) + 64 + 72*len(v)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.m[text]; ok {
		return
	}
	if c.m == nil || c.bytes+size > matchCacheMaxBytes {
		// Rotate rather than freeze: rows are processed in order, so the recent
		// values (and a batch prefetched for the next rows) matter most.
		c.prev = c.m
		c.m = make(map[string][]TextMatch)
		c.bytes = 0
	}
	// The text may be a substring of a much larger buffer, which the cache must not keep alive.
	text = strings.Clone(text)
	v = slices.Clone(v)
	for i := range v {
		if m := &v[i]; m.Start >= 0 && m.Start <= m.End && m.End <= len(text) && text[m.Start:m.End] == m.Value {
			m.Value = text[m.Start:m.End]
		} else {
			m.Value = strings.Clone(m.Value)
			size += len(m.Value)
		}
	}
	c.m[text] = v
	c.bytes += size
}

// reset drops everything: a new person changes what the same text matches.
func (c *matchCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m != nil || c.prev != nil {
		c.m, c.prev, c.bytes = nil, nil, 0
	}
}

// CachedTextMatches reports whether FindTextMatchesInContext(text, nil, idx) is cached.
func (idx *PersonIndex) CachedTextMatches(text string) bool {
	if idx == nil {
		return false
	}
	_, ok := idx.matches.get(text)
	return ok
}
