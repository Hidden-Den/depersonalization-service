package preview

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/formats"

	"github.com/xuri/excelize/v2"
)

func buildTestODSFile(t *testing.T, dir, name, sheetName string, headers []string, rows [][]string) string {
	t.Helper()
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)

	mw, _ := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	_, _ = mw.Write([]byte("application/vnd.oasis.opendocument.spreadsheet"))
	sw, _ := zw.Create("styles.xml")
	_, _ = sw.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"/>`))

	var content bytes.Buffer
	content.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
 <office:body><office:spreadsheet><table:table table:name="` + sheetName + `">`)
	writeRow := func(cells []string) {
		content.WriteString(`<table:table-row>`)
		for _, c := range cells {
			content.WriteString(`<table:table-cell office:value-type="string"><text:p>` + c + `</text:p></table:table-cell>`)
		}
		content.WriteString(`</table:table-row>`)
	}
	writeRow(headers)
	for _, r := range rows {
		writeRow(r)
	}
	content.WriteString(`</table:table></office:spreadsheet></office:body></office:document-content>`)

	cw, _ := zw.Create("content.xml")
	_, _ = cw.Write(content.Bytes())
	_ = zw.Close()

	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0644); err != nil {
		t.Fatalf("write ods: %v", err)
	}
	return p
}

func TestPreviewMatchesProcessed_AllFormats(t *testing.T) {
	dir := t.TempDir()
	salt := "parity-salt"
	svc := New()
	headers := []string{"ФИО", "Комментарий"}
	dataRows := [][]string{
		{"Иванов Иван Иванович", "Звонила 12.03.2026, тел. +7 (900) 000-00-11"},
		{"Петров Пётр Петрович", "Запись 15.04.2026, тел. +7 (900) 000-00-12"},
	}
	prevOpts := domain.PreviewOptions{
		FreeTextExclusions: map[int][]string{2: {"DATE"}},
	}

	// 1. CSV
	csvPath := filepath.Join(dir, "test.csv")
	var csvRaw bytes.Buffer
	cw := csv.NewWriter(&csvRaw)
	_ = cw.Write(headers)
	for _, r := range dataRows {
		_ = cw.Write(r)
	}
	cw.Flush()
	_ = os.WriteFile(csvPath, csvRaw.Bytes(), 0644)

	prevCSV, err := svc.GetSheetRowsWithOptions(context.Background(), csvPath, "", 0, 10, salt, prevOpts)
	if err != nil {
		t.Fatalf("CSV preview: %v", err)
	}
	var csvProc bytes.Buffer
	_ = formats.NewCSVHandler(anonymizer.New(salt)).Process(context.Background(), bytes.NewReader(csvRaw.Bytes()), &csvProc, map[string]interface{}{
		"salt":                          salt,
		"free_text_exclusions_by_sheet": map[string]map[int][]string{"": {2: {"DATE"}}},
	})
	procCSVRows, _ := csv.NewReader(&csvProc).ReadAll()
	for i, pr := range prevCSV {
		if pr.After[0] != procCSVRows[i+1][0] || pr.After[1] != procCSVRows[i+1][1] {
			t.Errorf("CSV row %d mismatch: preview=%v processed=%v", i, pr.After, procCSVRows[i+1])
		}
	}

	// 2. XLSX
	xlsxPath := filepath.Join(dir, "test.xlsx")
	xf := excelize.NewFile()
	_ = xf.SetCellValue("Sheet1", "A1", headers[0])
	_ = xf.SetCellValue("Sheet1", "B1", headers[1])
	for i, r := range dataRows {
		_ = xf.SetCellValue("Sheet1", fmt.Sprintf("A%d", i+2), r[0])
		_ = xf.SetCellValue("Sheet1", fmt.Sprintf("B%d", i+2), r[1])
	}
	_ = xf.SaveAs(xlsxPath)
	_ = xf.Close()

	prevXLSX, err := svc.GetSheetRowsWithOptions(context.Background(), xlsxPath, "Sheet1", 0, 10, salt, prevOpts)
	if err != nil {
		t.Fatalf("XLSX preview: %v", err)
	}
	var xlsxProc bytes.Buffer
	xfIn, _ := os.Open(xlsxPath)
	_ = formats.NewExcelHandler(anonymizer.New(salt)).Process(context.Background(), xfIn, &xlsxProc, map[string]interface{}{
		"salt":                          salt,
		"input_path":                    xlsxPath,
		"free_text_exclusions_by_sheet": map[string]map[int][]string{"Sheet1": {2: {"DATE"}}},
	})
	_ = xfIn.Close()
	procXL, _ := excelize.OpenReader(bytes.NewReader(xlsxProc.Bytes()))
	procXLSXRows, _ := procXL.GetRows("Sheet1")
	_ = procXL.Close()
	for i, pr := range prevXLSX {
		if pr.After[0] != procXLSXRows[i+1][0] || pr.After[1] != procXLSXRows[i+1][1] {
			t.Errorf("XLSX row %d mismatch: preview=%v processed=%v", i, pr.After, procXLSXRows[i+1])
		}
	}

	// 3. ODS
	odsPath := buildTestODSFile(t, dir, "test.ods", "Sheet1", headers, dataRows)
	prevODS, err := svc.GetSheetRowsWithOptions(context.Background(), odsPath, "Sheet1", 0, 10, salt, prevOpts)
	if err != nil {
		t.Fatalf("ODS preview: %v", err)
	}
	odsBytes, _ := os.ReadFile(odsPath)
	var odsProcXLSX bytes.Buffer
	_, err = formats.NewODSHandler(anonymizer.New(salt)).ProcessToXLSX(context.Background(), bytes.NewReader(odsBytes), int64(len(odsBytes)), &odsProcXLSX, map[string]interface{}{
		"salt":                          salt,
		"free_text_exclusions_by_sheet": map[string]map[int][]string{"Sheet1": {2: {"DATE"}}},
	})
	if err != nil {
		t.Fatalf("ODS ProcessToXLSX: %v", err)
	}
	procODSXL, _ := excelize.OpenReader(bytes.NewReader(odsProcXLSX.Bytes()))
	procODSRows, _ := procODSXL.GetRows("Sheet1")
	_ = procODSXL.Close()
	for i, pr := range prevODS {
		if pr.After[0] != procODSRows[i+1][0] || pr.After[1] != procODSRows[i+1][1] {
			t.Errorf("ODS row %d mismatch: preview=%v processed=%v", i, pr.After, procODSRows[i+1])
		}
	}

	// 4. XLS
	fixtureSrc, err := os.ReadFile(filepath.Join("..", "..", "..", "pkg", "formats", "xls_fixture_test.go"))
	if err != nil {
		t.Fatalf("read xls fixture: %v", err)
	}
	startQ := strings.Index(string(fixtureSrc), `const TestXLSBase64 = "`) + len(`const TestXLSBase64 = "`)
	endQ := strings.LastIndex(string(fixtureSrc), `"`)
	xlsRaw, err := base64.StdEncoding.DecodeString(string(fixtureSrc[startQ:endQ]))
	if err != nil {
		t.Fatalf("decode xls fixture: %v", err)
	}
	xlsPath := filepath.Join(dir, "Table.xls")
	_ = os.WriteFile(xlsPath, xlsRaw, 0644)
	prevXLS, err := svc.GetSheetRowsWithOptions(context.Background(), xlsPath, "Table", 0, 20, salt, domain.PreviewOptions{
		FreeTextCols:       []int{3},
		FreeTextExclusions: map[int][]string{3: {"DATE"}},
	})
	if err != nil {
		t.Fatalf("XLS preview: %v", err)
	}
	var xlsProc bytes.Buffer
	_, err = formats.NewXLSHandler(anonymizer.New(salt)).ProcessToXLSX(context.Background(), xlsPath, &xlsProc, map[string]interface{}{
		"salt":                          salt,
		"column_modes_by_sheet":         map[string]map[int]string{"Table": {3: "free_text"}},
		"free_text_exclusions_by_sheet": map[string]map[int][]string{"Table": {3: {"DATE"}}},
	})
	if err != nil {
		t.Fatalf("XLS ProcessToXLSX: %v", err)
	}
	procXLSXL, _ := excelize.OpenReader(bytes.NewReader(xlsProc.Bytes()))
	procXLSRows, _ := procXLSXL.GetRows("Table")
	_ = procXLSXL.Close()
	for i, pr := range prevXLS {
		if len(procXLSRows[i+1]) >= 3 && pr.After[2] != procXLSRows[i+1][2] {
			t.Errorf("XLS row %d mismatch: preview=%v processed=%v", i, pr.After, procXLSRows[i+1])
		}
	}

	// 5. XLSB
	xlsbPath := buildTestXLSBFile(t, dir, "test.xlsb", "Sheet1", headers, dataRows)
	prevXLSB, err := svc.GetSheetRowsWithOptions(context.Background(), xlsbPath, "Sheet1", 0, 20, salt, prevOpts)
	if err != nil {
		t.Fatalf("XLSB preview: %v", err)
	}
	var xlsbProc bytes.Buffer
	_, err = formats.NewXLSBHandler(anonymizer.New(salt)).ProcessToXLSX(context.Background(), xlsbPath, &xlsbProc, map[string]interface{}{
		"salt":                          salt,
		"free_text_exclusions_by_sheet": map[string]map[int][]string{"Sheet1": {2: {"DATE"}}},
	})
	if err != nil {
		t.Fatalf("XLSB ProcessToXLSX: %v", err)
	}
	procXLSBXL, _ := excelize.OpenReader(bytes.NewReader(xlsbProc.Bytes()))
	procXLSBRows, _ := procXLSBXL.GetRows("Sheet1")
	_ = procXLSBXL.Close()
	for i, pr := range prevXLSB {
		if pr.After[0] != procXLSBRows[i+1][0] || pr.After[1] != procXLSBRows[i+1][1] {
			t.Errorf("XLSB row %d mismatch: preview=%v processed=%v", i, pr.After, procXLSBRows[i+1])
		}
	}
}

