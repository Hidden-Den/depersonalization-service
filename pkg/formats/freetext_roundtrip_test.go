package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"

	"github.com/xuri/excelize/v2"
)

func buildFreeTextXLSX(t *testing.T, headers []string, row []string) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()

	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := f.SetCellValue("Sheet1", cell, h); err != nil {
			t.Fatalf("SetCellValue header: %v", err)
		}
	}
	for i, v := range row {
		cell, _ := excelize.CoordinatesToCellName(i+1, 2)
		if err := f.SetCellValue("Sheet1", cell, v); err != nil {
			t.Fatalf("SetCellValue row: %v", err)
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatalf("WriteToBuffer: %v", err)
	}
	return buf.Bytes()
}

func buildFreeTextODS(t *testing.T, headers []string, row []string) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)

	mw, err := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		t.Fatalf("create mimetype: %v", err)
	}
	_, _ = mw.Write([]byte("application/vnd.oasis.opendocument.spreadsheet"))

	sw, err := zw.Create("styles.xml")
	if err != nil {
		t.Fatalf("create styles.xml: %v", err)
	}
	_, _ = sw.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"/>`))

	var content bytes.Buffer
	content.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
 <office:body>
  <office:spreadsheet>
   <table:table table:name="Sheet1">`)
	writeRow := func(cells []string) {
		content.WriteString(`<table:table-row>`)
		for _, c := range cells {
			content.WriteString(`<table:table-cell office:value-type="string"><text:p>`)
			content.WriteString(c)
			content.WriteString(`</text:p></table:table-cell>`)
		}
		content.WriteString(`</table:table-row>`)
	}
	writeRow(headers)
	writeRow(row)
	content.WriteString(`</table:table></office:spreadsheet></office:body></office:document-content>`)

	cw, err := zw.Create("content.xml")
	if err != nil {
		t.Fatalf("create content.xml: %v", err)
	}
	_, _ = cw.Write(content.Bytes())

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestFreeTextRoundTrip_XLSX(t *testing.T) {
	headers := []string{"ФИО", "Комментарий", "Поле"}
	origRow := []string{"Иванов Пётр Сергеевич", "Перезвоните Иванову Петру, тел. 8-916-123-45-67", "без ПД"}
	rawXLSX := buildFreeTextXLSX(t, headers, origRow)

	anon := anonymizer.New("salt-xlsx-ft")
	handler := NewExcelHandler(anon)
	dm := depmap.New("test.xlsx")
	outBuf := new(bytes.Buffer)

	opts := map[string]interface{}{
		"strategy":              domain.StrategySemanticTokens,
		"salt":                  "salt-xlsx-ft",
		"depmap":                dm,
		"column_modes_by_sheet": map[string]map[int]string{"Sheet1": {2: "free_text"}},
	}
	if err := handler.Process(context.Background(), bytes.NewReader(rawXLSX), outBuf, opts); err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	procFile, err := excelize.OpenReader(bytes.NewReader(outBuf.Bytes()))
	if err != nil {
		t.Fatalf("OpenReader processed: %v", err)
	}
	defer procFile.Close()

	rows, err := procFile.GetRows("Sheet1")
	if err != nil || len(rows) < 2 {
		t.Fatalf("GetRows processed: err=%v len=%d", err, len(rows))
	}
	commentCell := rows[1][1]
	reComment := regexp.MustCompile(`^Перезвоните \[ФИО_\d{4}\], тел\. \[Тел_\d{4}\]$`)
	if !reComment.MatchString(commentCell) {
		t.Fatalf("unexpected comment cell: %q", commentCell)
	}
	if rows[1][2] != origRow[2] {
		t.Fatalf("non-PII column changed: got %q want %q", rows[1][2], origRow[2])
	}

	tmpDir := t.TempDir()
	procPath := filepath.Join(tmpDir, "proc.xlsx")
	restPath := filepath.Join(tmpDir, "rest.xlsx")
	if err := os.WriteFile(procPath, outBuf.Bytes(), 0600); err != nil {
		t.Fatalf("WriteFile proc: %v", err)
	}
	if _, err := RestoreExcel(context.Background(), procPath, restPath, dm, nil); err != nil {
		t.Fatalf("RestoreExcel failed: %v", err)
	}

	restFile, err := excelize.OpenFile(restPath)
	if err != nil {
		t.Fatalf("OpenFile restored: %v", err)
	}
	defer restFile.Close()

	restRows, err := restFile.GetRows("Sheet1")
	if err != nil || len(restRows) < 2 {
		t.Fatalf("GetRows restored: err=%v len=%d", err, len(restRows))
	}
	for i, want := range origRow {
		if restRows[1][i] != want {
			t.Fatalf("restored col %d: got %q want %q", i, restRows[1][i], want)
		}
	}
}

func TestFreeTextRoundTrip_CSV(t *testing.T) {
	var csvBuf bytes.Buffer
	cw := csv.NewWriter(&csvBuf)
	headers := []string{"ФИО", "Комментарий", "Поле"}
	origRow := []string{"Иванов Пётр Сергеевич", "Перезвоните Иванову Петру, тел. 8-916-123-45-67", "без ПД"}
	_ = cw.Write(headers)
	_ = cw.Write(origRow)
	cw.Flush()

	anon := anonymizer.New("salt-csv-ft")
	handler := NewCSVHandler(anon)
	dm := depmap.New("test.csv")
	outBuf := new(bytes.Buffer)

	opts := map[string]interface{}{
		"strategy":              domain.StrategySemanticTokens,
		"salt":                  "salt-csv-ft",
		"depmap":                dm,
		"column_modes_by_sheet": map[string]map[int]string{"": {2: "free_text"}},
	}
	if err := handler.Process(context.Background(), bytes.NewReader(csvBuf.Bytes()), outBuf, opts); err != nil {
		t.Fatalf("CSV Process failed: %v", err)
	}

	procRows, err := csv.NewReader(bytes.NewReader(outBuf.Bytes())).ReadAll()
	if err != nil || len(procRows) < 2 {
		t.Fatalf("ReadAll processed: err=%v len=%d", err, len(procRows))
	}
	reComment := regexp.MustCompile(`^Перезвоните \[ФИО_\d{4}\], тел\. \[Тел_\d{4}\]$`)
	if !reComment.MatchString(procRows[1][1]) {
		t.Fatalf("unexpected CSV comment cell: %q", procRows[1][1])
	}
	if procRows[1][2] != origRow[2] {
		t.Fatalf("CSV non-PII column changed: got %q want %q", procRows[1][2], origRow[2])
	}

	restoredBuf := new(bytes.Buffer)
	if _, err := RestoreCSV(context.Background(), bytes.NewReader(outBuf.Bytes()), restoredBuf, dm, false); err != nil {
		t.Fatalf("RestoreCSV failed: %v", err)
	}

	restRows, err := csv.NewReader(bytes.NewReader(restoredBuf.Bytes())).ReadAll()
	if err != nil || len(restRows) < 2 {
		t.Fatalf("ReadAll restored: err=%v len=%d", err, len(restRows))
	}
	for i, want := range origRow {
		if restRows[1][i] != want {
			t.Fatalf("CSV restored col %d: got %q want %q", i, restRows[1][i], want)
		}
	}
}

func TestFreeTextRoundTrip_ODS(t *testing.T) {
	headers := []string{"ФИО", "Комментарий", "Поле"}
	origRow := []string{"Иванов Пётр Сергеевич", "Перезвоните Иванову Петру, тел. 8-916-123-45-67", "без ПД"}
	rawODS := buildFreeTextODS(t, headers, origRow)

	anon := anonymizer.New("salt-ods-ft")
	handler := &ODSHandler{Anon: anon}
	dm := depmap.New("test.ods")
	outBuf := new(bytes.Buffer)

	opts := map[string]interface{}{
		"strategy":              domain.StrategySemanticTokens,
		"salt":                  "salt-ods-ft",
		"depmap":                dm,
		"column_modes_by_sheet": map[string]map[int]string{"Sheet1": {2: "free_text"}},
	}
	if _, err := handler.Process(context.Background(), bytes.NewReader(rawODS), int64(len(rawODS)), outBuf, opts); err != nil {
		t.Fatalf("ODS Process failed: %v", err)
	}

	procBytes := outBuf.Bytes()
	pzr, err := zip.NewReader(bytes.NewReader(procBytes), int64(len(procBytes)))
	if err != nil {
		t.Fatalf("zip.NewReader processed: %v", err)
	}
	procContent, err := readZipEntry(pzr, "content.xml")
	if err != nil {
		t.Fatalf("readZipEntry processed: %v", err)
	}
	procDoc, err := parseODSDoc(procContent)
	if err != nil || len(procDoc.sheets) == 0 || len(procDoc.sheets[0].rows) < 2 {
		t.Fatalf("parseODSDoc processed failed: %v", err)
	}
	procRow := rowToStrings(procDoc.sheets[0].rows[1])
	reComment := regexp.MustCompile(`^Перезвоните \[ФИО_\d{4}\], тел\. \[Тел_\d{4}\]$`)
	if !reComment.MatchString(procRow[1]) {
		t.Fatalf("unexpected ODS comment cell: %q", procRow[1])
	}
	if procRow[2] != origRow[2] {
		t.Fatalf("ODS non-PII column changed: got %q want %q", procRow[2], origRow[2])
	}

	restoredBuf := new(bytes.Buffer)
	if _, err := RestoreODS(context.Background(), bytes.NewReader(procBytes), int64(len(procBytes)), restoredBuf, dm); err != nil {
		t.Fatalf("RestoreODS failed: %v", err)
	}

	restBytes := restoredBuf.Bytes()
	rzr, err := zip.NewReader(bytes.NewReader(restBytes), int64(len(restBytes)))
	if err != nil {
		t.Fatalf("zip.NewReader restored: %v", err)
	}
	restContent, err := readZipEntry(rzr, "content.xml")
	if err != nil {
		t.Fatalf("readZipEntry restored: %v", err)
	}
	restDoc, err := parseODSDoc(restContent)
	if err != nil || len(restDoc.sheets) == 0 || len(restDoc.sheets[0].rows) < 2 {
		t.Fatalf("parseODSDoc restored failed: %v", err)
	}
	restRow := rowToStrings(restDoc.sheets[0].rows[1])
	for i, want := range origRow {
		if restRow[i] != want {
			t.Fatalf("ODS restored col %d: got %q want %q", i, restRow[i], want)
		}
	}
}

func TestManualFreeTextMode_XLSX(t *testing.T) {
	headers := []string{"ID", "Статус", "Поле 9"}
	origRow := []string{"101", "Открыта", "Звонил Иван Петров +7 916 111-22-33"}
	rawXLSX := buildFreeTextXLSX(t, headers, origRow)

	anon := anonymizer.New("salt-manual-ft")
	handler := NewExcelHandler(anon)
	dm := depmap.New("manual.xlsx")
	outBuf := new(bytes.Buffer)

	opts := map[string]interface{}{
		"strategy": domain.StrategySemanticTokens,
		"salt":     "salt-manual-ft",
		"depmap":   dm,
		"column_modes_by_sheet": map[string]map[int]string{
			"Sheet1": {3: "free_text"},
		},
	}
	if err := handler.Process(context.Background(), bytes.NewReader(rawXLSX), outBuf, opts); err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	procFile, err := excelize.OpenReader(bytes.NewReader(outBuf.Bytes()))
	if err != nil {
		t.Fatalf("OpenReader processed: %v", err)
	}
	defer procFile.Close()

	rows, err := procFile.GetRows("Sheet1")
	if err != nil || len(rows) < 2 {
		t.Fatalf("GetRows processed: err=%v len=%d", err, len(rows))
	}
	reCell := regexp.MustCompile(`^Звонил \[ФИО_\d{4}\] \[Тел_\d{4}\]$`)
	if !reCell.MatchString(rows[1][2]) {
		t.Fatalf("unexpected manual free_text cell: %q", rows[1][2])
	}
}

func TestManualOffMode_XLSX(t *testing.T) {
	headers := []string{"ФИО", "Комментарий", "Поле"}
	origRow := []string{"Иванов Пётр Сергеевич", "Перезвоните Иванову Петру, тел. 8-916-123-45-67", "без ПД"}
	rawXLSX := buildFreeTextXLSX(t, headers, origRow)

	anon := anonymizer.New("salt-manual-off")
	handler := NewExcelHandler(anon)
	dm := depmap.New("off.xlsx")
	outBuf := new(bytes.Buffer)

	opts := map[string]interface{}{
		"strategy": domain.StrategySemanticTokens,
		"salt":     "salt-manual-off",
		"depmap":   dm,
		"column_modes_by_sheet": map[string]map[int]string{
			"Sheet1": {2: "off"},
		},
	}
	if err := handler.Process(context.Background(), bytes.NewReader(rawXLSX), outBuf, opts); err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	procFile, err := excelize.OpenReader(bytes.NewReader(outBuf.Bytes()))
	if err != nil {
		t.Fatalf("OpenReader processed: %v", err)
	}
	defer procFile.Close()

	rows, err := procFile.GetRows("Sheet1")
	if err != nil || len(rows) < 2 {
		t.Fatalf("GetRows processed: err=%v len=%d", err, len(rows))
	}
	if rows[1][1] != origRow[1] {
		t.Fatalf("expected column 2 with mode=off to remain unchanged, got %q want %q", rows[1][1], origRow[1])
	}
}
