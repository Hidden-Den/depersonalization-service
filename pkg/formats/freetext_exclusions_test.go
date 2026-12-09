package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"

	"github.com/xuri/excelize/v2"
)

func TestProcessFreeTextCellExcluding_DateAndBirthdaySynonym(t *testing.T) {
	val := "Звонила 12.03.2026, тел. +7 (900) 000-00-11"

	tsDate := anonymizer.NewTokenSession("salt-syn")
	gotDate, pairsDate := ProcessFreeTextCellExcluding(tsDate, val, map[string]bool{"DATE": true})
	want := "Звонила 12.03.2026, тел. [Тел_0001]"
	if gotDate != want {
		t.Fatalf("exclude DATE: got %q, want %q", gotDate, want)
	}
	if len(pairsDate) != 1 || pairsDate[0].Original != "+7 (900) 000-00-11" {
		t.Fatalf("unexpected pairs for DATE exclusion: %+v", pairsDate)
	}

	tsBirthday := anonymizer.NewTokenSession("salt-syn")
	gotBirthday, pairsBirthday := ProcessFreeTextCellExcluding(tsBirthday, val, map[string]bool{"BIRTHDAY": true})
	if gotBirthday != gotDate {
		t.Fatalf("BIRTHDAY synonym mismatch: got %q, want %q", gotBirthday, gotDate)
	}
	if len(pairsBirthday) != len(pairsDate) || pairsBirthday[0] != pairsDate[0] {
		t.Fatalf("BIRTHDAY pairs mismatch: got %+v, want %+v", pairsBirthday, pairsDate)
	}
}

func TestProcessFreeTextCellExcluding_CardSynonyms(t *testing.T) {
	val := "Карта 2200 1234 5678 9012 и телефон +7 (900) 000-00-11"

	ts1 := anonymizer.NewTokenSession("salt-card")
	got1, _ := ProcessFreeTextCellExcluding(ts1, val, map[string]bool{"CARD": true})
	ts2 := anonymizer.NewTokenSession("salt-card")
	got2, _ := ProcessFreeTextCellExcluding(ts2, val, map[string]bool{"BANK_CARD": true})

	if got1 != got2 {
		t.Fatalf("CARD vs BANK_CARD mismatch: %q vs %q", got1, got2)
	}
	if !strings.Contains(got1, "2200 1234 5678 9012") {
		t.Fatalf("expected card number to remain unmasked, got %q", got1)
	}
	if !strings.Contains(got1, "[Тел_0001]") {
		t.Fatalf("expected phone to be tokenized, got %q", got1)
	}
}

func TestProcessFreeTextCellExcluding_NoPartialCapture(t *testing.T) {
	val := "Договор от 12.03.2026, сумма 500"
	ts := anonymizer.NewTokenSession("salt-partial")
	got, pairs := ProcessFreeTextCellExcluding(ts, val, map[string]bool{"DATE": true})
	if got != val {
		t.Fatalf("expected excluded date not to be partially captured: got %q, want %q", got, val)
	}
	if len(pairs) != 0 {
		t.Fatalf("expected 0 pairs, got %+v", pairs)
	}
}

func TestProcessFreeTextCellExcluding_TokenNumbering(t *testing.T) {
	ts := anonymizer.NewTokenSession("salt-num")
	res1, _ := ProcessFreeTextCellExcluding(ts, "Дата 12.03.2026", map[string]bool{"DATE": true})
	if res1 != "Дата 12.03.2026" {
		t.Fatalf("expected unmasked date, got %q", res1)
	}
	// Excluded date must not have consumed [Дата_0001].
	res2, _ := ProcessFreeTextCellExcluding(ts, "Дата 15.04.2026", nil)
	if res2 != "Дата [Дата_0001]" {
		t.Fatalf("expected [Дата_0001], got %q", res2)
	}
}

