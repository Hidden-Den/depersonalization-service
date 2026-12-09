package processor

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/internal/service/inspector"
	"dep_service/internal/service/keymanager"
	"dep_service/internal/service/preview"
)

func wrk192Rows() [][]string {
	rows := make([][]string, 0, 50)
	rows = append(rows, []string{"Поле_1", "Поле_2"})
	for i := 1; i <= 43; i++ {
		if i%2 == 0 {
			rows = append(rows, []string{"", fmt.Sprintf("code-%d", i)})
		} else {
			rows = append(rows, []string{"обычная строка", fmt.Sprintf("code-%d", i)})
		}
	}
	// Rows 45..48 (1-based including header) contain PII below first 40 rows:
	rows = append(rows,
		[]string{"Клиент Иванов Иван Иванович", "code-44"},
		[]string{"тел. +7 916 123-45-67", "code-45"},
		[]string{"почта ivanov@example.com", "code-46"},
		[]string{"паспорт 4510 123456", "code-47"},
	)
	return rows
}

func buildWRK192CSV(t *testing.T, dir string, rows [][]string) string {
	t.Helper()
	var sb strings.Builder
	for _, r := range rows {
		sb.WriteString(strings.Join(r, ","))
		sb.WriteByte('\n')
	}
	p := filepath.Join(dir, "deep.csv")
	if err := os.WriteFile(p, []byte(sb.String()), 0644); err != nil {
		t.Fatalf("write csv: %v", err)
	}
	return p
}

func buildWRK192XLSX(t *testing.T, dir string, rows [][]string) string {
	t.Helper()
	f := excelize.NewFile()
	for rIdx, r := range rows {
		for cIdx, v := range r {
			cell, _ := excelize.CoordinatesToCellName(cIdx+1, rIdx+1)
			_ = f.SetCellValue("Sheet1", cell, v)
		}
	}
	p := filepath.Join(dir, "deep.xlsx")
	if err := f.SaveAs(p); err != nil {
		t.Fatalf("save xlsx: %v", err)
	}
	_ = f.Close()
	return p
}

