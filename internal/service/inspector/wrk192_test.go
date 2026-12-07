package inspector

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func build26kXLSX(t *testing.T, dir string) string {
	t.Helper()
	f := excelize.NewFile()
	sw, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		t.Fatalf("NewStreamWriter: %v", err)
	}
	headers := make([]interface{}, 10)
	for c := 0; c < 10; c++ {
		headers[c] = fmt.Sprintf("Поле_%d", c+1)
	}
	if err := sw.SetRow("A1", headers); err != nil {
		t.Fatalf("SetRow header: %v", err)
	}
	for r := 2; r <= 26001; r++ {
		row := make([]interface{}, 10)
		for c := 0; c < 10; c++ {
			row[c] = fmt.Sprintf("val_%d_%d", r%500, c)
		}
		cell, _ := excelize.CoordinatesToCellName(1, r)
		if err := sw.SetRow(cell, row); err != nil {
			t.Fatalf("SetRow %d: %v", r, err)
		}
	}
	if err := sw.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	p := filepath.Join(dir, "bench26k.xlsx")
	if err := f.SaveAs(p); err != nil {
		t.Fatalf("SaveAs: %v", err)
	}
	_ = f.Close()
	return p
}

func TestWRK192_Speed26k(t *testing.T) {
	p := build26kXLSX(t, t.TempDir())
	insp := New()
	start := time.Now()
	info, err := insp.Inspect(context.Background(), p)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	t.Logf("26000x10 XLSX Inspect took %v (rows=%d, entities=%d)", elapsed, info.RowCount, len(info.Entities))
}