func TestFreeTextExclusions_MapVariants(t *testing.T) {
	optsTyped := map[string]interface{}{
		"free_text_exclusions_by_sheet": map[string]map[int][]string{
			"Sheet1": {2: {"birthday", "card"}},
		},
	}
	gotTyped := FreeTextExclusions("Sheet1", optsTyped)
	if !gotTyped[2]["DATE"] || !gotTyped[2]["BANK_CARD"] {
		t.Fatalf("unexpected typed map exclusions: %+v", gotTyped)
	}

	optsJSON := map[string]interface{}{
		"free_text_exclusions_by_sheet": map[string]interface{}{
			"Sheet1": map[string]interface{}{
				"3": []interface{}{"DATE", "PHONE"},
			},
		},
	}
	gotJSON := FreeTextExclusions("Sheet1", optsJSON)
	if !gotJSON[3]["DATE"] || !gotJSON[3]["PHONE"] {
		t.Fatalf("unexpected JSON map exclusions: %+v", gotJSON)
	}
	if gotMissing := FreeTextExclusions("Other", optsJSON); gotMissing != nil {
		t.Fatalf("expected nil for missing sheet, got %+v", gotMissing)
	}
}

func TestApplyCellExcluding_NonFreeTextIgnoresExclusions(t *testing.T) {
	ts := anonymizer.NewTokenSession("salt-col")
	got, changed := ApplyCellExcluding(ts, ColDate, "12.03.2026", nil, map[string]bool{"DATE": true})
	if !changed || got != "[Дата_0001]" {
		t.Fatalf("expected ColDate to ignore exclusions, got %q (changed=%v)", got, changed)
	}
}

func TestFreeTextExclusions_SheetAndColumnIsolation(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()

	_ = f.SetCellValue("Sheet1", "A1", "Комментарий")
	_ = f.SetCellValue("Sheet1", "B1", "Примечание")
	_ = f.SetCellValue("Sheet1", "A2", "Дата 12.03.2026, тел. +7 (900) 000-00-11")
	_ = f.SetCellValue("Sheet1", "B2", "Дата 15.04.2026, тел. +7 (900) 000-00-22")

	_, _ = f.NewSheet("Sheet2")
	_ = f.SetCellValue("Sheet2", "A1", "Комментарий")
	_ = f.SetCellValue("Sheet2", "A2", "Дата 20.05.2026, тел. +7 (900) 000-00-33")

	raw, err := f.WriteToBuffer()
	if err != nil {
		t.Fatalf("WriteToBuffer: %v", err)
	}

	h := NewExcelHandler(anonymizer.New("salt-iso"))
	out := new(bytes.Buffer)
	opts := map[string]interface{}{
		"salt": "salt-iso",
		"column_modes_by_sheet": map[string]map[int]string{
			"Sheet1": {1: "free_text", 2: "free_text"},
			"Sheet2": {1: "free_text"},
		},
		"free_text_exclusions_by_sheet": map[string]map[int][]string{
			"Sheet1": {1: {"DATE"}},
		},
	}
	if err := h.Process(context.Background(), bytes.NewReader(raw.Bytes()), out, opts); err != nil {
		t.Fatalf("Process: %v", err)
	}

	proc, err := excelize.OpenReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatalf("OpenReader: %v", err)
	}
	defer proc.Close()

	s1Rows, _ := proc.GetRows("Sheet1")
	if !strings.Contains(s1Rows[1][0], "12.03.2026") || strings.Contains(s1Rows[1][0], "+7") {
		t.Errorf("Sheet1 col 1 should keep date and mask phone, got %q", s1Rows[1][0])
	}
	if strings.Contains(s1Rows[1][1], "15.04.2026") || strings.Contains(s1Rows[1][1], "+7") {
		t.Errorf("Sheet1 col 2 should mask both date and phone, got %q", s1Rows[1][1])
	}
	s2Rows, _ := proc.GetRows("Sheet2")
	if strings.Contains(s2Rows[1][0], "20.05.2026") || strings.Contains(s2Rows[1][0], "+7") {
		t.Errorf("Sheet2 col 1 should mask both date and phone, got %q", s2Rows[1][0])
	}
}

