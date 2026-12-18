package formats

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// Excel offers to repair a package whose parts state a ZIP version below 2.0 (deflate) or whose
// local header disagrees with the central directory.
func TestXLSXZipVersions(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	var buf bytes.Buffer
	z := newXLSXZip(&buf)
	err := z.writeSheet(sheetPath(f, "Sheet1"), 2, nil, func(add func(int, []string) error) error {
		return add(1, []string{"Иванов", "1"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := z.finish(f); err != nil {
		t.Fatal(err)
	}
	checkZipVersions(t, buf.Bytes())
}

func TestParallelDeflateZipVersions(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := createParallelDeflate(zw, "content.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("<office:document-content/>")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	checkZipVersions(t, buf.Bytes())
}

// checkZipVersions requires every entry to state version 2.0 or later, the same in its local
// header and in the central directory.
func checkZipVersions(t *testing.T, data []byte) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) == 0 {
		t.Fatal("empty archive")
	}
	// Version needed to extract, by entry, from the local headers.
	locals := map[string]uint16{}
	for i := 0; i+zipLocalHeaderSize <= len(data); i++ {
		if !bytes.HasPrefix(data[i:], []byte("PK\x03\x04")) {
			continue
		}
		n := int(binary.LittleEndian.Uint16(data[i+26:]))
		if end := i + zipLocalHeaderSize + n; end <= len(data) {
			locals[string(data[i+zipLocalHeaderSize:end])] = binary.LittleEndian.Uint16(data[i+4:])
		}
	}
	for _, e := range zr.File {
		local, ok := locals[e.Name]
		if !ok {
			t.Fatalf("%s: local header not found", e.Name)
		}
		if e.ReaderVersion < zipVersion20 || local != e.ReaderVersion {
			t.Errorf("%s: version needed %d in the local header and %d in the central directory, want both 20 or more", e.Name, local, e.ReaderVersion)
		}
		if e.CreatorVersion&0xff < zipVersion20 {
			t.Errorf("%s: version made by %d, want 20 or more", e.Name, e.CreatorVersion&0xff)
		}
	}
}

// Text that a spreadsheet reads as _xHHHH_ escapes must come back unchanged, also when two such
// sequences share an underscore: "_x0041_x0042_" contains "_x0041_" and "_x0042_".
var xlsxEscapeCases = []string{
	"_x0041_", "_x005F_x0041_", "_x0041_x0042_", "_x0041_x0042_x0043_", "a_x005F_x0041_b", "_x005F_",
	"__x0041__", "_x0041_ и _x0042_", "_x004_", "_xZZZZ_", "Иванов_x0020_Иван",
	strings.Repeat("_x0041_", xlsxMaxCellChars/7), // escaping makes it longer than Excel's cell limit
}

func TestXLSXStreamEscapesOverlappingSequences(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	path := filepath.Join(t.TempDir(), "o.xlsx")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := newXLSXZip(file)
	err = z.writeSheet(sheetPath(f, "Sheet1"), 1, nil, func(add func(int, []string) error) error {
		return add(1, xlsxEscapeCases)
	})
	if err == nil {
		err = z.finish(f)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	rows, err := got.GetRows("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], xlsxEscapeCases) {
		t.Fatalf("got  %q\nwant %q", rows, xlsxEscapeCases)
	}
}

var reXLSXEscapeStart = regexp.MustCompile(`^_x[0-9A-Fa-f]{4}_`)

// escapeEveryXLSXSequence is a slow reference: it escapes every position where _xHHHH_ starts.
func escapeEveryXLSXSequence(v string) string {
	var b strings.Builder
	for i := range len(v) {
		if reXLSXEscapeStart.MatchString(v[i:]) {
			b.WriteString("_x005F")
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

// The XLSX reader formats styled text through excelize, which must see the text escaped.
func TestXLSXReaderFormatsOverlappingEscapes(t *testing.T) {
	base := excelize.NewFile()
	defer base.Close()
	code := `0;-0;0;"<"@">"`
	style, err := base.NewStyle(&excelize.Style{CustomNumFmt: &code})
	if err != nil {
		t.Fatal(err)
	}
	var sheet strings.Builder
	sheet.WriteString(testSheetHead + `<sheetData><row r="1">`)
	for i, v := range xlsxEscapeCases {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		fmt.Fprintf(&sheet, `<c r="%s" t="inlineStr" s="%d"><is><t>%s</t></is></c>`, cell, style, escapeEveryXLSXSequence(v))
	}
	sheet.WriteString(`</row></sheetData></worksheet>`)
	rows := streamRows(t, xlsxWithSheet(t, base, sheet.String()))
	want := make([]string, len(xlsxEscapeCases))
	for i, v := range xlsxEscapeCases {
		want[i] = "<" + v + ">"
	}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("got  %q\nwant %q", rows, want)
	}
}

func TestEscapeXLSXText(t *testing.T) {
	for in, want := range map[string]string{
		"":                "",
		"plain":           "plain",
		"_x0041_":         "_x005F_x0041_",
		"_x0041_x0042_":   "_x005F_x0041_x005F_x0042_",
		"_x0041__x0042_":  "_x005F_x0041__x005F_x0042_",
		"_x004_ _xZZZZ_":  "_x004_ _xZZZZ_",
		"x_x0041_x0042_y": "x_x005F_x0041_x005F_x0042_y",
	} {
		if got := escapeXLSXText(in); got != want {
			t.Errorf("escapeXLSXText(%q) = %q, want %q", in, got, want)
		}
		if got := unescapeXLSXText(escapeXLSXText(in)); got != in {
			t.Errorf("round trip of %q gives %q", in, got)
		}
	}
}
