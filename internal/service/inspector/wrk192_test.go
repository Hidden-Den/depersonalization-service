package inspector

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"
)

func buildRowsXLSX(tb testing.TB, dir string, numRows int) string {
	tb.Helper()
	f := excelize.NewFile()
	sw, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		tb.Fatalf("NewStreamWriter: %v", err)
	}
	headers := make([]interface{}, 10)
	for c := 0; c < 10; c++ {
		headers[c] = fmt.Sprintf("Поле_%d", c+1)
	}
	if err := sw.SetRow("A1", headers); err != nil {
		tb.Fatalf("SetRow header: %v", err)
	}
	for r := 2; r <= numRows+1; r++ {
		row := make([]interface{}, 10)
		for c := 0; c < 10; c++ {
			row[c] = fmt.Sprintf("val_%d_%d", r%500, c)
		}
		cell, _ := excelize.CoordinatesToCellName(1, r)
		if err := sw.SetRow(cell, row); err != nil {
			tb.Fatalf("SetRow %d: %v", r, err)
		}
	}
	if err := sw.Flush(); err != nil {
		tb.Fatalf("Flush: %v", err)
	}
	p := filepath.Join(dir, "bench.xlsx")
	if err := f.SaveAs(p); err != nil {
		tb.Fatalf("SaveAs: %v", err)
	}
	_ = f.Close()
	return p
}

func TestWRK192_InspectRowCount(t *testing.T) {
	p := buildRowsXLSX(t, t.TempDir(), 200)
	insp := New()
	info, err := insp.Inspect(context.Background(), p)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if info.RowCount != 200 {
		t.Fatalf("RowCount = %d, want 200", info.RowCount)
	}
}

func BenchmarkWRK192_Speed26k(b *testing.B) {
	p := buildRowsXLSX(b, b.TempDir(), 26000)
	insp := New()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		info, err := insp.Inspect(context.Background(), p)
		if err != nil {
			b.Fatalf("Inspect failed: %v", err)
		}
		if info.RowCount != 26000 {
			b.Fatalf("RowCount = %d, want 26000", info.RowCount)
		}
	}
}
