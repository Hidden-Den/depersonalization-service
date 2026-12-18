package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/TsubasaBE/go-xlsb"
	"github.com/xuri/excelize/v2"

	"dep_service/pkg/depmap"
)

// writeXLSBParts assembles a one-sheet workbook from raw sheet records.
func writeXLSBParts(t *testing.T, sheet, sst, styles []byte) string {
	t.Helper()
	var wb bytes.Buffer
	rec := append(biff12Le32(0), biff12Le32(1)...)
	rec = append(rec, biff12EncStr("rId1")...)
	rec = append(rec, biff12EncStr("Лист")...)
	biff12WriteRec(&wb, 0x019C, rec)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string][]byte{
		"xl/_rels/workbook.bin.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Target="worksheets/sheet1.bin"/></Relationships>`),
		"xl/workbook.bin":            wb.Bytes(),
		"xl/worksheets/sheet1.bin":   sheet,
		"xl/sharedStrings.bin":       sst,
		"xl/styles.bin":              styles,
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return writeTempXLSB(t, buf.Bytes())
}

func xlsbTestSheet(rows int) []byte {
	var ws bytes.Buffer
	dim := append(biff12Le32(0), biff12Le32(uint32(rows+10))...)
	dim = append(dim, biff12Le32(0)...)
	dim = append(dim, biff12Le32(5)...)
	biff12WriteRec(&ws, 0x0194, dim)
	biff12WriteRec(&ws, 0x0191, nil)
	cell := func(id, col, style int, value []byte) {
		p := append(biff12Le32(uint32(col)), biff12Le32(uint32(style))...)
		biff12WriteRec(&ws, id, append(p, value...))
	}
	f64 := func(f float64) []byte { return binary.LittleEndian.AppendUint64(nil, math.Float64bits(f)) }
	for r := 0; r < rows; r++ {
		num := r
		if r > 5 {
			num = r + 3 // a gap of empty rows
		}
		biff12WriteRec(&ws, 0x0000, biff12Le32(uint32(num)))
		cell(0x0007, 0, 0, biff12Le32(uint32(r%3))) // shared string
		if r%10 == 0 {
			biff12WriteRec(&ws, 0x0000, biff12Le32(uint32(num))) // repeated row record
		}
		cell(0x0002, 1, 1, biff12Le32(uint32(int32(-r)<<2|2)))         // packed integer
		cell(0x0002, 2, 0, biff12Le32(uint32(r)<<2|3))                 // packed, divided by 100
		cell(0x0005, 3, 1, f64(45000.5+float64(r)))                    // date
		cell(0x0008, 4, 2, biff12EncStr(fmt.Sprintf("формула %d", r))) // formula text
		switch r % 5 {
		case 0:
			cell(0x0004, 5, 0, []byte{1})
		case 1:
			cell(0x0003, 5, 0, []byte{0x2A})
		case 2:
			cell(0x0001, 5, 0, nil)
		case 3:
			cell(0x0007, 7, 0, biff12Le32(999)) // outside the dimension, unknown string
		case 4:
			cell(0x0009, 5, 99, f64(1.25)) // unknown style
		}
	}
	biff12WriteRec(&ws, 0x0192, nil)
	return ws.Bytes()
}

func xlsbTestStrings(values ...string) []byte {
	var sst bytes.Buffer
	for _, s := range values {
		biff12WriteRec(&sst, 0x0013, append([]byte{0}, biff12EncStr(s)...))
	}
	return sst.Bytes()
}

func xlsbTestStyles() []byte {
	var st bytes.Buffer
	format := func(id uint16, s string) {
		biff12WriteRec(&st, 0x002C, append(binary.LittleEndian.AppendUint16(nil, id), biff12EncStr(s)...))
	}
	xf := func(id uint16) {
		biff12WriteRec(&st, 0x002F, binary.LittleEndian.AppendUint16([]byte{0, 0}, id))
	}
	format(164, "dd.mm.yyyy hh:mm")
	format(165, `0;-0;0;"<"@">"`)
	biff12WriteRec(&st, 0x04E9, nil)
	xf(0)
	xf(164)
	xf(165)
	biff12WriteRec(&st, 0x04EA, nil)
	return st.Bytes()
}

