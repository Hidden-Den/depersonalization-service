package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
)

// buildODSRows returns an .ods with one sheet "Sheet1" holding rows as string cells.
func buildODSRows(t *testing.T, rows [][]string) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	mw, err := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = mw.Write([]byte("application/vnd.oasis.opendocument.spreadsheet"))
	var c bytes.Buffer
	c.WriteString(`<?xml version="1.0" encoding="UTF-8"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:spreadsheet><table:table table:name="Sheet1">`)
	for _, row := range rows {
		c.WriteString(`<table:table-row>`)
		for _, v := range row {
			if v == "" {
				c.WriteString(`<table:table-cell/>`)
				continue
			}
			fmt.Fprintf(&c, `<table:table-cell office:value-type="string"><text:p>%s</text:p></table:table-cell>`, v)
		}
		c.WriteString(`</table:table-row>`)
	}
	c.WriteString(`</table:table></office:spreadsheet></office:body></office:document-content>`)
	cw, err := zw.Create("content.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = cw.Write(c.Bytes())
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func lateODSRows(emptyRows, filledRows int) [][]string {
	rows := [][]string{{"Номер", "Поле1"}}
	for i := 1; i <= emptyRows+filledRows; i++ {
		v := ""
		if i > emptyRows {
			v = fmt.Sprintf("user%d@example.test", i)
		}
		rows = append(rows, []string{fmt.Sprint(i), v})
	}
	return rows
}

func processODS(t *testing.T, data []byte, options map[string]interface{}) string {
	t.Helper()
	var out bytes.Buffer
	if _, err := (&ODSHandler{Anon: anonymizer.New("salt")}).Process(context.Background(), bytes.NewReader(data), int64(len(data)), &out, options); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	content, err := readZipEntry(zr, "content.xml")
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// E-mails that start below row 200 are typed from the sample and replaced.
func TestODSProcess_ColumnFilledLate(t *testing.T) {
	content := processODS(t, buildODSRows(t, lateODSRows(300, 300)), nil)
	if strings.Contains(content, "@example.test") {
		t.Fatal("e-mails below row 200 left in the output")
	}
}

// A column empty past SheetSampleMaxRows stays untouched, and the save reports it.
func TestODSProcess_ReportsColumnPastSample(t *testing.T) {
	unchecked := &UncheckedColumns{}
	processODS(t, buildODSRows(t, lateODSRows(SheetSampleMaxRows, 100)), map[string]interface{}{"unchecked_columns": unchecked})
	got := unchecked.List()
	if len(got) != 1 || got[0].Sheet != "Sheet1" || got[0].Column != 2 || got[0].Categories[0] != "EMAIL" {
		t.Fatalf("unchecked = %+v", got)
	}
}

// A late mixed column is described by the PII found in it, not as free text.
func TestLateColumnCheck_MixedColumnCategories(t *testing.T) {
	sample := [][]string{{"Номер", "Поле"}}
	for i := 1; i < SheetSampleMaxRows; i++ {
		sample = append(sample, []string{fmt.Sprint(i), ""})
	}
	unchecked := &UncheckedColumns{}
	opts := map[string]interface{}{"unchecked_columns": unchecked}
	c := newLateColumnCheck("", sample[0], []ColumnType{ColUnknown, ColUnknown}, nil, sample, 1, opts)
	for i := range 60 {
		v := fmt.Sprintf("u%d@example.test", i)
		if i%2 == 1 {
			v = fmt.Sprintf("+7 900 111-%02d-%02d", i, i)
		}
		c.row([]string{"1", v})
	}
	c.report(opts)
	got := unchecked.List()
	if len(got) != 1 {
		t.Fatalf("unchecked = %+v", got)
	}
	for _, cat := range got[0].Categories {
		if cat == "FREE_TEXT" {
			t.Fatalf("categories = %v", got[0].Categories)
		}
	}
}
