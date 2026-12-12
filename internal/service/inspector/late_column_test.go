package inspector

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/formats"
)

// Columns under neutral headers that are empty in the first 300 data rows are still typed
// from what follows: e-mails become an e-mail column, notes with names get a hint.
func TestInspectCSV_ColumnFilledLate(t *testing.T) {
	var b strings.Builder
	b.WriteString("Номер;Поле1;Поле2\n")
	for i := 1; i <= 2000; i++ {
		mail, note := "", ""
		if i > 300 {
			mail = fmt.Sprintf("user%d@example.test", i)
			note = fmt.Sprintf("Заявка %d закрыта", i)
			if i%50 == 0 {
				note = "Перезвонить Смирновой Анне Петровне завтра"
			}
		}
		fmt.Fprintf(&b, "%d;%s;%s\n", i, mail, note)
	}
	path := filepath.Join(t.TempDir(), "late.csv")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := New().Inspect(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	typed := false
	for _, e := range fi.Entities {
		if e.ColumnIndex == 2 && e.Type == "EMAIL" {
			typed = true
		}
	}
	if !typed {
		t.Fatalf("Поле1 not typed as EMAIL: %+v", fi.Entities)
	}
	if len(fi.TextHints) != 1 || fi.TextHints[0].ColumnIndex != 3 {
		t.Fatalf("TextHints = %+v, want one for column 3", fi.TextHints)
	}
}

// A column empty in the whole 5000-row sample is listed as unsampled, in CSV and XLSX.
func TestInspect_UnsampledColumns(t *testing.T) {
	var b strings.Builder
	b.WriteString("Номер;Поле1;Почта\n")
	for i := 1; i <= formats.SheetSampleMaxRows+100; i++ {
		v := ""
		if i > formats.SheetSampleMaxRows {
			v = fmt.Sprintf("user%d@example.test", i)
		}
		fmt.Fprintf(&b, "%d;%s;%s\n", i, v, v)
	}
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "late.csv")
	if err := os.WriteFile(csvPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := New().Inspect(context.Background(), csvPath)
	if err != nil {
		t.Fatal(err)
	}
	// «Почта» is typed by its header, so only «Поле1» is unsampled.
	if !slices.Equal(fi.UnsampledColumns, []int{2}) {
		t.Fatalf("csv UnsampledColumns = %v, want [2]", fi.UnsampledColumns)
	}

	f := excelize.NewFile()
	sw, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		cells := strings.Split(line, ";")
		row := make([]interface{}, len(cells))
		for j, c := range cells {
			row[j] = c
		}
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = sw.SetRow(cell, row)
	}
	if err := sw.Flush(); err != nil {
		t.Fatal(err)
	}
	xlsxPath := filepath.Join(dir, "late.xlsx")
	if err := f.SaveAs(xlsxPath); err != nil {
		t.Fatal(err)
	}
	fi, err = New().Inspect(context.Background(), xlsxPath)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fi.UnsampledColumns, []int{2}) || !slices.Equal(fi.Sheets[0].UnsampledColumns, []int{2}) {
		t.Fatalf("xlsx UnsampledColumns = %v / %v, want [2]", fi.UnsampledColumns, fi.Sheets[0].UnsampledColumns)
	}

	// A short file has no unsampled columns: the sample is the whole sheet.
	short := filepath.Join(dir, "short.csv")
	if err := os.WriteFile(short, []byte("Номер;Поле1\n1;\n2;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fi, err = New().Inspect(context.Background(), short); err != nil || len(fi.UnsampledColumns) != 0 {
		t.Fatalf("short UnsampledColumns = %v, %v", fi.UnsampledColumns, err)
	}
}
