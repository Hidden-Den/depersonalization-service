package preview_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/internal/service/inspector"
	"dep_service/internal/service/keymanager"
	"dep_service/internal/service/preview"
	"dep_service/internal/service/processor"
)

func build26kXLSXFixture(t *testing.T) string {
	t.Helper()
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	header := []interface{}{"ID", "ФИО", "Комментарий"}
	_ = f.SetSheetRow("Sheet1", "A1", &header)

	names := []string{
		"Иванов Иван Иванович",
		"Петрова Анна Сергеевна",
		"Сидоров Алексей Николаевич",
		"Козлова Елена Викторовна",
		"Смирнов Дмитрий Павлович",
	}
	for i := 1; i <= 26000; i++ {
		name := names[i%len(names)]
		comment := fmt.Sprintf("Заявка №%d от 15.03.2026: передать %s на ул. Ленина, д. %d, тел. +7 (916) 555-01-%02d", i, "Иванову", (i%50)+1, i%100)
		row := []interface{}{i, name, comment}
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = f.SetSheetRow("Sheet1", cell, &row)
	}

	path := filepath.Join(t.TempDir(), "bench_26k.xlsx")
	if err := f.SaveAs(path); err != nil {
		t.Fatalf("SaveAs 26k xlsx: %v", err)
	}
	return path
}

func TestWRK186_Benchmark26kXLSX(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 26k XLSX benchmark in -short mode")
	}

	ctx := context.Background()
	xlsxPath := build26kXLSXFixture(t)
	svc := preview.New()

	t0 := time.Now()
	rows1, err := svc.GetSheetRowsWithOptions(ctx, xlsxPath, "Sheet1", 0, 50, "salt-bench", domain.PreviewOptions{})
	dFirst := time.Since(t0)
	if err != nil || len(rows1) != 50 {
		t.Fatalf("first GetSheetRowsWithOptions: len=%d err=%v", len(rows1), err)
	}

	t1 := time.Now()
	rows2, err := svc.GetSheetRowsWithOptions(ctx, xlsxPath, "Sheet1", 0, 50, "salt-bench", domain.PreviewOptions{})
	dRepeat := time.Since(t1)
	if err != nil || len(rows2) != 50 {
		t.Fatalf("repeat GetSheetRowsWithOptions: len=%d err=%v", len(rows2), err)
	}

	t2 := time.Now()
	rowsUnchecked, err := svc.GetSheetRowsWithOptions(ctx, xlsxPath, "Sheet1", 0, 50, "salt-bench", domain.PreviewOptions{
		FreeTextExclusions: map[int][]string{3: {"DATE"}},
	})
	dUncheck := time.Since(t2)
	if err != nil || len(rowsUnchecked) != 50 {
		t.Fatalf("post-uncheck GetSheetRowsWithOptions: len=%d err=%v", len(rowsUnchecked), err)
	}

	t3 := time.Now()
	cats, err := svc.GetFreeTextCategories(ctx, xlsxPath, "Sheet1", 3)
	dCats := time.Since(t3)
	if err != nil || len(cats) == 0 {
		t.Fatalf("GetFreeTextCategories: len=%d err=%v", len(cats), err)
	}

	t.Logf("26k XLSX timings: first=%v repeat=%v post_uncheck=%v categories=%v", dFirst, dRepeat, dUncheck, dCats)
}

func TestWRK186_ConcurrentCacheAccess(t *testing.T) {
	ctx := context.Background()
	svc := preview.New()

	f := excelize.NewFile()
	_ = f.SetSheetRow("Sheet1", "A1", &[]interface{}{"ФИО", "Комментарий"})
	_ = f.SetSheetRow("Sheet1", "A2", &[]interface{}{"Петров Иван Сергеевич", "Передать Петрову 15.03.2026"})
	_ = f.SetSheetRow("Sheet1", "A3", &[]interface{}{"Смирнова Ольга", "Подпись Петрова получена"})
	xlsxPath := filepath.Join(t.TempDir(), "concurrent.xlsx")
	if err := f.SaveAs(xlsxPath); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	const workers = 8
	errCh := make(chan error, workers*3)
	doneCh := make(chan struct{})
	for w := 0; w < workers; w++ {
		go func(id int) {
			defer func() {
				if id == 0 {
					close(doneCh)
				}
			}()
			if _, err := svc.GetSheetRowsWithOptions(ctx, xlsxPath, "Sheet1", 0, 10, "salt-race", domain.PreviewOptions{
				FreeTextCols: []int{2},
			}); err != nil {
				errCh <- err
				return
			}
			if _, err := svc.GetFreeTextCategories(ctx, xlsxPath, "Sheet1", 2); err != nil {
				errCh <- err
				return
			}
			if id%3 == 0 {
				svc.ClearCache()
			}
			errCh <- nil
		}(w)
	}
	for w := 0; w < workers; w++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent worker failed: %v", err)
		}
	}
	<-doneCh
}