func TestFreeTextExclusions_BeforeAfterParityNoExclusions(t *testing.T) {
	csvInput := []byte("ID,ФИО,Комментарий\n1,Иванов Иван Иванович,\"Звонил 12.03.2026, тел. +7 (900) 000-00-11\"\n")
	hCSV := NewCSVHandler(anonymizer.New("salt-p"))
	var csvBase, csvEmpty bytes.Buffer
	if err := hCSV.Process(context.Background(), bytes.NewReader(csvInput), &csvBase, map[string]interface{}{"salt": "salt-p"}); err != nil {
		t.Fatalf("CSV base: %v", err)
	}
	if err := hCSV.Process(context.Background(), bytes.NewReader(csvInput), &csvEmpty, map[string]interface{}{
		"salt":                          "salt-p",
		"free_text_exclusions_by_sheet": map[string]map[int][]string{},
	}); err != nil {
		t.Fatalf("CSV empty: %v", err)
	}
	if !bytes.Equal(csvBase.Bytes(), csvEmpty.Bytes()) {
		t.Errorf("CSV output differs with empty exclusions")
	}

	rawXLSX := buildFreeTextXLSX(t, []string{"ФИО", "Комментарий", "Поле"}, []string{"Иванов Иван Иванович", "Дата 12.03.2026 тел +7 (900) 000-00-11", "ok"})
	hXLSX := NewExcelHandler(anonymizer.New("salt-p"))
	var xlsxBase, xlsxEmpty bytes.Buffer
	if err := hXLSX.Process(context.Background(), bytes.NewReader(rawXLSX), &xlsxBase, map[string]interface{}{"salt": "salt-p"}); err != nil {
		t.Fatalf("XLSX base: %v", err)
	}
	if err := hXLSX.Process(context.Background(), bytes.NewReader(rawXLSX), &xlsxEmpty, map[string]interface{}{
		"salt":                          "salt-p",
		"free_text_exclusions_by_sheet": map[string]map[int][]string{},
	}); err != nil {
		t.Fatalf("XLSX empty: %v", err)
	}
	if !bytes.Equal(xlsxBase.Bytes(), xlsxEmpty.Bytes()) {
		assertZipContentsEqual(t, "XLSX", xlsxBase.Bytes(), xlsxEmpty.Bytes())
	}

	rawODS := buildFreeTextODS(t, []string{"ФИО", "Комментарий", "Поле"}, []string{"Иванов Иван Иванович", "Дата 12.03.2026 тел +7 (900) 000-00-11", "ok"})
	hODS := NewODSHandler(anonymizer.New("salt-p"))
	var odsBase, odsEmpty bytes.Buffer
	if _, err := hODS.Process(context.Background(), bytes.NewReader(rawODS), int64(len(rawODS)), &odsBase, map[string]interface{}{"salt": "salt-p"}); err != nil {
		t.Fatalf("ODS base: %v", err)
	}
	if _, err := hODS.Process(context.Background(), bytes.NewReader(rawODS), int64(len(rawODS)), &odsEmpty, map[string]interface{}{
		"salt":                          "salt-p",
		"free_text_exclusions_by_sheet": map[string]map[int][]string{},
	}); err != nil {
		t.Fatalf("ODS empty: %v", err)
	}
	if !bytes.Equal(odsBase.Bytes(), odsEmpty.Bytes()) {
		t.Errorf("ODS output differs with empty exclusions")
	}

	xlsPath := getTestXLSPath(t)
	hXLS := NewXLSHandler(anonymizer.New("salt-p"))
	var xlsBase, xlsEmpty bytes.Buffer
	if _, err := hXLS.ProcessToXLSX(context.Background(), xlsPath, &xlsBase, map[string]interface{}{"salt": "salt-p"}); err != nil {
		t.Fatalf("XLS base: %v", err)
	}
	if _, err := hXLS.ProcessToXLSX(context.Background(), xlsPath, &xlsEmpty, map[string]interface{}{
		"salt":                          "salt-p",
		"free_text_exclusions_by_sheet": map[string]map[int][]string{},
	}); err != nil {
		t.Fatalf("XLS empty: %v", err)
	}
	if !bytes.Equal(xlsBase.Bytes(), xlsEmpty.Bytes()) {
		assertZipContentsEqual(t, "XLS", xlsBase.Bytes(), xlsEmpty.Bytes())
	}

	xlsbBytes := createTestXLSB(t, "Sheet1", []string{"ФИО", "Комментарий"}, [][]string{{"Иванов Иван Иванович", "Дата 12.03.2026 тел +7 (900) 000-00-11"}})
	xlsbPath := writeTempXLSB(t, xlsbBytes)
	hXLSB := NewXLSBHandler(anonymizer.New("salt-p"))
	var xlsbBase, xlsbEmpty bytes.Buffer
	if _, err := hXLSB.ProcessToXLSX(context.Background(), xlsbPath, &xlsbBase, map[string]interface{}{"salt": "salt-p"}); err != nil {
		t.Fatalf("XLSB base: %v", err)
	}
	if _, err := hXLSB.ProcessToXLSX(context.Background(), xlsbPath, &xlsbEmpty, map[string]interface{}{
		"salt":                          "salt-p",
		"free_text_exclusions_by_sheet": map[string]map[int][]string{},
	}); err != nil {
		t.Fatalf("XLSB empty: %v", err)
	}
	if !bytes.Equal(xlsbBase.Bytes(), xlsbEmpty.Bytes()) {
		assertZipContentsEqual(t, "XLSB", xlsbBase.Bytes(), xlsbEmpty.Bytes())
	}
}