func buildTestXLSBFile(t *testing.T, dir, filename, sheetName string, headers []string, dataRows [][]string) string {
	t.Helper()
	writeID := func(buf *bytes.Buffer, id int) {
		for {
			b := id & 0xFF
			id >>= 8
			if id > 0 {
				buf.WriteByte(byte(b) | 0x80)
			} else {
				buf.WriteByte(byte(b) &^ 0x80)
				break
			}
		}
	}
	writeLen := func(buf *bytes.Buffer, n int) {
		for {
			b := n & 0x7F
			n >>= 7
			if n > 0 {
				buf.WriteByte(byte(b) | 0x80)
			} else {
				buf.WriteByte(byte(b))
				break
			}
		}
	}
	writeRec := func(buf *bytes.Buffer, id int, payload []byte) {
		writeID(buf, id)
		writeLen(buf, len(payload))
		buf.Write(payload)
	}
	encStr := func(s string) []byte {
		runes := []rune(s)
		var sb bytes.Buffer
		_ = binary.Write(&sb, binary.LittleEndian, uint32(len(runes)))
		for _, r := range runes {
			_ = binary.Write(&sb, binary.LittleEndian, uint16(r))
		}
		return sb.Bytes()
	}
	le32 := func(v uint32) []byte {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, v)
		return b
	}

	var allStrs []string
	strMap := make(map[string]uint32)
	addStr := func(s string) uint32 {
		if idx, ok := strMap[s]; ok {
			return idx
		}
		idx := uint32(len(allStrs))
		strMap[s] = idx
		allStrs = append(allStrs, s)
		return idx
	}
	for _, h := range headers {
		addStr(h)
	}
	for _, row := range dataRows {
		for _, cell := range row {
			addStr(cell)
		}
	}

	var sst bytes.Buffer
	sstPayload := make([]byte, 8)
	binary.LittleEndian.PutUint32(sstPayload[0:], uint32(len(allStrs)))
	binary.LittleEndian.PutUint32(sstPayload[4:], uint32(len(allStrs)))
	writeRec(&sst, 0x019F, sstPayload)
	for _, s := range allStrs {
		writeRec(&sst, 0x0013, append([]byte{0x00}, encStr(s)...))
	}
	writeRec(&sst, 0x01A0, nil)

	var wb bytes.Buffer
	writeRec(&wb, 0x0183, nil)
	writeRec(&wb, 0x018F, nil)
	var sheetRec bytes.Buffer
	sheetRec.Write(le32(0))
	sheetRec.Write(le32(1))
	sheetRec.Write(encStr("rId1"))
	sheetRec.Write(encStr(sheetName))
	writeRec(&wb, 0x019C, sheetRec.Bytes())
	writeRec(&wb, 0x0190, nil)
	writeRec(&wb, 0x0184, nil)

	var ws bytes.Buffer
	writeRec(&ws, 0x0181, nil)
	var dim bytes.Buffer
	dim.Write(le32(0))
	dim.Write(le32(uint32(len(dataRows))))
	dim.Write(le32(0))
	dim.Write(le32(uint32(len(headers) - 1)))
	writeRec(&ws, 0x0194, dim.Bytes())
	writeRec(&ws, 0x0191, nil)
	writeRec(&ws, 0x0000, le32(0))
	for cIdx, h := range headers {
		var c bytes.Buffer
		c.Write(le32(uint32(cIdx)))
		c.Write(le32(0))
		c.Write(le32(strMap[h]))
		writeRec(&ws, 0x0007, c.Bytes())
	}
	for rIdx, row := range dataRows {
		writeRec(&ws, 0x0000, le32(uint32(rIdx+1)))
		for cIdx, val := range row {
			var c bytes.Buffer
			c.Write(le32(uint32(cIdx)))
			c.Write(le32(0))
			c.Write(le32(strMap[val]))
			writeRec(&ws, 0x0007, c.Bytes())
		}
	}
	writeRec(&ws, 0x0192, nil)
	writeRec(&ws, 0x0182, nil)

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	relsXML := `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.bin"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.bin"/></Relationships>`
	for _, entry := range []struct {
		name string
		data []byte
	}{
		{"xl/_rels/workbook.bin.rels", []byte(relsXML)},
		{"xl/workbook.bin", wb.Bytes()},
		{"xl/sharedStrings.bin", sst.Bytes()},
		{"xl/worksheets/sheet1.bin", ws.Bytes()},
	} {
		w, _ := zw.Create(entry.name)
		_, _ = w.Write(entry.data)
	}
	_ = zw.Close()
	p := filepath.Join(dir, filename)
	if err := os.WriteFile(p, zipBuf.Bytes(), 0644); err != nil {
		t.Fatalf("write xlsb: %v", err)
	}
	return p
}

