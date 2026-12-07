package workload

import (
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestSizing(t *testing.T) {
	for _, c := range []struct {
		cpus    int
		ram     int64
		workers int
		limit   int64
	}{
		{1, 2 * gib, 1, 768 * mib},
		{2, 4 * gib, 1, gib},
		{8, 4 * gib, 2, gib},
		{8, 8 * gib, 4, 2 * gib},
		{18, 24 * gib, 8, 4 * gib},
		{4, 0, 2, 0},
	} {
		if got := workersFor(c.cpus, c.ram); got != c.workers {
			t.Errorf("workersFor(%d, %d) = %d, want %d", c.cpus, c.ram, got, c.workers)
		}
		if got := memoryLimitFor(c.ram); got != c.limit {
			t.Errorf("memoryLimitFor(%d) = %d, want %d", c.ram, got, c.limit)
		}
	}
	// Zero means unknown, which is fine where detection is not implemented.
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		if totalRAM() < 256*mib {
			t.Errorf("physical memory not detected: %d", totalRAM())
		}
	}
}

func emitN(n int) func(func(int) bool) error {
	return func(emit func(int) bool) error {
		for i := range n {
			if !emit(i) {
				return nil
			}
		}
		return nil
	}
}

func TestOrderedKeepsOrderAndBoundsInFlight(t *testing.T) {
	const workers = 4
	var inFlight, peak atomic.Int64
	next := 0
	err := Ordered(workers, func(emit func(int) bool) error {
		for i := range 500 {
			n := inFlight.Add(1)
			peak.Store(max(peak.Load(), n))
			if !emit(i) {
				break
			}
		}
		return nil
	}, func(i int) int {
		if i%7 == 0 {
			time.Sleep(time.Millisecond)
		}
		return i
	}, func(i int) bool {
		if i != next {
			t.Errorf("got %d, want %d", i, next)
		}
		next++
		inFlight.Add(-1)
		return true
	})
	if err != nil || next != 500 {
		t.Fatalf("err=%v next=%d", err, next)
	}
	if peak.Load() > 2*workers+2 {
		t.Errorf("%d jobs in flight", peak.Load())
	}
}

func TestOrderedStopsErrorsAndPanics(t *testing.T) {
	before := runtime.NumGoroutine()

	seen := 0
	if err := Ordered(3, emitN(1000), func(i int) int { return i }, func(int) bool { seen++; return seen < 10 }); err != nil || seen != 10 {
		t.Errorf("early stop: err=%v seen=%d", err, seen)
	}

	want := errors.New("boom")
	if err := Ordered(3, func(emit func(int) bool) error { emit(1); return want },
		func(i int) int { return i }, func(int) bool { return true }); !errors.Is(err, want) {
		t.Errorf("produce error lost: %v", err)
	}

	mustPanic := func(name string, fn func()) {
		defer func() {
			if recover() == nil {
				t.Errorf("%s: panic lost", name)
			}
		}()
		fn()
	}
	id, yes := func(i int) int { return i }, func(int) bool { return true }
	mustPanic("work", func() { _ = Ordered(3, emitN(100), func(i int) int { panic("w") }, yes) })
	mustPanic("produce", func() { _ = Ordered(3, func(func(int) bool) error { panic("p") }, id, yes) })
	mustPanic("consume", func() { _ = Ordered(3, emitN(100), id, func(int) bool { panic("c") }) })
	mustPanic("run", func() { Run(func() { panic("r") }) })

	for range 100 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("goroutines leaked: %d → %d", before, runtime.NumGoroutine())
}
