package preview_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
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
	if strings.Contains(prevRows[1].After[1], "И.С. Петров") || !strings.Contains(prevRows[1].After[1], "[ФИО_") {
		t.Errorf("preview row 2 After should mask 'И.С. Петров' with [ФИО_...], got %q", prevRows[1].After[1])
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

	// ODS with >120 rows: row 1 comment mentions 'Петрову', row 125 introduces full FIO in ColFIO.
	var xmlBuf strings.Builder
	xmlBuf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
 <office:body><office:spreadsheet><table:table table:name="Лист1">`)
	writeRow := func(a, b string) {
		xmlBuf.WriteString(`<table:table-row><table:table-cell office:value-type="string"><text:p>`)
		xmlBuf.WriteString(a)
		xmlBuf.WriteString(`</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>`)
		xmlBuf.WriteString(b)
		xmlBuf.WriteString(`</text:p></table:table-cell></table:table-row>`)
	}
	writeRow("ФИО", "Комментарий")
	writeRow("Смирнова Ольга", "Передать Петрову приказ.")
	for r := 2; r <= 125; r++ {
		if r == 125 {
			writeRow("Петров Иван Сергеевич", fmt.Sprintf("Запись %d", r))
		} else {
			writeRow("Смирнова Ольга", fmt.Sprintf("Запись %d", r))
		}
	}
	xmlBuf.WriteString(`</table:table></office:spreadsheet></office:body></office:document-content>`)
	var odsBuf bytes.Buffer
	zw := zip.NewWriter(&odsBuf)
	mw, _ := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	_, _ = mw.Write([]byte("application/vnd.oasis.opendocument.spreadsheet"))
	sw, _ := zw.Create("styles.xml")
	_, _ = sw.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"/>`))
	cw, _ := zw.Create("content.xml")
	_, _ = cw.Write([]byte(xmlBuf.String()))
	_ = zw.Close()

	odsPath := filepath.Join(t.TempDir(), "long_ods.ods")
	if err := os.WriteFile(odsPath, odsBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	odsPreview, err := svc.GetSheetRowsWithOptions(ctx, odsPath, "Лист1", 0, 10, "salt-ods", domain.PreviewOptions{
		FreeTextCols: []int{2},
	})
	if err != nil {
		t.Fatalf("GetSheetRowsWithOptions ODS: %v", err)
	}
	if len(odsPreview) == 0 || strings.Contains(odsPreview[0].After[1], "Петрову") || !strings.Contains(odsPreview[0].After[1], "[ФИО_") {
		t.Errorf("ODS page 0 preview should mask 'Петрову' using row 125 FIO, got %+v", odsPreview[0])
	}
	odsCats, err := svc.GetFreeTextCategories(ctx, odsPath, "Лист1", 2)
	if err != nil {
		t.Fatalf("GetFreeTextCategories ODS: %v", err)
	}
	var odsFIO int
	for _, c := range odsCats {
		if c.Type == "FIO" {
			odsFIO = c.Count
		}
	}
	if odsFIO != 1 {
		t.Errorf("expected ODS FIO count=1 via ColFIO index, got %d (cats=%+v)", odsFIO, odsCats)
	}
}