func TestPreviewPaginationWithExclusions_MatchesProcessed(t *testing.T) {
	dir := t.TempDir()
	salt := "page-salt"
	svc := New()

	var csvRaw bytes.Buffer
	cw := csv.NewWriter(&csvRaw)
	_ = cw.Write([]string{"ID", "Комментарий"})
	for i := 1; i <= 5; i++ {
		_ = cw.Write([]string{
			fmt.Sprintf("%d", i),
			fmt.Sprintf("Клиент звонил 1%d.03.2026, тел. +7 (900) 000-00-1%d", i, i),
		})
	}
	cw.Flush()
	csvPath := filepath.Join(dir, "paged.csv")
	_ = os.WriteFile(csvPath, csvRaw.Bytes(), 0644)

	var csvProc bytes.Buffer
	_ = formats.NewCSVHandler(anonymizer.New(salt)).Process(context.Background(), bytes.NewReader(csvRaw.Bytes()), &csvProc, map[string]interface{}{
		"salt":                          salt,
		"free_text_exclusions_by_sheet": map[string]map[int][]string{"": {2: {"DATE"}}},
	})
	procRows, _ := csv.NewReader(&csvProc).ReadAll()

	page2, err := svc.GetSheetRowsWithOptions(context.Background(), csvPath, "", 2, 3, salt, domain.PreviewOptions{
		FreeTextExclusions: map[int][]string{2: {"DATE"}},
	})
	if err != nil {
		t.Fatalf("page2 preview: %v", err)
	}
	if len(page2) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(page2))
	}
	for i, pr := range page2 {
		want := procRows[i+3][1]
		if pr.After[1] != want {
			t.Errorf("page2 row %d mismatch: got %q, want %q", i, pr.After[1], want)
		}
	}
}

