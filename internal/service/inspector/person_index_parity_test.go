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

	info, err := inspector.New().Inspect(ctx, xlsxPath)
	if err != nil {
		t.Fatalf("Inspect XLSX: %v", err)
	}
	if len(info.PreviewRows) < 2 {
		t.Fatalf("expected 2 preview rows, got %d", len(info.PreviewRows))
	}
	if strings.Contains(info.PreviewRows[0].After[1], "Петрову") || !strings.Contains(info.PreviewRows[0].After[1], "[ФИО_") || !strings.Contains(info.PreviewRows[0].After[1], "Передать ") {
		t.Errorf("XLSX preview row 1 should replace 'Петрову' with [ФИО_...] preserving surrounding text, got %q", info.PreviewRows[0].After[1])
	}

	// 2. CSV with same cross-row person reference.
	csvPath := filepath.Join(t.TempDir(), "table.csv")
	csvBody := "ФИО,Комментарий\nСмирнова Ольга,Выдать пропуск Петрову и направить уведомление.\nПетров Иван Сергеевич,Петров Иван Сергеевич ознакомлен с приказом и инструктажем.\n"
	if err := os.WriteFile(csvPath, []byte(csvBody), 0o644); err != nil {
		t.Fatal(err)
	}
	csvInfo, err := inspector.New().Inspect(ctx, csvPath)
	if err != nil {
		t.Fatalf("Inspect CSV: %v", err)
	}
	if len(csvInfo.PreviewRows) < 2 {
		t.Fatalf("expected 2 CSV preview rows, got %d", len(csvInfo.PreviewRows))
	}
	if strings.Contains(csvInfo.PreviewRows[0].After[1], "Петрову") || !strings.Contains(csvInfo.PreviewRows[0].After[1], "[ФИО_") || !strings.Contains(csvInfo.PreviewRows[0].After[1], "Выдать пропуск ") {
		t.Errorf("CSV preview row 1 should replace 'Петрову' with [ФИО_...] preserving surrounding text, got %q", csvInfo.PreviewRows[0].After[1])
	}
}
