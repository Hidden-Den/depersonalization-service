package perftest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"dep_service/internal/domain"
	"dep_service/internal/service/inspector"
	"dep_service/internal/service/keymanager"
	"dep_service/internal/service/preview"
	"dep_service/internal/service/processor"
)

// TestLargeTables times the user-facing steps (open/inspect, first preview
// page, deep preview page, free-text categories, full processing) on large
// generated tables in every table format.
//
// Opt-in, since it writes hundreds of megabytes and runs for minutes:
//
//	DEP_PERF=1 go test -mod=vendor ./internal/perftest -run TestLargeTables -v -timeout 60m
//
// Knobs: DEP_PERF_ROWS (data rows per sheet, default 100000), DEP_PERF_SHEETS
// (default 2), DEP_PERF_FORMATS (comma list: csv,xlsx,ods,xlsb,xls),
// DEP_PERF_DIR (where generated files are kept between runs), DEP_PERF_FILE
// (time one existing file instead), DEP_PERF_STEPS (comma list of steps to
// run after inspect: preview,categories,process), DEP_PERF_PROF (CPU profile
// path) with DEP_PERF_PROF_STEP (step to profile) and DEP_PERF_PROF_SECS
// (profile at most this long, default 90).
func TestLargeTables(t *testing.T) {
	if os.Getenv("DEP_PERF") != "1" {
		t.Skip("set DEP_PERF=1 to run large-file timing tests")
	}
	if file := os.Getenv("DEP_PERF_FILE"); file != "" {
		runPerf(t, file, 0)
		return
	}

	rows := envInt("DEP_PERF_ROWS", 100000)
	sheets := envInt("DEP_PERF_SHEETS", 2)
	dir := os.Getenv("DEP_PERF_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "dep_perf")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	formats := []string{"csv", "xlsx", "ods", "xlsb", "xls"}
	if f := os.Getenv("DEP_PERF_FORMATS"); f != "" {
		formats = strings.Split(f, ",")
	}

	for _, ext := range formats {
		ext := strings.TrimSpace(ext)
		path := filepath.Join(dir, fmt.Sprintf("perf_%d_%d.%s", sheets, rows, ext))
		if _, err := os.Stat(path); err != nil {
			start := time.Now()
			var genErr error
			switch ext {
			case "csv":
				genErr = writeCSV(path, rows*sheets)
			case "xlsx":
				genErr = writeXLSX(path, sheets, rows)
			case "ods":
				genErr = writeODS(path, sheets, rows)
			case "xlsb":
				genErr = writeXLSB(path, sheets, rows)
			case "xls":
				genErr = writeXLS(path, sheets, rows)
			default:
				t.Fatalf("unknown format %q", ext)
			}
			if genErr != nil {
				_ = os.Remove(path)
				t.Fatalf("generate %s: %v", ext, genErr)
			}
			t.Logf("generated %s in %v", path, time.Since(start).Round(time.Millisecond))
		}
		t.Run(ext, func(t *testing.T) { runPerf(t, path, rows) })
	}
}

func runPerf(t *testing.T, path string, rowsPerSheet int) {
	ctx := context.Background()
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("file %s, %.1f MiB", filepath.Base(path), float64(stat.Size())/(1<<20))

	peak := startHeapSampler()
	defer peak.stop()

	want := map[string]bool{"preview": true, "categories": true, "process": true}
	if v := os.Getenv("DEP_PERF_STEPS"); v != "" {
		want = map[string]bool{}
		for _, s := range strings.Split(v, ",") {
			want[strings.TrimSpace(s)] = true
		}
	}
	profStep := os.Getenv("DEP_PERF_PROF_STEP")
	step := func(name string, fn func() error) {
		peak.reset()
		if prof := os.Getenv("DEP_PERF_PROF"); prof != "" && strings.HasPrefix(name, profStep) {
			profStep = "\x00" // profile the first matching step only
			stopProf := startCPUProfile(t, prof, time.Duration(envInt("DEP_PERF_PROF_SECS", 90))*time.Second)
			defer stopProf()
		}
		start := time.Now()
		if err := fn(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%-22s %9v  peak heap %6.0f MiB", name, time.Since(start).Round(time.Millisecond), float64(peak.max())/(1<<20))
	}

	var info *domain.FileInfo
	step("inspect", func() error {
		var err error
		info, err = inspector.New().Inspect(ctx, path)
		return err
	})
	sheet := info.ActiveSheet
	t.Logf("rows=%d sheets=%d entities=%d", info.RowCount, len(info.Sheets), len(info.Entities))
	if rowsPerSheet > 0 && !strings.HasSuffix(path, ".csv") && !strings.HasSuffix(path, ".xls") && info.RowCount != rowsPerSheet {
		t.Errorf("row count = %d, want %d", info.RowCount, rowsPerSheet)
	}

	pv := preview.New()
	salt := "perf-salt"
	// DEP_PERF_FREETEXT names a column the user switches to free-text search
	// (e.g. "Комментарий"); by default no column is searched as free text.
	var pvOpts domain.PreviewOptions
	var columnModes map[string]map[int]string
	if name := os.Getenv("DEP_PERF_FREETEXT"); name != "" {
		col := headerIndex(info.Headers, name)
		if col <= 0 {
			t.Fatalf("free-text column %q not found in %v", name, info.Headers)
		}
		pvOpts.FreeTextCols = []int{col}
		columnModes = map[string]map[int]string{"": {col: "free_text"}}
		for _, sh := range info.Sheets {
			columnModes[sh.Name] = map[int]string{col: "free_text"}
		}
		t.Logf("free-text column %q (#%d)", name, col)
	}
	if want["preview"] {
		step("preview first page", func() error {
			_, err := pv.GetSheetRowsWithOptions(ctx, path, sheet, 0, 50, salt, pvOpts)
			return err
		})
		step("preview first page #2", func() error {
			_, err := pv.GetSheetRowsWithOptions(ctx, path, sheet, 0, 50, salt, pvOpts)
			return err
		})
		deep := info.RowCount / 2
		step("preview deep page", func() error {
			rows, err := pv.GetSheetRowsWithOptions(ctx, path, sheet, deep, 50, salt, pvOpts)
			if err == nil && len(rows) == 0 {
				return fmt.Errorf("no rows at offset %d", deep)
			}
			return err
		})
	}

	if col := headerIndex(info.Headers, "Комментарий"); col > 0 && want["categories"] {
		step("free-text categories", func() error {
			_, err := pv.GetFreeTextCategories(ctx, path, sheet, col)
			return err
		})
	}

	if !want["process"] {
		return
	}
	ext := filepath.Ext(path)
	outExt := processor.ValidTargetExtensions(ext)[0]
	out := filepath.Join(t.TempDir(), "out"+outExt)
	proc := processor.New(keymanager.New(), inspector.New())
	step("process", func() error {
		_, err := proc.Process(ctx, domain.ProcessOptions{
			InputPath:          path,
			OutputPath:         out,
			Salt:               salt,
			ColumnModesBySheet: columnModes,
		}, func(int, int, int) {})
		return err
	})
	if st, err := os.Stat(out); err == nil {
		t.Logf("output %.1f MiB", float64(st.Size())/(1<<20))
	}
}

// startCPUProfile writes a CPU profile to path until the returned stop
// function runs or max elapses, whichever comes first.
func startCPUProfile(t *testing.T, path string, max time.Duration) func() {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			pprof.StopCPUProfile()
			_ = f.Close()
			t.Logf("cpu profile written to %s", path)
		})
	}
	time.AfterFunc(max, stop)
	return stop
}

func headerIndex(headers []string, name string) int {
	for i, h := range headers {
		if h == name {
			return i + 1
		}
	}
	return 0
}

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil && v > 0 {
		return v
	}
	return def
}

type heapSampler struct {
	peak atomic.Uint64
	done chan struct{}
}

func startHeapSampler() *heapSampler {
	s := &heapSampler{done: make(chan struct{})}
	go func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		var ms runtime.MemStats
		for {
			select {
			case <-s.done:
				return
			case <-tick.C:
				runtime.ReadMemStats(&ms)
				for {
					cur := s.peak.Load()
					if ms.HeapAlloc <= cur || s.peak.CompareAndSwap(cur, ms.HeapAlloc) {
						break
					}
				}
			}
		}
	}()
	return s
}

func (s *heapSampler) reset()      { runtime.GC(); s.peak.Store(0) }
func (s *heapSampler) max() uint64 { return s.peak.Load() }
func (s *heapSampler) stop()       { close(s.done) }
