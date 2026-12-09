// Package workload sizes heavy background work to the machine: how many cores it may use,
// how much memory the Go heap should aim for, and at what thread priority it runs, so that
// the computer stays usable while a large file is processed.
package workload

import (
	"math"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

const (
	mib = int64(1) << 20
	gib = int64(1) << 30

	// maxWorkers caps parallelism: beyond it file processing is limited by its serial part.
	maxWorkers = 8
	// lowRAM is the physical memory below which parallelism and the heap are kept small.
	lowRAM = 6 * gib
)

// Workers returns how many goroutines a heavy operation may keep busy: about half of the
// cores, and at most two on machines with little memory.
func Workers() int {
	return workersFor(runtime.GOMAXPROCS(0), totalRAM())
}

func workersFor(cpus int, ram int64) int {
	n := min(max(cpus/2, 1), maxWorkers)
	if ram > 0 && ram < lowRAM {
		n = min(n, 2)
	}
	return n
}

// memoryLimitFor returns the soft heap limit for a machine: a quarter of its memory within
// [768 MiB, 4 GiB]. 0 means memory size is unknown and no limit applies.
func memoryLimitFor(ram int64) int64 {
	if ram <= 0 {
		return 0
	}
	return min(max(ram/4, 768*mib), 4*gib)
}

// ApplyMemoryLimit sets the soft memory limit of the process. The limit never fails an
// allocation: it only makes the garbage collector work harder when the heap gets close to it.
// A limit given by the user via GOMEMLIMIT wins.
func ApplyMemoryLimit() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	if limit := memoryLimitFor(totalRAM()); limit > 0 && debug.SetMemoryLimit(-1) == math.MaxInt64 {
		debug.SetMemoryLimit(limit)
	}
}

var totalRAM = sync.OnceValue(physicalMemory)

// threadsReturned counts background threads given back to the runtime's pool; tests read it.
var threadsReturned atomic.Int64

// goLow runs fn in a goroutine on its own OS thread with lowered priority. Afterwards the
// thread gets its priority back and returns to the runtime's pool.
//
// The thread must not be destroyed on macOS: a Go thread may earlier have run calls into
// Wails' Objective-C code, and when it exits the system drains its autorelease pool, which
// can release an object again and crash the whole app (objc_release in _pthread_exit). Only
// when the priority cannot be restored (Linux refuses to lower niceness without privileges)
// does the thread stay locked, so the runtime destroys it and no goroutine inherits the
// lowered priority; there is no Objective-C there.
func goLow(fn func()) {
	go func() {
		runtime.LockOSThread()
		restore := lowerThreadPriority()
		defer func() {
			if restore() {
				threadsReturned.Add(1)
				runtime.UnlockOSThread()
			}
		}()
		fn()
	}()
}

// Run executes fn at lowered priority and waits for it. A panic in fn is re-raised in the caller.
func Run(fn func()) {
	done := make(chan struct{})
	var failure any
	goLow(func() {
		defer close(done)
		defer func() { failure = recover() }()
		fn()
	})
	<-done
	if failure != nil {
		panic(failure)
	}
}

// Ordered runs a bounded parallel pipeline. produce calls emit for every job in order, up to
// `workers` goroutines turn jobs into results, and consume receives the results in job order
// on the calling goroutine. emit and consume return false to stop early. At most about
// 2×workers jobs are in flight, which bounds memory. All goroutines have finished when Ordered
// returns; a panic in produce or work is re-raised in the caller.
func Ordered[J, R any](workers int, produce func(emit func(J) bool) error, work func(J) R, consume func(R) bool) error {
	workers = max(workers, 1)
	type slot struct {
		job     J
		res     R
		failure any
		done    chan struct{}
	}
	var (
		jobs       = make(chan *slot, workers)
		order      = make(chan *slot, workers)
		stop       = make(chan struct{})
		wg         sync.WaitGroup
		produceErr error
		failure    any
	)

	wg.Add(workers + 1)
	for range workers {
		goLow(func() {
			defer wg.Done()
			for s := range jobs {
				func() {
					defer close(s.done)
					defer func() { s.failure = recover() }()
					s.res = work(s.job)
				}()
			}
		})
	}
	goLow(func() {
		defer wg.Done()
		defer close(order)
		defer close(jobs)
		defer func() { failure = recover() }()
		produceErr = produce(func(j J) bool {
			s := &slot{job: j, done: make(chan struct{})}
			select {
			case order <- s:
			case <-stop:
				return false
			}
			select {
			case jobs <- s:
				return true
			case <-stop:
				return false
			}
		})
	})

	func() {
		// Also on a panic in consume: release the goroutines before it propagates.
		defer wg.Wait()
		defer close(stop)
		for s := range order {
			<-s.done
			if s.failure != nil {
				panic(s.failure)
			}
			if !consume(s.res) {
				return
			}
		}
	}()
	if failure != nil {
		panic(failure)
	}
	return produceErr
}