func buildWRK192ODS(t *testing.T, dir string, rows [][]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mh := &zip.FileHeader{Name: "mimetype", Method: zip.Store}
	mw, _ := zw.CreateHeader(mh)
	_, _ = mw.Write([]byte("application/vnd.oasis.opendocument.spreadsheet"))

	var xmlBuf strings.Builder
	xmlBuf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<office:document-content xmlns:office="urn:oasis.names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis.names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis.names:tc:opendocument:xmlns:text:1.0">` +
		`<office:body><office:spreadsheet><table:table table:name="Sheet1">`)
	for _, r := range rows {
		xmlBuf.WriteString(`<table:table-row>`)
		for _, v := range r {
			if v == "" {
				xmlBuf.WriteString(`<table:table-cell/>`)
			} else {
				xmlBuf.WriteString(`<table:table-cell office:value-type="string"><text:p>`)
				xmlBuf.WriteString(v)
				xmlBuf.WriteString(`</text:p></table:table-cell>`)
			}
		}
		xmlBuf.WriteString(`</table:table-row>`)
	}
	xmlBuf.WriteString(`</table:table></office:spreadsheet></office:body></office:document-content>`)
	cw, _ := zw.Create("content.xml")
	_, _ = cw.Write([]byte(xmlBuf.String()))
	_ = zw.Close()

	p := filepath.Join(dir, "deep.ods")
	if err := os.WriteFile(p, buf.Bytes(), 0644); err != nil {
		t.Fatalf("write ods: %v", err)
	}
	return p
}

func biffRec(id uint16, data []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, id)
	_ = binary.Write(&b, binary.LittleEndian, uint16(len(data)))
	b.Write(data)
	return b.Bytes()
}

func biffStr16(s string) []byte {
	u := utf16.Encode([]rune(s))
	var b bytes.Buffer
	_ = binary.Write(&b, binary.LittleEndian, uint16(len(u)))
	b.WriteByte(1) // UTF-16LE flag
	for _, ch := range u {
		_ = binary.Write(&b, binary.LittleEndian, ch)
	}
	return b.Bytes()
}

func buildWRK192XLSB(t *testing.T, dir string, rows [][]string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	addBin := func(name string, payload []byte) {
		w, _ := zw.Create(name)
		_, _ = w.Write(payload)
	}
	addBin("[Content_Types].xml", []byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="bin" ContentType="application/vnd.ms-excel.sheet.binary.macroEnabled.main"/></Types>`))
	addBin("_rels/.rels", []byte(`<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.bin"/></Relationships>`))
	addBin("xl/_rels/workbook.bin.rels", []byte(`<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.bin"/></Relationships>`))

	xlsbRec := func(id uint32, data []byte) []byte {
		var r bytes.Buffer
		writeVar := func(v uint32) {
			for {
				b := byte(v & 0x7F)
				v >>= 7
				if v != 0 {
					b |= 0x80
				}
				r.WriteByte(b)
				if v == 0 {
					break
				}
			}
		}
		writeVar(id)
		writeVar(uint32(len(data)))
		r.Write(data)
		return r.Bytes()
	}
	xlsbStr := func(s string) []byte {
		u := utf16.Encode([]rune(s))
		var b bytes.Buffer
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(u)))
		for _, ch := range u {
			_ = binary.Write(&b, binary.LittleEndian, ch)
		}
		return b.Bytes()
	}

	var wb bytes.Buffer
	wb.Write(xlsbRec(0x0083, nil)) // BrtBeginBook
	wb.Write(xlsbRec(0x008F, nil)) // BrtBeginBundleShs
	var sh bytes.Buffer
	_ = binary.Write(&sh, binary.LittleEndian, uint32(0))
	_ = binary.Write(&sh, binary.LittleEndian, uint32(1))
	sh.Write(xlsbStr("rId1"))
	sh.Write(xlsbStr("Sheet1"))
	wb.Write(xlsbRec(0x009C, sh.Bytes())) // BrtBundleSh
	wb.Write(xlsbRec(0x0090, nil))        // BrtEndBundleShs
	wb.Write(xlsbRec(0x0084, nil))        // BrtEndBook
	addBin("xl/workbook.bin", wb.Bytes())

	var ws bytes.Buffer
	ws.Write(xlsbRec(0x0081, nil)) // BrtBeginSheet
	ws.Write(xlsbRec(0x0091, nil)) // BrtBeginSheetData
	for rIdx, r := range rows {
		var rh bytes.Buffer
		_ = binary.Write(&rh, binary.LittleEndian, uint32(rIdx))
		_ = binary.Write(&rh, binary.LittleEndian, uint32(0))
		ws.Write(xlsbRec(0x0000, rh.Bytes())) // BrtRowHdr
		for cIdx, v := range r {
			if v == "" {
				continue
			}
			var cell bytes.Buffer
			_ = binary.Write(&cell, binary.LittleEndian, uint32(cIdx))
			_ = binary.Write(&cell, binary.LittleEndian, uint32(0))
			cell.Write(xlsbStr(v))
			ws.Write(xlsbRec(0x0008, cell.Bytes())) // BrtCellIsst / inline string (0x0008 = BrtCellSt)
		}
	}
	ws.Write(xlsbRec(0x0092, nil)) // BrtEndSheetData
	ws.Write(xlsbRec(0x0082, nil)) // BrtEndSheet
	addBin("xl/worksheets/sheet1.bin", ws.Bytes())
	_ = zw.Close()

	p := filepath.Join(dir, "deep.xlsb")
	if err := os.WriteFile(p, buf.Bytes(), 0644); err != nil {
		t.Fatalf("write xlsb: %v", err)
	}
	return p
}