func TestGetFreeTextCategories_AllRowsAndFragments(t *testing.T) {
	dir := t.TempDir()
	svc := New()

	// Build 120-row CSV: EMAIL appears ONLY on row 100; row 1 has 2 dates in one cell.
	var csvRaw bytes.Buffer
	cw := csv.NewWriter(&csvRaw)
	_ = cw.Write([]string{"ID", "Комментарий"})
	for i := 1; i <= 120; i++ {
		text := "Обычная заметка без персональных данных"
		switch i {
		case 1:
			text = "Встречи 12.03.2026 и 15.04.2026, тел. +7 (900) 000-00-01"
		case 100:
			text = "Почта клиента client100@example.com, тел. +7 (900) 000-00-99"
		}
		_ = cw.Write([]string{fmt.Sprintf("%d", i), text})
	}
	cw.Flush()
	csvPath := filepath.Join(dir, "many.csv")
	_ = os.WriteFile(csvPath, csvRaw.Bytes(), 0644)

	cats, err := svc.GetFreeTextCategories(context.Background(), csvPath, "", 2)
	if err != nil {
		t.Fatalf("GetFreeTextCategories CSV: %v", err)
	}
	got := make(map[string]int, len(cats))
	for _, c := range cats {
		got[c.Type] = c.Count
	}
	if got["DATE"] != 2 {
		t.Errorf("expected DATE count=2 (fragment count), got %d (all=%+v)", got["DATE"], cats)
	}
	if got["PHONE"] != 2 {
		t.Errorf("expected PHONE count=2, got %d (all=%+v)", got["PHONE"], cats)
	}
	if got["EMAIL"] != 1 {
		t.Errorf("expected EMAIL from row 100 count=1, got %d (all=%+v)", got["EMAIL"], cats)
	}

	// Same check for XLSX (> 40 rows so streaming second pass runs)
	xlsxPath := filepath.Join(dir, "many.xlsx")
	xf := excelize.NewFile()
	_ = xf.SetCellValue("Sheet1", "A1", "ID")
	_ = xf.SetCellValue("Sheet1", "B1", "Комментарий")
	for i := 1; i <= 120; i++ {
		text := "Обычная заметка без персональных данных"
		if i == 1 {
			text = "Встречи 12.03.2026 и 15.04.2026"
		} else if i == 100 {
			text = "Почта клиента client100@example.com"
		}
		_ = xf.SetCellValue("Sheet1", fmt.Sprintf("A%d", i+1), i)
		_ = xf.SetCellValue("Sheet1", fmt.Sprintf("B%d", i+1), text)
	}
	_ = xf.SaveAs(xlsxPath)
	_ = xf.Close()

	xcats, err := svc.GetFreeTextCategories(context.Background(), xlsxPath, "Sheet1", 2)
	if err != nil {
		t.Fatalf("GetFreeTextCategories XLSX: %v", err)
	}
	xgot := make(map[string]int, len(xcats))
	for _, c := range xcats {
		xgot[c.Type] = c.Count
	}
	if xgot["DATE"] != 2 || xgot["EMAIL"] != 1 {
		t.Errorf("XLSX categories mismatch: %+v", xcats)
	}

	// ODS check
	odsPath := buildTestODSFile(t, dir, "many.ods", "Sheet1", []string{"ID", "Комментарий"}, [][]string{
		{"1", "Встречи 12.03.2026 и 15.04.2026"},
		{"2", "Почта client@example.com"},
	})
	ocats, err := svc.GetFreeTextCategories(context.Background(), odsPath, "Sheet1", 2)
	if err != nil {
		t.Fatalf("GetFreeTextCategories ODS: %v", err)
	}
	if len(ocats) != 2 || ocats[0].Type != "DATE" || ocats[0].Count != 2 {
		t.Errorf("ODS categories mismatch: %+v", ocats)
	}

	// XLSB check
	xlsbPath := buildTestXLSBFile(t, dir, "many.xlsb", "Sheet1", []string{"ID", "Комментарий"}, [][]string{
		{"1", "Встречи 12.03.2026 и 15.04.2026"},
		{"2", "Почта client@example.com"},
	})
	bcats, err := svc.GetFreeTextCategories(context.Background(), xlsbPath, "Sheet1", 2)
	if err != nil {
		t.Fatalf("GetFreeTextCategories XLSB: %v", err)
	}
	if len(bcats) != 2 || bcats[0].Type != "DATE" || bcats[0].Count != 2 {
		t.Errorf("XLSB categories mismatch: %+v", bcats)
	}
}

func TestGetFreeTextCategories_MultiRowHeaderAndCancel(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "multi_hdr.csv")
	content := strings.Join([]string{
		"Отчёт 12.03.2026,выгрузка",
		"ID,Комментарий",
		"1,Телефон +7 (900) 000-00-11",
	}, "\n") + "\n"
	_ = os.WriteFile(csvPath, []byte(content), 0644)

	svc := New()
	cats, err := svc.GetFreeTextCategories(context.Background(), csvPath, "", 2)
	if err != nil {
		t.Fatalf("GetFreeTextCategories: %v", err)
	}
	if len(cats) != 1 || cats[0].Type != "PHONE" || cats[0].Count != 1 {
		t.Errorf("expected only PHONE from data rows, got %+v", cats)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.GetFreeTextCategories(ctx, csvPath, "", 2); err != context.Canceled {
		t.Errorf("expected context.Canceled, got %v", err)
	}
}
