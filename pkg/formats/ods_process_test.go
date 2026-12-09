package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
)

// buildODSFixture builds an ODS with two sheets, a free-text comment column and
// date cells, large enough for the tokenizer window to slide many times.
func buildODSFixture(t *testing.T, rows int) []byte {
	t.Helper()
	var c strings.Builder
	c.WriteString(`<?xml version="1.0" encoding="UTF-8"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:spreadsheet>`)
	surnames := []string{"Иванов", "Петров", "Сидоров", "Кузнецов"}
	for sheet, name := range []string{"Лист1", "Лист2"} {
		fmt.Fprintf(&c, `<table:table table:name="%s"><table:table-column table:number-columns-repeated="4"/>`, name)
		c.WriteString(`<table:table-row><table:table-cell office:value-type="string"><text:p>ФИО</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>Телефон</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>Дата рождения</text:p></table:table-cell><table:table-cell office:value-type="string"><text:p>Комментарий</text:p></table:table-cell></table:table-row>`)
		for i := 0; i < rows; i++ {
			s := surnames[(i+sheet)%len(surnames)]
			fmt.Fprintf(&c, `<table:table-row><table:table-cell office:value-type="string"><text:p>%s Иван Петрович</text:p></table:table-cell>`, s)
			fmt.Fprintf(&c, `<table:table-cell office:value-type="string"><text:p>+7 916 %03d-%02d-%02d</text:p></table:table-cell>`, i%1000, i%100, (i/3)%100)
			fmt.Fprintf(&c, `<table:table-cell office:value-type="date" office:date-value="1985-%02d-%02d"><text:p>%02d.%02d.1985</text:p></table:table-cell>`, 1+i%12, 1+i%28, 1+i%28, 1+i%12)
			fmt.Fprintf(&c, `<table:table-cell office:value-type="string"><text:p>Звонил %sу &amp; просил перезвонить, заявка %d</text:p></table:table-cell></table:table-row>`, s, i)
		}
		c.WriteString(`</table:table>`)
	}
	c.WriteString(`</office:spreadsheet></office:body></office:document-content>`)

	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	mw, _ := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	_, _ = mw.Write([]byte("application/vnd.oasis.opendocument.spreadsheet"))
	cw, _ := zw.Create("content.xml")
	_, _ = cw.Write([]byte(c.String()))
	sw, _ := zw.Create("styles.xml")
	_, _ = sw.Write([]byte(`<office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"/>`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func withODSReadChunk(n int, fn func()) {
	prev := odsTokReadChunk
	odsTokReadChunk = n
	defer func() { odsTokReadChunk = prev }()
	fn()
}

func odsContentOf(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := readZipEntry(zr, "content.xml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestODSStreamProcess_WindowSlides checks that anonymizing and restoring an ODS
// gives the same bytes whether content.xml is read in tiny or large chunks, and
// that the restore round trip gives the original content back.
func TestODSStreamProcess_WindowSlides(t *testing.T) {
	src := buildODSFixture(t, 1500)
	opts := func(dm *depmap.DepMap) map[string]interface{} {
		return map[string]interface{}{
			"salt":   "ods-stream",
			"depmap": dm,
			"column_modes_by_sheet": map[string]map[int]string{
				"Лист1": {4: "free_text"},
				"Лист2": {4: "free_text"},
			},
		}
	}
	run := func(chunk int) (anon, restored []byte) {
		withODSReadChunk(chunk, func() {
			dm := depmap.New("t.ods")
			var out bytes.Buffer
			if _, err := NewODSHandler(anonymizer.New("ods-stream")).Process(context.Background(), bytes.NewReader(src), int64(len(src)), &out, opts(dm)); err != nil {
				t.Fatalf("Process(chunk=%d): %v", chunk, err)
			}
			anon = out.Bytes()
			var rest bytes.Buffer
			if _, err := RestoreODS(context.Background(), bytes.NewReader(anon), int64(len(anon)), &rest, dm); err != nil {
				t.Fatalf("RestoreODS(chunk=%d): %v", chunk, err)
			}
			restored = rest.Bytes()
		})
		return anon, restored
	}
	bigAnon, bigRest := run(256 << 10)
	smallAnon, smallRest := run(97)

	if a, b := odsContentOf(t, bigAnon), odsContentOf(t, smallAnon); a != b {
		t.Fatal("anonymized content.xml depends on the read chunk size")
	}
	if a, b := odsContentOf(t, bigRest), odsContentOf(t, smallRest); a != b {
		t.Fatal("restored content.xml depends on the read chunk size")
	}
	anon := odsContentOf(t, bigAnon)
	for _, leak := range []string{"Иванов Иван Петрович", "+7 916 001-01-00", "Звонил Петрову"} {
		if strings.Contains(anon, leak) {
			t.Fatalf("PII %q left in anonymized content", leak)
		}
	}
	if !strings.Contains(anon, "[ФИО_") || !strings.Contains(anon, "[Тел_") {
		t.Fatal("expected tokens in anonymized content")
	}
	if !strings.Contains(anon, "просил перезвонить") {
		t.Fatal("free-text column lost its non-PII text")
	}
	if got, want := odsContentOf(t, bigRest), odsContentOf(t, src); got != want {
		t.Fatal("restore round trip did not give the original content.xml back")
	}
}

func TestODSStreamProcessToXLSX_WindowSlides(t *testing.T) {
	src := buildODSFixture(t, 800)
	run := func(chunk int) []byte {
		var out bytes.Buffer
		withODSReadChunk(chunk, func() {
			opts := map[string]interface{}{"salt": "ods-xlsx"}
			if _, err := NewODSHandler(anonymizer.New("ods-xlsx")).ProcessToXLSX(context.Background(), bytes.NewReader(src), int64(len(src)), &out, opts); err != nil {
				t.Fatalf("ProcessToXLSX(chunk=%d): %v", chunk, err)
			}
		})
		return out.Bytes()
	}
	rowsOf := func(data []byte) string {
		f, err := excelize.OpenReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var sb strings.Builder
		for _, name := range f.GetSheetList() {
			rows, err := f.GetRows(name)
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&sb, "## %s\n", name)
			for _, r := range rows {
				sb.WriteString(strings.Join(r, "\t"))
				sb.WriteByte('\n')
			}
		}
		return sb.String()
	}
	big, small := rowsOf(run(256<<10)), rowsOf(run(61))
	if big != small {
		t.Fatal("xlsx output depends on the read chunk size")
	}
	if !strings.Contains(big, "## Лист2") || strings.Contains(big, "Иванов Иван Петрович") {
		t.Fatalf("unexpected xlsx output:\n%.300s", big)
	}
}

// errAfterReader returns err once the data is used up, as a truncated deflate stream does.
type errAfterReader struct {
	r   io.Reader
	err error
}

func (e errAfterReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err == io.EOF {
		return n, e.err
	}
	return n, err
}

// A content.xml that breaks off must fail, not yield a cut-off document.
func TestODSScan_TruncatedContentFails(t *testing.T) {
	src := buildODSFixture(t, 50)
	zr, err := zip.NewReader(bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatal(err)
	}
	content, err := readZipEntry(zr, "content.xml")
	if err != nil {
		t.Fatal(err)
	}
	cut := content[:len(content)*2/3]
	for name, r := range map[string]io.Reader{
		"clean EOF":        bytes.NewReader(cut),
		"unexpected EOF":   errAfterReader{bytes.NewReader(cut), io.ErrUnexpectedEOF},
		"async, early EOF": newAsyncReader(io.NopCloser(errAfterReader{bytes.NewReader(cut), io.ErrUnexpectedEOF})),
	} {
		if err := scanODSTokens(newODSTokenizer(r), false, false, odsScanVisitor{}); err == nil {
			t.Errorf("%s: truncated content.xml scanned without an error", name)
		}
	}
	if err := scanODSTokens(newODSTokenizer(bytes.NewReader(content)), false, false, odsScanVisitor{}); err != nil {
		t.Fatalf("complete content.xml: %v", err)
	}
}

// A sheet left out with the "sheet" option is copied unchanged, row by row.
func TestODSStreamProcess_SkippedSheetUnchanged(t *testing.T) {
	src := buildODSFixture(t, 300)
	var out bytes.Buffer
	withODSReadChunk(97, func() {
		_, err := NewODSHandler(anonymizer.New("s")).Process(context.Background(), bytes.NewReader(src), int64(len(src)), &out,
			map[string]interface{}{"salt": "s", "sheet": "Лист2"})
		if err != nil {
			t.Fatal(err)
		}
	})
	sheet1 := func(content string) string {
		i := strings.Index(content, `<table:table table:name="Лист1"`)
		j := strings.Index(content, `<table:table table:name="Лист2"`)
		return content[i:j]
	}
	orig, got := odsContentOf(t, src), odsContentOf(t, out.Bytes())
	if sheet1(orig) != sheet1(got) {
		t.Fatal("the skipped sheet was changed")
	}
	if orig == got {
		t.Fatal("the target sheet was not anonymized")
	}
}