func buildWRK192XLS(t *testing.T, dir string, rows [][]string) string {
	t.Helper()
	// Build minimal BIFF8 Workbook stream wrapped in an OLE2/CDF container.
	var globals bytes.Buffer
	globals.Write(biffRec(0x0809, []byte{0x00, 0x06, 0x05, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})) // BOF globals
	globals.Write(biffRec(0x0042, []byte{0xB0, 0x04}))                                                 // CODEPAGE 1200 (UTF-16LE)

	// Placeholder BOUNDSHEET (offset patched below)
	boundSheetPos := globals.Len()
	var bsPayload bytes.Buffer
	_ = binary.Write(&bsPayload, binary.LittleEndian, uint32(0))
	bsPayload.WriteByte(0)
	bsPayload.WriteByte(0)
	bsPayload.WriteByte(6) // len("Sheet1")
	bsPayload.WriteByte(0) // compressed
	bsPayload.WriteString("Sheet1")
	globals.Write(biffRec(0x0085, bsPayload.Bytes()))
	globals.Write(biffRec(0x000A, nil)) // EOF

	sheetOffset := uint32(globals.Len())
	binary.LittleEndian.PutUint32(globals.Bytes()[boundSheetPos+4:boundSheetPos+8], sheetOffset)

	var sheet bytes.Buffer
	sheet.Write(biffRec(0x0809, []byte{0x00, 0x06, 0x10, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})) // BOF worksheet
	var dims bytes.Buffer
	_ = binary.Write(&dims, binary.LittleEndian, uint32(0))
	_ = binary.Write(&dims, binary.LittleEndian, uint32(len(rows)))
	_ = binary.Write(&dims, binary.LittleEndian, uint16(0))
	_ = binary.Write(&dims, binary.LittleEndian, uint16(2))
	_ = binary.Write(&dims, binary.LittleEndian, uint16(0))
	sheet.Write(biffRec(0x0200, dims.Bytes())) // DIMENSIONS
	for rIdx, r := range rows {
		var rowRec bytes.Buffer
		_ = binary.Write(&rowRec, binary.LittleEndian, uint16(rIdx))
		_ = binary.Write(&rowRec, binary.LittleEndian, uint16(0))
		_ = binary.Write(&rowRec, binary.LittleEndian, uint16(len(r)))
		rowRec.Write(make([]byte, 10))
		sheet.Write(biffRec(0x0208, rowRec.Bytes())) // ROW
		for cIdx, v := range r {
			if v == "" {
				continue
			}
			var lbl bytes.Buffer
			_ = binary.Write(&lbl, binary.LittleEndian, uint16(rIdx))
			_ = binary.Write(&lbl, binary.LittleEndian, uint16(cIdx))
			_ = binary.Write(&lbl, binary.LittleEndian, uint16(0)) // xf
			lbl.Write(biffStr16(v))
			sheet.Write(biffRec(0x0204, lbl.Bytes())) // LABEL
		}
	}
	sheet.Write(biffRec(0x000A, nil)) // EOF

	wb := append(globals.Bytes(), sheet.Bytes()...)
	// Pad workbook stream to >= 4096 bytes so it uses regular sectors (not mini-stream)
	for len(wb) < 4096 || len(wb)%512 != 0 {
		wb = append(wb, 0)
	}
	wbSectors := len(wb) / 512

	// OLE2 layout: Header (512B) | Sec 0: FAT | Sec 1: Dir | Sec 2..2+wbSectors-1: Workbook
	totalSectors := 2 + wbSectors
	out := make([]byte, 512+totalSectors*512)
	// Header
	copy(out[0:8], []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	binary.LittleEndian.PutUint16(out[0x18:0x1A], 0x003E)
	binary.LittleEndian.PutUint16(out[0x1A:0x1C], 0x0003)
	binary.LittleEndian.PutUint16(out[0x1C:0x1E], 0xFFFE)
	binary.LittleEndian.PutUint16(out[0x1E:0x20], 9) // 512B sectors
	binary.LittleEndian.PutUint16(out[0x20:0x22], 6) // 64B mini-sectors
	binary.LittleEndian.PutUint32(out[0x2C:0x30], 1) // 1 FAT sector
	binary.LittleEndian.PutUint32(out[0x30:0x34], 1) // Dir starts at sector 1
	binary.LittleEndian.PutUint32(out[0x38:0x3C], 4096)
	binary.LittleEndian.PutUint32(out[0x3C:0x40], 0xFFFFFFFE) // no miniFAT
	binary.LittleEndian.PutUint32(out[0x44:0x48], 0xFFFFFFFE) // no DIFAT
	for i := 0; i < 109; i++ {
		val := uint32(0xFFFFFFFF)
		if i == 0 {
			val = 0 // FAT at sector 0
		}
		binary.LittleEndian.PutUint32(out[0x4C+i*4:0x50+i*4], val)
	}

	// Sector 0: FAT
	fatOff := 512
	for i := 0; i < 128; i++ {
		binary.LittleEndian.PutUint32(out[fatOff+i*4:fatOff+(i+1)*4], 0xFFFFFFFF)
	}
	binary.LittleEndian.PutUint32(out[fatOff+0*4:fatOff+1*4], 0xFFFFFFFD) // FAT sector
	binary.LittleEndian.PutUint32(out[fatOff+1*4:fatOff+2*4], 0xFFFFFFFE) // Dir end
	for i := 0; i < wbSectors; i++ {
		next := uint32(2 + i + 1)
		if i == wbSectors-1 {
			next = 0xFFFFFFFE
		}
		binary.LittleEndian.PutUint32(out[fatOff+(2+i)*4:fatOff+(3+i)*4], next)
	}

	// Sector 1: Directory (Root Entry + Workbook)
	dirOff := 512 + 512
	writeDirName := func(entry []byte, name string) {
		u := utf16.Encode([]rune(name))
		for idx, ch := range u {
			binary.LittleEndian.PutUint16(entry[idx*2:idx*2+2], ch)
		}
		binary.LittleEndian.PutUint16(entry[0x40:0x42], uint16((len(u)+1)*2))
	}
	root := out[dirOff : dirOff+128]
	writeDirName(root, "Root Entry")
	root[0x42] = 5 // Root Storage
	root[0x43] = 1
	binary.LittleEndian.PutUint32(root[0x44:0x48], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(root[0x48:0x4C], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(root[0x4C:0x50], 1) // child = entry 1
	binary.LittleEndian.PutUint32(root[0x74:0x78], 0xFFFFFFFE)

	wbDir := out[dirOff+128 : dirOff+256]
	writeDirName(wbDir, "Workbook")
	wbDir[0x42] = 2 // Stream
	wbDir[0x43] = 1
	binary.LittleEndian.PutUint32(wbDir[0x44:0x48], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(wbDir[0x48:0x4C], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(wbDir[0x4C:0x50], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(wbDir[0x74:0x78], 2) // start sector 2
	binary.LittleEndian.PutUint32(wbDir[0x78:0x7C], uint32(len(wb)))

	// Sectors 2..: Workbook
	copy(out[512+2*512:], wb)

	p := filepath.Join(dir, "deep.xls")
	if err := os.WriteFile(p, out, 0644); err != nil {
		t.Fatalf("write xls: %v", err)
	}
	return p
}

func TestWRK192_ManualFreeTextDeepRows_AllFormats(t *testing.T) {
	dir := t.TempDir()
	rows := wrk192Rows()

	cases := []struct {
		name      string
		path      string
		sheetName string
		outExt    string
	}{
		{"csv", buildWRK192CSV(t, dir, rows), "", ".csv"},
		{"xlsx", buildWRK192XLSX(t, dir, rows), "Sheet1", ".xlsx"},
		{"xls", buildWRK192XLS(t, dir, rows), "Sheet1", ".xlsx"},
		{"xlsb", buildWRK192XLSB(t, dir, rows), "Sheet1", ".xlsx"},
		{"ods", buildWRK192ODS(t, dir, rows), "Sheet1", ".ods"},
	}

	insp := inspector.New()
	prev := preview.New()
	proc := New(keymanager.New(), insp)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := insp.Inspect(context.Background(), tc.path)
			if err != nil {
				t.Fatalf("Inspect(%s) failed: %v", tc.name, err)
			}
			// Opening a file never switches free-text search on by itself, even when
			// PII shows up deep below the sample.
			for _, e := range info.Entities {
				if e.ColumnName == "Поле_1" {
					t.Fatalf("Inspect(%s): Поле_1 must not be typed automatically, got entities=%+v", tc.name, info.Entities)
				}
			}

			// With the column switched to free-text mode by the user, rows far below
			// the sample (0-based data offset 43 -> rows 45..48) are masked.
			prevRows, err := prev.GetSheetRowsWithOptions(context.Background(), tc.path, tc.sheetName, 43, 10, "salt-192", domain.PreviewOptions{
				FreeTextCols: []int{1},
			})
			if err != nil {
				t.Fatalf("GetSheetRowsWithOptions(%s) failed: %v", tc.name, err)
			}
			if len(prevRows) < 4 {
				t.Fatalf("Preview(%s): expected >=4 rows from offset 43, got %d", tc.name, len(prevRows))
			}
			for idx, pr := range prevRows {
				if strings.Contains(pr.After[0], "Иванов") || strings.Contains(pr.After[0], "916 123-45-67") || strings.Contains(pr.After[0], "ivanov@example.com") || strings.Contains(pr.After[0], "4510 123456") {
					t.Fatalf("Preview(%s) row %d leaked PII: %q", tc.name, idx, pr.After[0])
				}
			}

			// Process to output file
			outPath := filepath.Join(dir, "out_"+tc.name+tc.outExt)
			_, err = proc.Process(context.Background(), domain.ProcessOptions{
				InputPath:          tc.path,
				OutputPath:         outPath,
				Salt:               "salt-192",
				ColumnModesBySheet: map[string]map[int]string{tc.sheetName: {1: "free_text"}},
			}, nil)
			if err != nil {
				t.Fatalf("Process(%s) failed: %v", tc.name, err)
			}

			// Read back saved file via PreviewService (or raw bytes) to confirm parity & zero PII leaks
			savedRows, err := prev.GetSheetRowsWithOptions(context.Background(), outPath, tc.sheetName, 43, 10, "salt-192", domain.PreviewOptions{})
			if err != nil {
				t.Fatalf("Read back saved(%s) failed: %v", tc.name, err)
			}
			for idx := 0; idx < 4; idx++ {
				if prevRows[idx].After[0] != savedRows[idx].Before[0] {
					t.Fatalf("%s preview vs saved mismatch at row %d: preview=%q, saved=%q", tc.name, idx, prevRows[idx].After[0], savedRows[idx].Before[0])
				}
				if strings.Contains(savedRows[idx].Before[0], "Иванов") || strings.Contains(savedRows[idx].Before[0], "916 123-45-67") || strings.Contains(savedRows[idx].Before[0], "ivanov@example.com") || strings.Contains(savedRows[idx].Before[0], "4510 123456") {
					t.Fatalf("Saved(%s) row %d leaked PII: %q", tc.name, idx, savedRows[idx].Before[0])
				}
			}

			// Disabled column ("Не обрабатывать") must override free-text mode
			disabledPrev, err := prev.GetSheetRowsWithOptions(context.Background(), tc.path, tc.sheetName, 43, 10, "salt-192", domain.PreviewOptions{
				DisabledCols: []int{1},
				FreeTextCols: []int{1},
			})
			if err != nil {
				t.Fatalf("Disabled preview(%s) failed: %v", tc.name, err)
			}
			if !strings.Contains(disabledPrev[0].After[0], "Иванов") {
				t.Fatalf("Disabled column(%s) should remain unmasked, got %q", tc.name, disabledPrev[0].After[0])
			}
		})
	}

	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := insp.Inspect(ctx, cases[1].path); err == nil {
			t.Fatalf("expected error on canceled context")
		}
	})
}
