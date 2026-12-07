package preview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/pkg/detector"
	"dep_service/pkg/formats"
)

func TestWRK186_CacheLifecycleAndInvalidation(t *testing.T) {
	ctx := context.Background()
	svc := New()

	dir := t.TempDir()
	csvA := filepath.Join(dir, "a.csv")
	csvB := filepath.Join(dir, "b.csv")
	bodyA := "ФИО,Комментарий\nПетров Иван Сергеевич,Передать Петрову документ\n"
	bodyB := "ФИО,Комментарий\nСидорова Анна Ивановна,Передать Сидоровой документ\n"
	if err := os.WriteFile(csvA, []byte(bodyA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(csvB, []byte(bodyB), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. First request populates cache.
	if _, err := svc.GetSheetRowsWithOptions(ctx, csvA, "", 0, 10, "salt", domain.PreviewOptions{FreeTextCols: []int{2}}); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	len1 := len(svc.personCache)
	path1 := svc.cachedPath
	var origKey personIndexCacheKey
	var origPtr *detector.PersonIndex
	for k, v := range svc.personCache {
		origKey = k
		origPtr = v
	}
	svc.mu.Unlock()
	if len1 != 1 || path1 != filepath.Clean(csvA) || origPtr == nil {
		t.Fatalf("expected 1 cached entry for csvA, got len=%d path=%q", len1, path1)
	}

	// 2. Category exclusion does NOT create a new cache entry (reuses exact same key & pointer).
	if _, err := svc.GetSheetRowsWithOptions(ctx, csvA, "", 0, 10, "salt", domain.PreviewOptions{
		FreeTextCols:       []int{2},
		FreeTextExclusions: map[int][]string{2: {"DATE"}},
	}); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	len2 := len(svc.personCache)
	ptr2 := svc.personCache[origKey]
	svc.mu.Unlock()
	if len2 != 1 || ptr2 != origPtr {
		t.Fatalf("expected exclusion change to reuse exact cache entry (len=1, same ptr), got len=%d samePtr=%v", len2, ptr2 == origPtr)
	}

	// 3. GetFreeTextCategories with matching column set reuses the exact same cache entry & pointer.
	if _, err := svc.GetFreeTextCategories(ctx, csvA, "", 2); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	len3 := len(svc.personCache)
	ptr3 := svc.personCache[origKey]
	svc.mu.Unlock()
	if len3 != 1 || ptr3 != origPtr {
		t.Fatalf("expected GetFreeTextCategories to reuse exact cache entry (len=1, same ptr), got len=%d samePtr=%v", len3, ptr3 == origPtr)
	}

	// 4. Changing disabledCols creates a distinct cache key.
	if _, err := svc.GetSheetRowsWithOptions(ctx, csvA, "", 0, 10, "salt", domain.PreviewOptions{
		DisabledCols: []int{1},
		FreeTextCols: []int{2},
	}); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	len4 := len(svc.personCache)
	svc.mu.Unlock()
	if len4 != 2 {
		t.Fatalf("expected disabledCols change to create separate cache entry (len=2), got len=%d", len4)
	}

	// 5. Modifying file size/mtime evicts stale entries and builds a fresh entry (len=1, new pointer).
	newTime := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(csvA, []byte(bodyA+"Иванов Пётр,Запись 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(csvA, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetSheetRowsWithOptions(ctx, csvA, "", 0, 10, "salt", domain.PreviewOptions{FreeTextCols: []int{2}}); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	len5 := len(svc.personCache)
	var ptr5 *detector.PersonIndex
	for _, v := range svc.personCache {
		ptr5 = v
	}
	svc.mu.Unlock()
	if len5 != 1 || ptr5 == nil || ptr5 == origPtr {
		t.Fatalf("expected modified file to evict stale entries and rebuild (len=1, new ptr), got len=%d samePtr=%v", len5, ptr5 == origPtr)
	}

	// 6. Switching to another file evicts the previous file's PII from memory.
	if _, err := svc.GetSheetRowsWithOptions(ctx, csvB, "", 0, 10, "salt", domain.PreviewOptions{FreeTextCols: []int{2}}); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	lenB := len(svc.personCache)
	pathB := svc.cachedPath
	svc.mu.Unlock()
	if lenB != 1 || pathB != filepath.Clean(csvB) {
		t.Fatalf("expected file switch to evict csvA and cache only csvB (len=1), got len=%d path=%q", lenB, pathB)
	}

	// 7. ClearCache drops all entries from memory.
	svc.ClearCache()
	svc.mu.Lock()
	lenCleared := len(svc.personCache)
	pathCleared := svc.cachedPath
	svc.mu.Unlock()
	if lenCleared != 0 || pathCleared != "" {
		t.Fatalf("expected ClearCache to empty cache, got len=%d path=%q", lenCleared, pathCleared)
	}
}

func TestWRK186_CancelledAndFailedBuildsNotCached(t *testing.T) {
	svc := New()
	key := personIndexCacheKey{
		path:      "/tmp/nonexistent.xlsx",
		size:      100,
		sheetName: "Sheet1",
	}

	// 1. Cancelled context (both pre-cancelled and mid-execution) must not populate cache.
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.getOrBuildPersonIndex(cCtx, key, func(ctx context.Context) (*detector.PersonIndex, error) {
		return detector.NewPersonIndex(), nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	midCtx, midCancel := context.WithCancel(context.Background())
	if _, err := svc.getOrBuildPersonIndex(midCtx, key, func(ctx context.Context) (*detector.PersonIndex, error) {
		midCancel()
		return detector.NewPersonIndex(), nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected mid-build context.Canceled, got %v", err)
	}
	svc.mu.Lock()
	n1 := len(svc.personCache)
	svc.mu.Unlock()
	if n1 != 0 {
		t.Fatalf("cancelled build must not be cached, got len=%d", n1)
	}

	// 2. Failed build must not populate cache.
	wantErr := errors.New("boom")
	if _, err := svc.getOrBuildPersonIndex(context.Background(), key, func(ctx context.Context) (*detector.PersonIndex, error) {
		return nil, wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	svc.mu.Lock()
	n2 := len(svc.personCache)
	svc.mu.Unlock()
	if n2 != 0 {
		t.Fatalf("failed build must not be cached, got len=%d", n2)
	}

	// 3. Subsequent valid build succeeds and is cached.
	var calls atomic.Int32
	for i := 0; i < 2; i++ {
		idx, err := svc.getOrBuildPersonIndex(context.Background(), key, func(ctx context.Context) (*detector.PersonIndex, error) {
			calls.Add(1)
			return detector.NewPersonIndex(), nil
		})
		if err != nil || idx == nil {
			t.Fatalf("valid build failed: idx=%v err=%v", idx, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("expected buildFn called once (second hit cache), got %d", calls.Load())
	}

	// 4. Sheet change in XLSX creates distinct cache entry.
	f := excelize.NewFile()
	_ = f.SetSheetRow("Sheet1", "A1", &[]interface{}{"ФИО", "Комментарий"})
	_ = f.SetSheetRow("Sheet1", "A2", &[]interface{}{"Иванов Иван Иванович", "Передать Иванову"})
	_, _ = f.NewSheet("Sheet2")
	_ = f.SetSheetRow("Sheet2", "A1", &[]interface{}{"ФИО", "Комментарий"})
	_ = f.SetSheetRow("Sheet2", "A2", &[]interface{}{"Петров Пётр Петрович", "Передать Петрову"})
	xlsxPath := filepath.Join(t.TempDir(), "sheets.xlsx")
	if err := f.SaveAs(xlsxPath); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	svc.ClearCache()
	r1, err := svc.GetSheetRowsWithOptions(context.Background(), xlsxPath, "Sheet1", 0, 10, "s", domain.PreviewOptions{FreeTextCols: []int{2}})
	if err != nil || len(r1) != 1 {
		t.Fatalf("Sheet1 failed: %v", err)
	}
	r2, err := svc.GetSheetRowsWithOptions(context.Background(), xlsxPath, "Sheet2", 0, 10, "s", domain.PreviewOptions{FreeTextCols: []int{2}})
	if err != nil || len(r2) != 1 {
		t.Fatalf("Sheet2 failed: %v", err)
	}
	svc.mu.Lock()
	nSheets := len(svc.personCache)
	svc.mu.Unlock()
	if nSheets != 2 {
		t.Fatalf("expected 2 cache entries for 2 sheets, got %d", nSheets)
	}
	_ = formats.ColFIO
}
