package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/depmap"
)

// excelizeRows and streamRows read every row of the first sheet.
func excelizeRows(t *testing.T, data []byte) [][]string {
	t.Helper()
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	it, err := f.Rows(f.GetSheetList()[0])
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	var rows [][]string
	for it.Next() {
		row, err := it.Columns()
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row)
	}
	return rows
}

func streamRows(t *testing.T, data []byte) [][]string {
	t.Helper()
	x, err := openXLSXReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	it, err := x.Rows(x.GetSheetList()[0])
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	var rows [][]string
	for it.Next() {
		row, _ := it.Columns()
		rows = append(rows, row)
	}
	if err := it.Error(); err != nil {
		t.Fatal(err)
	}
	return rows
}

func requireSameRows(t *testing.T, data []byte) [][]string {
	t.Helper()
	want, got := excelizeRows(t, data), streamRows(t, data)
	if len(want) != len(got) {
		t.Fatalf("excelize reads %d rows, the stream %d", len(want), len(got))
	}
	for i := range want {
		if len(want[i]) == 0 && len(got[i]) == 0 {
			continue
		}
		if !reflect.DeepEqual(want[i], got[i]) {
			t.Fatalf("row %d:\nexcelize %q\nstream   %q", i+1, want[i], got[i])
		}
	}
	return got
}