// The streaming reader must see exactly what go-xlsb sees.
func TestXLSBStreamMatchesLibrary(t *testing.T) {
	for _, rows := range []int{0, 1, 40, 20000} {
		path := writeXLSBParts(t, xlsbTestSheet(rows), xlsbTestStrings("один", "два & <три>", ""), xlsbTestStyles())

		ref, err := xlsb.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer ref.Close()
		refSheet, err := ref.SheetByName("Лист")
		if err != nil {
			t.Fatal(err)
		}
		var want [][]string
		for row := range refSheet.Rows(false) {
			cols := make([]string, len(row))
			for i, c := range row {
				cols[i] = refSheet.FormatCell(c)
			}
			want = append(want, cols)
		}

		wb, err := openXLSB(path)
		if err != nil {
			t.Fatal(err)
		}
		defer wb.Close()
		sheet, err := wb.SheetByName("лист")
		if err != nil {
			t.Fatal(err)
		}
		var got [][]string
		for row := range sheet.Rows {
			got = append(got, row)
		}
		if sheet.Err() != nil {
			t.Fatal(sheet.Err())
		}
		if len(got) != len(want) {
			t.Fatalf("rows=%d: got %d, want %d", rows, len(got), len(want))
		}
		for i := range want {
			if !reflect.DeepEqual(got[i], want[i]) {
				t.Fatalf("row %d:\n got %q\nwant %q", i, got[i], want[i])
			}
		}
		if n := sheet.CountRows(); n != len(want) || sheet.Err() != nil {
			t.Errorf("CountRows() = %d, %v; want %d", n, sheet.Err(), len(want))
		}
		if rows > 40 {
			head, err := sheet.sample(40)
			if err != nil || !reflect.DeepEqual(head, want[:40]) {
				t.Errorf("sample: %v", err)
			}
		}
	}
}

func TestXLSBStreamReportsCorruption(t *testing.T) {
	full := xlsbTestSheet(5000)
	for name, data := range map[string][]byte{
		"truncated":     full[:len(full)/2],
		"no end record": full[:len(full)-3],
		"huge record":   append(append([]byte{}, full[:len(full)-3]...), 0x07, 0xFF, 0xFF, 0xFF, 0x7F),
	} {
		wb, err := openXLSB(writeXLSBParts(t, data, xlsbTestStrings("a", "b", "c"), xlsbTestStyles()))
		if err != nil {
			t.Fatal(err)
		}
		sheet, err := wb.SheetByName("Лист")
		if err != nil {
			t.Fatal(err)
		}
		for range sheet.Rows {
		}
		if sheet.Err() == nil {
			t.Errorf("%s: no error from Rows", name)
		}
		if sheet.CountRows(); sheet.Err() == nil {
			t.Errorf("%s: no error from CountRows", name)
		}
		_ = wb.Close()
	}
}

