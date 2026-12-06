package preview_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/internal/service/preview"
)

func TestWRK176_PreviewAndFreeTextCategories_PersonIndex(t *testing.T) {
	ctx := context.Background()
	svc := preview.New()

	// XLSX: row 1 comment has second-pass surname mention of person from row 2 ColFIO.
	f := excelize.NewFile()
	rows := [][]interface{}{
		{"ФИО", "Комментарий"},
		{"Смирнова Ольга", "Передать Петрову пропуск."},
		{"Петров Иван Сергеевич", "Подпись: И.С. Петров. Петровская улица рядом."},
	}
	for i, r := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = f.SetSheetRow("Sheet1", cell, &r)
	}
	xlsxPath := filepath.Join(t.TempDir(), "preview.xlsx")
	if err := f.SaveAs(xlsxPath); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	prevRows, err := svc.GetSheetRowsWithOptions(ctx, xlsxPath, "Sheet1", 0, 10, "salt-prev", domain.PreviewOptions{
		FreeTextCols: []int{2},
	})
	if err != nil {
		t.Fatalf("GetSheetRowsWithOptions XLSX: %v", err)
	}
	if len(prevRows) != 2 {
		t.Fatalf("expected 2 preview rows, got %d", len(prevRows))
	}
	if strings.Contains(prevRows[0].After[1], "Петрову") {
		t.Errorf("preview row 1 After should mask 'Петрову', got %q", prevRows[0].After[1])
	}
	if !strings.Contains(prevRows[1].After[1], "Петровская улица") {
		t.Errorf("preview row 2 After must keep street unmasked, got %q", prevRows[1].After[1])
	}

	cats, err := svc.GetFreeTextCategories(ctx, xlsxPath, "Sheet1", 2)
	if err != nil {
		t.Fatalf("GetFreeTextCategories XLSX: %v", err)
	}
	var fioCount int
	for _, c := range cats {
		if c.Type == "FIO" {
			fioCount = c.Count
		}
	}
	if fioCount != 2 {
		t.Errorf("expected FIO count=2 ('Петрову' + 'И.С. Петров'), got %d (cats=%+v)", fioCount, cats)
	}

	// CSV check as well.
	csvPath := filepath.Join(t.TempDir(), "preview.csv")
	csvBody := "ФИО,Комментарий\nСмирнова Ольга,Выдать пропуск Петрову.\nПетров Иван Сергеевич,Петров ознакомлен.\n"
	if err := os.WriteFile(csvPath, []byte(csvBody), 0o644); err != nil {
		t.Fatal(err)
	}
	csvRows, err := svc.GetSheetRowsWithOptions(ctx, csvPath, "", 0, 10, "salt-csv", domain.PreviewOptions{
		FreeTextCols: []int{2},
	})
	if err != nil {
		t.Fatalf("GetSheetRowsWithOptions CSV: %v", err)
	}
	if strings.Contains(csvRows[0].After[1], "Петрову") || strings.Contains(csvRows[1].After[1], "Петров ") {
		t.Errorf("CSV preview should mask all second-pass mentions, got %+v", csvRows)
	}
}