// xlsxWithSheet returns a workbook whose first worksheet is replaced by raw XML.
func xlsxWithSheet(t *testing.T, base *excelize.File, sheetXML string) []byte {
	t.Helper()
	buf, err := base.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range zr.File {
		w, _ := zw.Create(f.Name)
		if f.Name == "xl/worksheets/sheet1.xml" {
			_, _ = io.WriteString(w, sheetXML)
			continue
		}
		rc, _ := f.Open()
		_, _ = io.Copy(w, rc)
		_ = rc.Close()
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

const testSheetHead = `<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><dimension ref="A1:D9"/>`

func TestXLSXReader_MatchesExcelizeFormatting(t *testing.T) {
	for _, date1904 := range []bool{false, true} {
		f := excelize.NewFile()
		if err := f.SetWorkbookProps(&excelize.WorkbookPropsOptions{Date1904: &date1904}); err != nil {
			t.Fatal(err)
		}
		formats := []string{"0.00", "# ##0", "dd.mm.yyyy", "dd.mm.yyyy hh:mm:ss", "[h]:mm:ss", "0%", "0.00E+00", "@", `"№ "0`, `0;-0;;"[" @ "]"`, "000000"}
		values := []any{0, 1, -7, 1234567, 45123.75, 0.1 + 0.2, 1e21, 1.5e-9, 12345678901234567, 3.14159265358979312,
			true, false, "текст", " пробелы ", "a<b>&\"c\"'d'", "_x0041_ _x005F_x0041_", "line\nbreak", "", time.Date(2025, 3, 8, 10, 30, 0, 0, time.UTC)}
		styles := []int{0}
		for i := range 50 {
			if id, err := f.NewStyle(&excelize.Style{NumFmt: i}); err == nil {
				styles = append(styles, id)
			}
		}
		for _, code := range formats {
			id, err := f.NewStyle(&excelize.Style{CustomNumFmt: &code})
			if err != nil {
				t.Fatal(err)
			}
			styles = append(styles, id)
		}
		for r, style := range styles {
			for c, v := range values {
				cell, _ := excelize.CoordinatesToCellName(c+1, r+1)
				_ = f.SetCellValue("Sheet1", cell, v)
				_ = f.SetCellStyle("Sheet1", cell, cell, style)
			}
		}
		buf, err := f.WriteToBuffer()
		if err != nil {
			t.Fatal(err)
		}
		requireSameRows(t, buf.Bytes())
	}
}

func TestXLSXReader_MatchesExcelizeOnUnusualXML(t *testing.T) {
	base := excelize.NewFile()
	_ = base.SetCellStr("Sheet1", "A1", "общая строка")
	cases := map[string]string{
		"gaps and missing numbers": `<sheetData><row><c><v>1</v></c><c><v>2</v></c></row><row r="4"><c r="C4"><v>3</v></c></row><row/><row r="9"/></sheetData>`,
		"types":                    `<sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="str"><f>A1</f><v>a&amp;b&#x41;&#10;</v></c><c r="C1" t="b"><v>1</v></c><c r="D1" t="e"><v>#N/A</v></c><c r="E1"><f>1</f></c><c r="F1"/><c r="G1" t="s"><v>99</v></c><c r="H1"><v>7</v></c></row></sheetData>`,
		"rich inline text":         `<sheetData><row r="1"><c r="A1" t="inlineStr"><is><r><t>один </t></r><r><rPr><b/></rPr><t xml:space="preserve"> два</t></r><rPh sb="0" eb="1"><t>нет</t></rPh></is></c></row></sheetData>`,
		"comment and CDATA":        `<sheetData><!-- </row></sheetData> --><row r="1"><c r="A1" t="str"><v><![CDATA[</row></sheetData><b>]]></v></c></row></sheetData>`,
		"quotes and spaces":        "<sheetData>\n <row r = '1' spans='1:2' >\n  <c t='str' r='B1' ><v>x &gt; y</v></c>\n </row>\n</sheetData>",
		"line ends":                "<sheetData><row r=\"1\"><c r=\"A1\" t=\"str\"><v>a\r\nb\rc</v></c></row></sheetData>",
		"no rows":                  `<sheetData/>`,
		"ISO date":                 `<sheetData><row r="1"><c r="A1" t="d"><v>2025-03-08T10:30:00Z</v></c></row></sheetData>`,
	}
	for name, sheet := range cases {
		t.Run(name, func(t *testing.T) {
			requireSameRows(t, xlsxWithSheet(t, base, testSheetHead+sheet+`</worksheet>`))
		})
	}
	t.Run("prefixed names", func(t *testing.T) {
		data := xlsxWithSheet(t, base, `<x:worksheet xmlns:x="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><x:sheetData><x:row r="1"><x:c r="A1"><x:v>5</x:v></x:c></x:row><x:row r="2"><x:c r="A2"><x:v>6</x:v></x:c></x:row></x:sheetData></x:worksheet>`)
		if got := requireSameRows(t, data); len(got) != 2 {
			t.Fatalf("rows = %v", got)
		}
	})
}

func TestXLSXReader_ManyChunks(t *testing.T) {
	var b strings.Builder
	b.WriteString(testSheetHead + `<sheetData>`)
	const rows = 30000
	for i := 1; i <= rows; i++ {
		fmt.Fprintf(&b, `<row r="%d"><c r="A%d"><v>%d</v></c><c r="C%d" t="inlineStr"><is><t>строка номер %d с текстом</t></is></c></row>`, i, i, i, i, i)
	}
	b.WriteString(`</sheetData><mergeCells count="1"><mergeCell ref="A1:B1"/></mergeCells></worksheet>`)
	data := xlsxWithSheet(t, excelize.NewFile(), b.String())
	if got := requireSameRows(t, data); len(got) != rows {
		t.Fatalf("read %d rows", len(got))
	}

	x, err := openXLSXReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if refs, err := x.MergeRefs("Sheet1"); err != nil || !reflect.DeepEqual(refs, []string{"A1:B1"}) {
		t.Fatalf("merges = %v, %v", refs, err)
	}
	if dim, err := x.GetSheetDimension("Sheet1"); err != nil || dim != "A1:D9" {
		t.Fatalf("dimension = %q, %v", dim, err)
	}
	// Stopping early must not hang or leak.
	it, _ := x.Rows("Sheet1")
	for range 3 {
		it.Next()
	}
	if err := it.Close(); err != nil || it.Next() {
		t.Fatal("iterator still runs after Close", err)
	}
	// Columns that are not needed are left empty.
	s, _ := x.sheet("Sheet1")
	for row := range s.RowsPrepared(func(col int) bool { return col == 2 }, nil) {
		if len(row) != 3 || row[0] != "" || row[2] == "" {
			t.Fatalf("row = %q", row)
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestXLSXReader_ReportsCorruption(t *testing.T) {
	for name, sheet := range map[string]string{
		"cut off":       `<sheetData><row r="1"><c r="A1"><v>1</v></c></row>`,
		"bad reference": `<sheetData><row r="1"><c r="1A"><v>1</v></c></row></sheetData></worksheet>`,
		"bad markup":    `<sheetData><row r="1"><c r="A1"><v>1</sheetData></worksheet>`,
		"too many rows": `<sheetData><row r="1048577"/></sheetData></worksheet>`,
	} {
		t.Run(name, func(t *testing.T) {
			x, err := openXLSXReader(bytes.NewReader(xlsxWithSheet(t, excelize.NewFile(), testSheetHead+sheet)))
			if err != nil {
				t.Fatal(err)
			}
			it, _ := x.Rows("Sheet1")
			defer it.Close()
			for it.Next() {
			}
			if it.Error() == nil {
				t.Fatal("no error")
			}
		})
	}
	if _, err := openXLSXReader(strings.NewReader("not a zip")); !errors.Is(err, excelize.ErrWorkbookFileFormat) {
		t.Fatalf("err = %v", err)
	}
	if _, err := OpenXLSX(filepath.Join(t.TempDir(), "none.xlsx")); err == nil {
		t.Fatal("no error for a missing file")
	}
}

func TestMergeCellsXML(t *testing.T) {
	got := mergeCellsXML([]string{"B2:A1", "C1", "D4:D4", "bad:ref", "E1:F2"})
	want := `<mergeCells count="2"><mergeCell ref="A1:B2"/><mergeCell ref="E1:F2"/></mergeCells>`
	if got != want {
		t.Fatalf("got %s", got)
	}
	if got := mergeCellsXML(nil); got != "" {
		t.Fatalf("got %s", got)
	}
}

func TestXLSXReader_ISODateIn1904Workbook(t *testing.T) {
	f := excelize.NewFile()
	yes := true
	if err := f.SetWorkbookProps(&excelize.WorkbookPropsOptions{Date1904: &yes}); err != nil {
		t.Fatal(err)
	}
	code := "dd.mm.yyyy"
	style, err := f.NewStyle(&excelize.Style{CustomNumFmt: &code})
	if err != nil {
		t.Fatal(err)
	}
	sheet := fmt.Sprintf(`<sheetData><row r="1"><c r="A1" s="%d" t="d"><v>2025-03-08T00:00:00Z</v></c></row></sheetData></worksheet>`, style)
	if got := streamRows(t, xlsxWithSheet(t, f, testSheetHead+sheet)); len(got) != 1 || got[0][0] != "08.03.2025" {
		t.Fatalf("rows = %q", got)
	}
}

func TestRestoreExcel_FailureKeepsExistingFile(t *testing.T) {
	// The second row is cut off: reading fails after the output file has been started.
	data := xlsxWithSheet(t, excelize.NewFile(), testSheetHead+`<sheetData><row r="1"><c r="A1"><v>1</v></c></row><row r="2">`)
	dir := t.TempDir()
	path := filepath.Join(dir, "in_place.xlsx")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreExcel(context.Background(), path, path, depmap.New("x"), nil); err == nil {
		t.Fatal("expected an error")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("the file was changed: %v", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("temporary files are left: %v", left)
	}
}
