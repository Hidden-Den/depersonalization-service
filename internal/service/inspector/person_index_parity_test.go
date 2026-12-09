package inspector_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/service/inspector"
	"dep_service/internal/service/preview"
)

func TestWRK176_InspectorPDF_CrossPagePersonIndex(t *testing.T) {
	pages := [][]string{
		{"Работник Петров Иван Сергеевич принят на должность."},
		{"Петров обязуется соблюдать режим. Передать Петрову пропуск."},
	}
	pdfPath := filepath.Join(t.TempDir(), "crosspage.pdf")
	if err := os.WriteFile(pdfPath, buildMultiPagePDF(pages), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := inspector.New().Inspect(context.Background(), pdfPath)
	if err != nil {
		t.Fatalf("Inspect PDF: %v", err)
	}

	var page2FIO []string
	for _, s := range info.TextSnippets {
		if s.Type == "FIO" && s.Page == 2 {
			page2FIO = append(page2FIO, s.Original)
		}
	}
	if !slices.Contains(page2FIO, "Петров") || !slices.Contains(page2FIO, "Петрову") {
		t.Fatalf("expected Page 2 snippets to include 'Петров' and 'Петрову', got %v (all snippets=%+v)", page2FIO, info.TextSnippets)
	}
}

func TestWRK176_InspectorTables_FreeTextPersonIndex(t *testing.T) {
	ctx := context.Background()

	// 1. XLSX where row 1 comment mentions surname of person introduced in row 2.
	f := excelize.NewFile()
	rows := [][]interface{}{
		{"ФИО", "Примечание"},
		{"Смирнова Ольга", "Передать Петрову пропуск. Вручить Кузнецу Ивану документы."},
		{"Петров Иван Сергеевич", "Договор заключён с Петров Иван Сергеевич в присутствии сторон."},
	}
	for i, r := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = f.SetSheetRow("Sheet1", cell, &r)
	}
	xlsxPath := filepath.Join(t.TempDir(), "table.xlsx")
	if err := f.SaveAs(xlsxPath); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	// Free-text search is switched on by the user, so the preview is requested
	// with column 2 in free-text mode, as the UI does.
	xlsxRows, err := preview.New().GetSheetRowsWithModes(ctx, xlsxPath, "Sheet1", 0, 10, "salt-176", nil, []int{2})
	if err != nil {
		t.Fatalf("preview XLSX: %v", err)
	}
	if len(xlsxRows) < 2 {
		t.Fatalf("expected 2 preview rows, got %d", len(xlsxRows))
	}
	if strings.Contains(xlsxRows[0].After[1], "Петрову") || !strings.Contains(xlsxRows[0].After[1], "[ФИО_") || !strings.Contains(xlsxRows[0].After[1], "Передать ") {
		t.Errorf("XLSX preview row 1 should replace 'Петрову' with [ФИО_...] preserving surrounding text, got %q", xlsxRows[0].After[1])
	}

	// 2. CSV with same cross-row person reference.
	csvPath := filepath.Join(t.TempDir(), "table.csv")
	csvBody := "ФИО,Комментарий\nСмирнова Ольга,Выдать пропуск Петрову и направить уведомление.\nПетров Иван Сергеевич,Петров Иван Сергеевич ознакомлен с приказом и инструктажем.\n"
	if err := os.WriteFile(csvPath, []byte(csvBody), 0o644); err != nil {
		t.Fatal(err)
	}
	csvRows, err := preview.New().GetSheetRowsWithModes(ctx, csvPath, "", 0, 10, "salt-176", nil, []int{2})
	if err != nil {
		t.Fatalf("preview CSV: %v", err)
	}
	if len(csvRows) < 2 {
		t.Fatalf("expected 2 CSV preview rows, got %d", len(csvRows))
	}
	if strings.Contains(csvRows[0].After[1], "Петрову") || !strings.Contains(csvRows[0].After[1], "[ФИО_") || !strings.Contains(csvRows[0].After[1], "Выдать пропуск ") {
		t.Errorf("CSV preview row 1 should replace 'Петрову' with [ФИО_...] preserving surrounding text, got %q", csvRows[0].After[1])
	}
}