func TestWRK186_PreviewMatchesSavedFile(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	salt := "parity-salt-123"
	svc := preview.New()
	proc := processor.New(keymanager.New(), inspector.New())

	// 1. CSV parity (with PersonIndex cross-row coreference)
	csvIn := filepath.Join(tmp, "in.csv")
	csvOut := filepath.Join(tmp, "out.csv")
	csvKey := filepath.Join(tmp, "in.csv.depmap")
	csvBody := "ФИО,Комментарий\nСмирнова Ольга,Передать Петрову пропуск.\nПетров Иван Сергеевич,Подпись: И.С. Петров.\n"
	if err := os.WriteFile(csvIn, []byte(csvBody), 0o644); err != nil {
		t.Fatal(err)
	}
	prevCSV, err := svc.GetSheetRowsWithOptions(ctx, csvIn, "", 0, 10, salt, domain.PreviewOptions{FreeTextCols: []int{2}})
	if err != nil {
		t.Fatalf("preview CSV: %v", err)
	}
	// Second call hits cache and must stay identical.
	prevCSV2, err := svc.GetSheetRowsWithOptions(ctx, csvIn, "", 0, 10, salt, domain.PreviewOptions{FreeTextCols: []int{2}})
	if err != nil {
		t.Fatalf("preview CSV repeat: %v", err)
	}
	if _, err := proc.Process(ctx, domain.ProcessOptions{
		InputPath:        csvIn,
		OutputPath:       csvOut,
		KeyPath:          csvKey,
		Salt:             salt,
		ColumnModesBySheet: map[string]map[int]string{
			"": {2: "free_text"},
		},
	}, nil); err != nil {
		t.Fatalf("process CSV: %v", err)
	}
	fCSV, err := os.Open(csvOut)
	if err != nil {
		t.Fatal(err)
	}
	defer fCSV.Close()
	rCSV := csv.NewReader(fCSV)
	savedCSVRows, err := rCSV.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(savedCSVRows) != len(prevCSV)+1 {
		t.Fatalf("CSV row count mismatch: saved=%d preview=%d", len(savedCSVRows), len(prevCSV))
	}
	for i := range prevCSV {
		for c := range prevCSV[i].After {
			if prevCSV[i].After[c] != savedCSVRows[i+1][c] || prevCSV2[i].After[c] != savedCSVRows[i+1][c] {
				t.Errorf("CSV row %d col %d mismatch: prev1=%q prev2=%q saved=%q", i, c, prevCSV[i].After[c], prevCSV2[i].After[c], savedCSVRows[i+1][c])
			}
		}
	}

	// 2. XLSX parity
	xlsxIn := filepath.Join(tmp, "in.xlsx")
	xlsxOut := filepath.Join(tmp, "out.xlsx")
	xlsxKey := filepath.Join(tmp, "in.xlsx.depmap")
	f := excelize.NewFile()
	_ = f.SetSheetRow("Sheet1", "A1", &[]interface{}{"ФИО", "Комментарий"})
	_ = f.SetSheetRow("Sheet1", "A2", &[]interface{}{"Смирнова Ольга", "Передать Петрову пропуск."})
	_ = f.SetSheetRow("Sheet1", "A3", &[]interface{}{"Петров Иван Сергеевич", "Подпись: И.С. Петров."})
	if err := f.SaveAs(xlsxIn); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	prevXLSX, err := svc.GetSheetRowsWithOptions(ctx, xlsxIn, "Sheet1", 0, 10, salt, domain.PreviewOptions{FreeTextCols: []int{2}})
	if err != nil {
		t.Fatalf("preview XLSX: %v", err)
	}
	prevXLSX2, err := svc.GetSheetRowsWithOptions(ctx, xlsxIn, "Sheet1", 0, 10, salt, domain.PreviewOptions{FreeTextCols: []int{2}})
	if err != nil {
		t.Fatalf("preview XLSX repeat: %v", err)
	}
	if _, err := proc.Process(ctx, domain.ProcessOptions{
		InputPath:        xlsxIn,
		OutputPath:       xlsxOut,
		KeyPath:          xlsxKey,
		Salt:             salt,
		ColumnModesBySheet: map[string]map[int]string{
			"Sheet1": {2: "free_text"},
		},
	}, nil); err != nil {
		t.Fatalf("process XLSX: %v", err)
	}
	outXL, err := excelize.OpenFile(xlsxOut)
	if err != nil {
		t.Fatal(err)
	}
	defer outXL.Close()
	savedXLSXRows, err := outXL.GetRows("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	if len(savedXLSXRows) != len(prevXLSX)+1 {
		t.Fatalf("XLSX row count mismatch: saved=%d preview=%d", len(savedXLSXRows), len(prevXLSX))
	}
	for i := range prevXLSX {
		for c := range prevXLSX[i].After {
			if prevXLSX[i].After[c] != savedXLSXRows[i+1][c] || prevXLSX2[i].After[c] != savedXLSXRows[i+1][c] {
				t.Errorf("XLSX row %d col %d mismatch: prev1=%q prev2=%q saved=%q", i, c, prevXLSX[i].After[c], prevXLSX2[i].After[c], savedXLSXRows[i+1][c])
			}
		}
	}

	// 3. ODS parity
	odsIn := filepath.Join(tmp, "in.ods")
	odsOut := filepath.Join(tmp, "out.ods")
	odsKey := filepath.Join(tmp, "in.ods.depmap")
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
	writeRow("Петров Иван Сергеевич", "Подпись: И.С. Петров.")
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
	if err := os.WriteFile(odsIn, odsBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	prevODS, err := svc.GetSheetRowsWithOptions(ctx, odsIn, "Лист1", 0, 10, salt, domain.PreviewOptions{FreeTextCols: []int{2}})
	if err != nil {
		t.Fatalf("preview ODS: %v", err)
	}
	prevODS2, err := svc.GetSheetRowsWithOptions(ctx, odsIn, "Лист1", 0, 10, salt, domain.PreviewOptions{FreeTextCols: []int{2}})
	if err != nil {
		t.Fatalf("preview ODS repeat: %v", err)
	}
	if _, err := proc.Process(ctx, domain.ProcessOptions{
		InputPath:        odsIn,
		OutputPath:       odsOut,
		KeyPath:          odsKey,
		Salt:             salt,
		ColumnModesBySheet: map[string]map[int]string{
			"Лист1": {2: "free_text"},
		},
	}, nil); err != nil {
		t.Fatalf("process ODS: %v", err)
	}
	zr, err := zip.OpenReader(odsOut)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var contentBytes []byte
	for _, zf := range zr.File {
		if zf.Name == "content.xml" {
			rc, err := zf.Open()
			if err != nil {
				t.Fatal(err)
			}
			contentBytes, err = io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(contentBytes))
	var savedODSRows [][]string
	var curRow []string
	var inCell bool
	var cellText strings.Builder
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "table-row":
				curRow = nil
			case "table-cell":
				inCell = true
				cellText.Reset()
			}
		case xml.CharData:
			if inCell {
				cellText.Write(el)
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "table-cell":
				inCell = false
				curRow = append(curRow, cellText.String())
			case "table-row":
				if len(curRow) > 0 {
					savedODSRows = append(savedODSRows, curRow)
				}
			}
		}
	}
	if len(savedODSRows) != len(prevODS)+1 {
		t.Fatalf("ODS row count mismatch: saved=%d preview=%d", len(savedODSRows), len(prevODS))
	}
	for i := range prevODS {
		for c := range prevODS[i].After {
			if prevODS[i].After[c] != savedODSRows[i+1][c] || prevODS2[i].After[c] != savedODSRows[i+1][c] {
				t.Errorf("ODS row %d col %d mismatch: prev1=%q prev2=%q saved=%q", i, c, prevODS[i].After[c], prevODS2[i].After[c], savedODSRows[i+1][c])
			}
		}
	}
}