func assertZipContentsEqual(t *testing.T, label string, a, b []byte) {
	t.Helper()
	za, err := zip.NewReader(bytes.NewReader(a), int64(len(a)))
	if err != nil {
		t.Fatalf("%s zip A: %v", label, err)
	}
	zb, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("%s zip B: %v", label, err)
	}
	if len(za.File) != len(zb.File) {
		t.Fatalf("%s zip entry count mismatch: %d vs %d", label, len(za.File), len(zb.File))
	}
	for i := range za.File {
		if za.File[i].Name != zb.File[i].Name {
			t.Fatalf("%s zip entry[%d] name mismatch: %q vs %q", label, i, za.File[i].Name, zb.File[i].Name)
		}
		ra, _ := za.File[i].Open()
		ba, _ := io.ReadAll(ra)
		_ = ra.Close()
		rb, _ := zb.File[i].Open()
		bb, _ := io.ReadAll(rb)
		_ = rb.Close()
		if !bytes.Equal(ba, bb) {
			t.Errorf("%s zip entry %q content differs", label, za.File[i].Name)
		}
	}
}

func TestFreeTextExclusions_DepMapAndRestore(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "in.csv")
	anonPath := filepath.Join(dir, "anon.csv")
	restPath := filepath.Join(dir, "rest.csv")
	orig := "ID,Комментарий\n1,\"Звонила 12.03.2026, тел. +7 (900) 000-00-11\"\n"
	if err := os.WriteFile(srcPath, []byte(orig), 0644); err != nil {
		t.Fatalf("write src: %v", err)
	}

	dm := depmap.New("in.csv")
	h := NewCSVHandler(anonymizer.New("salt-dm"))
	inF, _ := os.Open(srcPath)
	outF, _ := os.Create(anonPath)
	opts := map[string]interface{}{
		"salt":   "salt-dm",
		"depmap": dm,
		"free_text_exclusions_by_sheet": map[string]map[int][]string{
			"": {2: {"DATE"}},
		},
	}
	err := h.Process(context.Background(), inF, outF, opts)
	_ = inF.Close()
	_ = outF.Close()
	if err != nil {
		t.Fatalf("Process: %v", err)
	}

	for tok, origVal := range dm.Mapping {
		if strings.Contains(origVal, "12.03.2026") || strings.Contains(tok, "Дата") {
			t.Errorf("excluded date must not be in depmap: %q -> %q", tok, origVal)
		}
	}

	anonF, _ := os.Open(anonPath)
	restF, _ := os.Create(restPath)
	_, err = RestoreCSV(context.Background(), anonF, restF, dm)
	_ = anonF.Close()
	_ = restF.Close()
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}

	gotBytes, _ := os.ReadFile(restPath)
	rOrig := csv.NewReader(strings.NewReader(orig))
	rGot := csv.NewReader(bytes.NewReader(gotBytes))
	rowsOrig, _ := rOrig.ReadAll()
	rowsGot, _ := rGot.ReadAll()
	if len(rowsOrig) != len(rowsGot) || rowsOrig[1][1] != rowsGot[1][1] {
		t.Fatalf("restored CSV mismatch: got %v, want %v", rowsGot, rowsOrig)
	}
}