func TestXLSXStreamRoundTrip(t *testing.T) {
	special := []string{
		"обычный", "", " пробелы ", "a<b>&\"'c", "строка\nвторая\tтаб", "_x0041_ и _x005F_", "эмодзи 😀",
		"плохой \x01 \xff", strings.Repeat("я", 40000),
	}
	const rows = 5000
	path := filepath.Join(t.TempDir(), "o.xlsx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	f := excelize.NewFile()
	if err := f.SetSheetName("Sheet1", "Первый"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.NewSheet("Второй"); err != nil {
		t.Fatal(err)
	}
	z := newXLSXZip(file)
	for _, name := range []string{"Первый", "Второй"} {
		err := z.writeSheet(sheetPath(f, name), 3, nil, func(add func(int, []string) error) error {
			if err := add(1, special); err != nil {
				return err
			}
			for r := 3; r <= rows; r++ { // row 2 is absent
				cells := make([]string, 30)
				cells[0], cells[29] = name, fmt.Sprint(r)
				if err := add(r, cells); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.finish(f); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	// The archive must be valid, checksums included.
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]int{}
	for _, e := range zr.File {
		names[e.Name]++
		rc, err := e.Open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, rc); err != nil {
			t.Errorf("%s: %v", e.Name, err)
		}
		_ = rc.Close()
	}
	_ = zr.Close()
	for n, c := range names {
		if c != 1 {
			t.Errorf("%s occurs %d times", n, c)
		}
	}

	got, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	for _, name := range []string{"Первый", "Второй"} {
		all, err := got.GetRows(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != rows || len(all[1]) != 0 {
			t.Fatalf("%s: %d rows, row 2 = %q", name, len(all), all[1])
		}
		want := append([]string{}, special...)
		want[7] = "плохой \ufffd \ufffd"
		want[8] = strings.Repeat("я", 32767)
		if !reflect.DeepEqual(all[0], want) {
			t.Errorf("%s: special cells differ:\n got %.200q\nwant %.200q", name, all[0], want)
		}
		if last := all[rows-1]; len(last) != 30 || last[0] != name || last[29] != fmt.Sprint(rows) {
			t.Errorf("%s: last row %q", name, last)
		}
	}
}

type failingWriter struct{ left int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.left -= len(p); w.left < 0 {
		return 0, fmt.Errorf("disk full")
	}
	return len(p), nil
}

func TestXLSXStreamWriteError(t *testing.T) {
	f := excelize.NewFile()
	err := newXLSXZip(&failingWriter{left: 10000}).writeSheet(sheetPath(f, "Sheet1"), 2, nil, func(add func(int, []string) error) error {
		for r := 1; r < 200000; r++ {
			if err := add(r, []string{fmt.Sprintf("%x", r*2654435761), "b"}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("err = %v", err)
	}
}

func TestXLSXZip64LocalHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "o.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := newXLSXZip(file)
	if _, err := z.Create("first.xml"); err != nil {
		t.Fatal(err)
	}
	w, err := z.Create("big.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "data")
	z.entries[1].size = 5 << 30 // as if 5 GiB had been written
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	data, _ := os.ReadFile(path)
	at := bytes.Index(data, []byte("big.xml")) - zipLocalHeaderSize
	if !bytes.HasPrefix(data[at:], []byte("PK\x03\x04")) || data[at+4] != zipVersion45 {
		t.Errorf("local header not patched: % x", data[at:at+6])
	}
	if data[4] == zipVersion45 {
		t.Error("small entry patched")
	}
}

func TestRestoreExcelKeepsFileOfUnsupportedType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("важное"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreExcel(context.Background(), path, path, depmap.New("x"), nil); err == nil {
		t.Error("expected an error")
	}
	if got, _ := os.ReadFile(path); string(got) != "важное" {
		t.Errorf("file was changed: %q", got)
	}
}

func TestXLSBSampleLimit(t *testing.T) {
	path := writeXLSBParts(t, xlsbTestSheet(40), xlsbTestStrings("один", "два", ""), xlsbTestStyles())
	for _, limit := range []int{-1, 0, 3} {
		_, rows, err := (&XLSBHandler{}).SampleSheet(path, "", limit)
		if err != nil || len(rows) != max(limit, 0) {
			t.Errorf("limit %d: %d rows, %v", limit, len(rows), err)
		}
	}
}

// Long texts end a block long before the cell limit and must still form one valid worksheet.
func TestXLSXStreamLongTexts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "o.xlsx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	f, z := excelize.NewFile(), newXLSXZip(file)
	long := strings.Repeat("a", 32000)
	err = z.writeSheet(sheetPath(f, "Sheet1"), 2, nil, func(add func(int, []string) error) error {
		for r := 1; r <= 300; r++ {
			if err := add(r, []string{long, fmt.Sprint(r)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := z.finish(f); err != nil {
		t.Fatal(err)
	}
	got, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	rows, err := got.GetRows("Sheet1")
	if err != nil || len(rows) != 300 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for i, row := range rows {
		if len(row) != 2 || row[0] != long || row[1] != fmt.Sprint(i+1) {
			t.Fatalf("row %d differs", i+1)
		}
	}
}

// xlsbSheetRows writes one sheet row of raw cell records and reads it back with the stream reader.
func xlsbSheetRows(t *testing.T, cells func(cell func(id, col int, style uint32, value []byte))) [][]string {
	t.Helper()
	var ws bytes.Buffer
	dim := append(biff12Le32(0), biff12Le32(0)...)
	dim = append(dim, biff12Le32(0)...)
	dim = append(dim, biff12Le32(3)...)
	biff12WriteRec(&ws, 0x0194, dim)
	biff12WriteRec(&ws, 0x0191, nil)
	biff12WriteRec(&ws, 0x0000, biff12Le32(0))
	cells(func(id, col int, style uint32, value []byte) {
		p := append(biff12Le32(uint32(col)), biff12Le32(style)...)
		biff12WriteRec(&ws, id, append(p, value...))
	})
	biff12WriteRec(&ws, 0x0192, nil)
	wb, err := openXLSB(writeXLSBParts(t, ws.Bytes(), xlsbTestStrings("общая"), xlsbTestStyles()))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()
	sheet, err := wb.SheetByName("Лист")
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	for row := range sheet.Rows {
		rows = append(rows, row)
	}
	if err := sheet.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}

// MS-XLSB 2.5.9 Cell: iStyleRef is bits 0-23, fPhShow is bit 24 and bits 25-31 are reserved.
func TestXLSBStyleIgnoresPhoneticFlag(t *testing.T) {
	date := binary.LittleEndian.AppendUint64(nil, math.Float64bits(45000.5))
	rows := xlsbSheetRows(t, func(cell func(int, int, uint32, []byte)) {
		cell(0x0005, 0, 1, date)                // date style
		cell(0x0005, 1, 1|1<<24, date)          // the same with fPhShow set
		cell(0x0005, 2, 1|0xFE<<24, date)       // reserved bits set
		cell(0x0007, 3, 2|1<<24, biff12Le32(0)) // shared string, text section of style 2
	})
	want := []string{"15.03.2023 12:00", "15.03.2023 12:00", "15.03.2023 12:00", "<общая>"}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("got  %q\nwant %q", rows, want)
	}
}

// MS-XLSB 2.4.317 BrtCellSt (0x0006): a cell with an inline XLWideString value.
func TestXLSBInlineStringCell(t *testing.T) {
	rows := xlsbSheetRows(t, func(cell func(int, int, uint32, []byte)) {
		cell(0x0006, 0, 0, biff12EncStr("Иванов Иван Иванович"))
		cell(0x0006, 1, 2, biff12EncStr("ivanov@example.com"))
		cell(0x0006, 2, 0, biff12EncStr(""))
		cell(0x0006, 3, 0, []byte{9, 0, 0, 0, 'a', 0}) // length beyond the record
	})
	want := []string{"Иванов Иван Иванович", "<ivanov@example.com>", "", "#VALUE!"}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("got  %q\nwant %q", rows, want)
	}
}

// MS-XLSB 2.4.316 BrtCellRString (0x003E): Cell + RichStr, whose XLWideString follows one flag byte;
// formatting runs and phonetic data come after the string.
func TestXLSBRichStringCell(t *testing.T) {
	rich := func(flags byte, s string, tail ...byte) []byte {
		return append(append([]byte{flags}, biff12EncStr(s)...), tail...)
	}
	rows := xlsbSheetRows(t, func(cell func(int, int, uint32, []byte)) {
		cell(0x003E, 0, 0, rich(0, "Петров Пётр"))
		cell(0x003E, 1, 2, rich(1, "petrov@example.com", 1, 0, 0, 0, 2, 0, 1, 0)) // one formatting run
		cell(0x003E, 2, 0, rich(2, "Сидоров", 0, 0, 0, 0))                        // phonetic data
		cell(0x003E, 3, 0, []byte{0})                                             // string missing
	})
	want := []string{"Петров Пётр", "<petrov@example.com>", "Сидоров", "#VALUE!"}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("got  %q\nwant %q", rows, want)
	}
}

// MS-XLSB 2.4.727 BrtSSTItem holds a RichStr: the string follows the flag byte, and formatting
// runs (fRichStr) or phonetic data (fExtStr) come after it.
func TestXLSBRichSharedStrings(t *testing.T) {
	var sst bytes.Buffer
	item := func(flags byte, s string, tail ...byte) {
		biff12WriteRec(&sst, 0x0013, append(append([]byte{flags}, biff12EncStr(s)...), tail...))
	}
	item(0, "простая")
	item(1, "Иванов Иван", 1, 0, 0, 0, 0, 0, 1, 0)
	item(2, "Сато", 0, 0, 0, 0, 0, 0, 0, 0)
	item(3, "Ким Юна", 1, 0, 0, 0, 3, 0, 1, 0, 0, 0, 0, 0)

	var ws bytes.Buffer
	dim := append(biff12Le32(0), biff12Le32(0)...)
	dim = append(dim, biff12Le32(0)...)
	dim = append(dim, biff12Le32(4)...)
	biff12WriteRec(&ws, 0x0194, dim)
	biff12WriteRec(&ws, 0x0191, nil)
	biff12WriteRec(&ws, 0x0000, biff12Le32(0))
	for i := range 5 {
		p := append(biff12Le32(uint32(i)), biff12Le32(0)...)
		biff12WriteRec(&ws, 0x0007, append(p, biff12Le32(uint32(i))...))
	}
	biff12WriteRec(&ws, 0x0192, nil)

	wb, err := openXLSB(writeXLSBParts(t, ws.Bytes(), sst.Bytes(), xlsbTestStyles()))
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()
	sheet, err := wb.SheetByName("Лист")
	if err != nil {
		t.Fatal(err)
	}
	var rows [][]string
	for row := range sheet.Rows {
		rows = append(rows, row)
	}
	want := []string{"простая", "Иванов Иван", "Сато", "Ким Юна", "<4>"}
	if sheet.Err() != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("got  %q, %v\nwant %q", rows, sheet.Err(), want)
	}
}
