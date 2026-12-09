package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/anonymizer"
)

const odfTestMetaXML = `<?xml version="1.0" encoding="UTF-8"?>
<office:document-meta xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:meta="urn:oasis:names:tc:opendocument:xmlns:meta:1.0"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:xlink="http://www.w3.org/1999/xlink">
 <office:meta>
  <meta:generator>LibreOffice/7.6</meta:generator>
  <meta:initial-creator>Сидоров Алексей</meta:initial-creator>
  <dc:creator>Кузнецова Мария</dc:creator>
  <dc:title>Договор с Ивановым</dc:title>
  <dc:subject>Иванов Иван Иванович</dc:subject>
  <dc:description>Паспорт 4510 123890</dc:description>
  <meta:keyword>Иванов</meta:keyword>
  <meta:printed-by>Сидоров Алексей</meta:printed-by>
  <meta:template xlink:type="simple" xlink:actuate="onRequest" xlink:title="Шаблон Сидорова" xlink:href="file:///home/sidorov/templates/dogovor.ott"/>
  <meta:user-defined meta:name="Клиент">Иванов Иван Иванович</meta:user-defined>
  <dc:date>2026-01-01T00:00:00</dc:date>
 </office:meta>
</office:document-meta>`

const odfTestManifestXML = `<?xml version="1.0" encoding="UTF-8"?>
<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.3">
 <manifest:file-entry manifest:full-path="/" manifest:media-type="%s"/>
 <manifest:file-entry manifest:full-path="Thumbnails/thumbnail.png" manifest:media-type="image/png"/>
 <manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/>
 <manifest:file-entry manifest:full-path="meta.xml" manifest:media-type="text/xml"/>
 <manifest:file-entry manifest:full-path="META-INF/manifest.xml" manifest:media-type="text/xml"/>
</manifest:manifest>`

// buildODFArchive packs an ODF document with meta.xml, a thumbnail and a manifest.
func buildODFArchive(t *testing.T, mimetype, contentXML string) []byte {
	t.Helper()
	return buildODFArchiveWith(t, mimetype, contentXML, nil)
}

// buildODFArchiveWith is buildODFArchive with extra entries (name to content).
func buildODFArchiveWith(t *testing.T, mimetype, contentXML string, extra map[string]string) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	write := func(name string, method uint16, data string) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("mimetype", zip.Store, mimetype)
	write("content.xml", zip.Deflate, contentXML)
	write("meta.xml", zip.Deflate, odfTestMetaXML)
	write("Thumbnails/thumbnail.png", zip.Store, "PNG-WITH-Иванов Иван Иванович")
	write("META-INF/manifest.xml", zip.Deflate, strings.Replace(odfTestManifestXML, "%s", mimetype, 1))
	for name, data := range extra {
		write(name, zip.Deflate, data)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// odfEntries returns every entry of an archive, decompressed.
func odfEntries(t *testing.T, data []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	out := make(map[string]string, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		out[f.Name] = string(b)
	}
	return out
}

func assertNoLeak(t *testing.T, entries map[string]string, secrets ...string) {
	t.Helper()
	for name, body := range entries {
		for _, s := range secrets {
			if strings.Contains(body, s) {
				t.Errorf("%s still contains %q", name, s)
			}
		}
	}
}

func assertPackageCleaned(t *testing.T, entries map[string]string) {
	t.Helper()
	if _, ok := entries["Thumbnails/thumbnail.png"]; ok {
		t.Error("thumbnail must be removed")
	}
	manifest := entries["META-INF/manifest.xml"]
	if strings.Contains(manifest, "Thumbnails/") {
		t.Errorf("manifest still lists the thumbnail: %s", manifest)
	}
	if !strings.Contains(manifest, `manifest:full-path="content.xml"`) {
		t.Errorf("manifest lost its other entries: %s", manifest)
	}
	assertWellFormedXML(t, entries)
	meta := entries["meta.xml"]
	for _, keep := range []string{"<meta:generator>LibreOffice/7.6</meta:generator>", "<dc:date>2026-01-01T00:00:00</dc:date>"} {
		if !strings.Contains(meta, keep) {
			t.Errorf("meta.xml lost %q: %s", keep, meta)
		}
	}
	if strings.Contains(meta, "user-defined") {
		t.Errorf("user-defined fields must be removed whole: %s", meta)
	}
}

const odtHiddenContentXML = `<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:meta="urn:oasis:names:tc:opendocument:xmlns:meta:1.0"
 xmlns:xlink="http://www.w3.org/1999/xlink">
 <office:body>
  <office:text>
   <text:tracked-changes>
    <text:changed-region text:id="ct1">
     <text:deletion>
      <office:change-info><dc:creator>Кузнецова Мария</dc:creator><dc:date>2026-01-02T10:00:00</dc:date></office:change-info>
      <text:p>Удалено: паспорт 4510 123890 выдан.</text:p>
     </text:deletion>
    </text:changed-region>
   </text:tracked-changes>
   <text:p>Договор подписан.<office:annotation><dc:creator>Сидоров Алексей</dc:creator><dc:date>2026-01-03T10:00:00</dc:date><meta:creator-initials>СА</meta:creator-initials><text:p>Контакт клиента +7 916 111-22-33</text:p></office:annotation> Конец.</text:p>
   <text:p>Пишите <text:a xlink:type="simple" xlink:href="mailto:ivanov@mail.ru">сюда</text:a> или звоните <text:a xlink:type="simple" xlink:href="tel:+79161234567">нам</text:a>.</text:p>
  </office:text>
 </office:body>
</office:document-content>`

func TestWRK195_ODTHiddenData(t *testing.T) {
	raw := buildODFArchive(t, "application/vnd.oasis.opendocument.text", odtHiddenContentXML)
	h := NewODTHandler(anonymizer.New("wrk195-odt"))

	var out bytes.Buffer
	dm, err := h.Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	entries := odfEntries(t, out.Bytes())
	assertNoLeak(t, entries,
		"Сидоров", "Кузнецова", "Иванов", "4510 123890", "111-22-33",
		"ivanov@mail.ru", "79161234567", "/home/sidorov")
	assertPackageCleaned(t, entries)

	content := entries["content.xml"]
	for _, want := range []string{
		"<dc:creator>Автор</dc:creator>",
		"<meta:creator-initials>А</meta:creator-initials>",
		`xlink:href="#"`,
		"<dc:date>2026-01-03T10:00:00</dc:date>",
		"Конец.",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("content.xml lacks %q:\n%s", want, content)
		}
	}
	for _, v := range dm.Mapping {
		if strings.Contains(v, "Сидоров") || strings.Contains(v, "Кузнецова") {
			t.Errorf("author name must not reach the key: %q", v)
		}
	}

	var restored bytes.Buffer
	anonBytes := out.Bytes()
	if _, err := RestoreODT(context.Background(), bytes.NewReader(anonBytes), int64(len(anonBytes)), &restored, dm); err != nil {
		t.Fatalf("RestoreODT: %v", err)
	}
	rc := odfEntries(t, restored.Bytes())["content.xml"]
	for _, want := range []string{"4510 123890", "+7 916 111-22-33"} {
		if !strings.Contains(rc, want) {
			t.Errorf("restored content.xml lacks %q", want)
		}
	}
}

// With e-mail and phone categories disabled, link targets stay as they are, like in DOCX.
func TestWRK195_ODTLinksKeptWhenCategoryDisabled(t *testing.T) {
	raw := buildODFArchive(t, "application/vnd.oasis.opendocument.text", odtHiddenContentXML)
	h := NewODTHandler(anonymizer.New("wrk195-odt"))
	var out bytes.Buffer
	opts := map[string]interface{}{"disabled_entity_types": []string{"EMAIL", "PHONE"}}
	if _, err := h.Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, opts); err != nil {
		t.Fatalf("Process: %v", err)
	}
	content := odfEntries(t, out.Bytes())["content.xml"]
	if !strings.Contains(content, "mailto:ivanov@mail.ru") || !strings.Contains(content, "tel:+79161234567") {
		t.Errorf("links must stay when their categories are disabled:\n%s", content)
	}
}

const odsHiddenContentXML = `<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"
 xmlns:dc="http://purl.org/dc/elements/1.1/"
 xmlns:xlink="http://www.w3.org/1999/xlink">
 <office:body>
  <office:spreadsheet>
   <table:table table:name="Лист1">
    <table:table-row>
     <table:table-cell office:value-type="string"><office:annotation><dc:creator>Кузнецова Мария</dc:creator><dc:date>2026-01-02T10:00:00</dc:date><text:p>Проверено</text:p></office:annotation><text:p>ФИО</text:p></table:table-cell>
     <table:table-cell office:value-type="string"><text:p>Комментарий</text:p></table:table-cell>
    </table:table-row>
    <table:table-row>
     <table:table-cell office:value-type="string"><office:annotation><dc:creator>Сидоров Алексей</dc:creator><dc:date>2026-01-03T10:00:00</dc:date><text:p>Звонить +7 916 111-22-33</text:p></office:annotation><text:p>Иванов Иван Иванович</text:p></table:table-cell>
     <table:table-cell office:value-type="string"><text:p><text:a xlink:type="simple" xlink:href="tel:+79161234567">позвонить</text:a></text:p></table:table-cell>
    </table:table-row>
    <table:table-row>
     <table:table-cell office:value-type="string"><text:p>Петров Пётр Петрович</text:p></table:table-cell>
     <table:table-cell office:value-type="string"><text:p><text:a xlink:href="mailto:ivanov@mail.ru">написать</text:a></text:p></table:table-cell>
    </table:table-row>
   </table:table>
  </office:spreadsheet>
 </office:body>
</office:document-content>`

// The annotation is not part of the cell value.
func TestWRK195_ODSAnnotationNotInCellValue(t *testing.T) {
	doc, err := parseODSDoc([]byte(odsHiddenContentXML))
	if err != nil {
		t.Fatalf("parseODSDoc: %v", err)
	}
	rows := doc.sheets[0].rows
	if got := rows[0].cells[0].fullText; got != "ФИО" {
		t.Errorf("header cell = %q, want ФИО", got)
	}
	if got := rows[1].cells[0].fullText; got != "Иванов Иван Иванович" {
		t.Errorf("data cell = %q, want the visible value only", got)
	}
}

func TestWRK195_ODSHiddenData(t *testing.T) {
	raw := buildODFArchive(t, "application/vnd.oasis.opendocument.spreadsheet", odsHiddenContentXML)
	h := NewODSHandler(anonymizer.New("wrk195-ods"))

	var out bytes.Buffer
	dm, err := h.Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	entries := odfEntries(t, out.Bytes())
	assertNoLeak(t, entries,
		"Сидоров", "Кузнецова", "Иванов", "4510 123890", "111-22-33",
		"ivanov@mail.ru", "79161234567", "/home/sidorov")
	assertPackageCleaned(t, entries)

	content := entries["content.xml"]
	for _, want := range []string{"<dc:creator>Автор</dc:creator>", `xlink:href="#"`, "<text:p>Проверено</text:p>", "<text:p>ФИО</text:p>"} {
		if !strings.Contains(content, want) {
			t.Errorf("content.xml lacks %q:\n%s", want, content)
		}
	}

	doc, err := parseODSDoc([]byte(content))
	if err != nil {
		t.Fatalf("parse output: %v", err)
	}
	cell := doc.sheets[0].rows[1].cells[0].fullText
	if cell == "" || strings.Contains(cell, "Иванов") {
		t.Errorf("visible value must hold a token, got %q", cell)
	}

	var restored bytes.Buffer
	anonBytes := out.Bytes()
	if _, err := RestoreODS(context.Background(), bytes.NewReader(anonBytes), int64(len(anonBytes)), &restored, dm); err != nil {
		t.Fatalf("RestoreODS: %v", err)
	}
	rc := odfEntries(t, restored.Bytes())["content.xml"]
	for _, want := range []string{"<text:p>Иванов Иван Иванович</text:p>", "<text:p>Звонить +7 916 111-22-33</text:p>", "<text:p>Проверено</text:p>"} {
		if !strings.Contains(rc, want) {
			t.Errorf("restored content.xml lacks %q:\n%s", want, rc)
		}
	}
}

// XLSX output is a new workbook: properties, comments and links of the source do not reach it.
func TestWRK195_XLSXHiddenDataNotCopied(t *testing.T) {
	src := excelize.NewFile()
	sheet := src.GetSheetName(0)
	_ = src.SetCellValue(sheet, "A1", "ФИО")
	_ = src.SetCellValue(sheet, "B1", "Ссылка")
	_ = src.SetCellValue(sheet, "A2", "Иванов Иван Иванович")
	_ = src.SetCellValue(sheet, "B2", "написать")
	if err := src.SetCellHyperLink(sheet, "B2", "mailto:ivanov@mail.ru", "External"); err != nil {
		t.Fatalf("SetCellHyperLink: %v", err)
	}
	if err := src.AddComment(sheet, excelize.Comment{Cell: "A2", Author: "Сидоров Алексей", Paragraph: []excelize.RichTextRun{{Text: "Звонить +7 916 111-22-33"}}}); err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	if err := src.SetDocProps(&excelize.DocProperties{Creator: "Кузнецова Мария", LastModifiedBy: "Сидоров Алексей", Title: "Иванов"}); err != nil {
		t.Fatalf("SetDocProps: %v", err)
	}
	var in bytes.Buffer
	if err := src.Write(&in); err != nil {
		t.Fatalf("write source: %v", err)
	}
	_ = src.Close()

	h := NewExcelHandler(anonymizer.New("wrk195-xlsx"))
	var out bytes.Buffer
	if err := h.Process(context.Background(), &in, &out, nil); err != nil {
		t.Fatalf("Process: %v", err)
	}
	assertNoLeak(t, odfEntries(t, out.Bytes()),
		"Сидоров", "Кузнецова", "Иванов", "111-22-33", "ivanov@mail.ru", "mailto:")
}

// A sheet left out by the "sheet" option is copied without anonymization, but
// its hidden data is cleared all the same.
func TestWRK195_ODSHiddenDataInSkippedSheet(t *testing.T) {
	content := strings.Replace(odsHiddenContentXML, "</office:spreadsheet>",
		`<table:table table:name="Лист2"><table:table-row><table:table-cell office:value-type="string"><text:p>x</text:p></table:table-cell></table:table-row></table:table>
  </office:spreadsheet>`, 1)
	raw := buildODFArchive(t, "application/vnd.oasis.opendocument.spreadsheet", content)
	h := NewODSHandler(anonymizer.New("wrk195-ods"))
	var out bytes.Buffer
	if _, err := h.Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, map[string]interface{}{"sheet": "Лист2"}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	got := odfEntries(t, out.Bytes())["content.xml"]
	assertNoLeak(t, map[string]string{"content.xml": got}, "Сидоров", "Кузнецова", "111-22-33", "ivanov@mail.ru", "79161234567")
	// The skipped sheet keeps its visible values.
	if !strings.Contains(got, "<text:p>Иванов Иван Иванович</text:p>") {
		t.Errorf("skipped sheet must keep its cell values:\n%s", got)
	}
}

// An empty annotation and an annotation with a paragraph-less author do not break parsing.
func TestWRK195_ODSSelfClosingAnnotation(t *testing.T) {
	content := strings.Replace(odsHiddenContentXML,
		`<text:p>Петров Пётр Петрович</text:p>`,
		`<office:annotation/><text:p>Петров Пётр Петрович</text:p>`, 1)
	doc, err := parseODSDoc([]byte(content))
	if err != nil {
		t.Fatalf("parseODSDoc: %v", err)
	}
	if got := doc.sheets[0].rows[2].cells[0].fullText; got != "Петров Пётр Петрович" {
		t.Errorf("cell = %q", got)
	}
}

// The change history of an ODS keeps the authors of changes and the previous
// cell values: it is removed.
func TestWRK195_ODSTrackedChangesRemoved(t *testing.T) {
	content := strings.Replace(odsHiddenContentXML, "<office:spreadsheet>", `<office:spreadsheet>
   <table:tracked-changes>
    <table:cell-content-change table:id="ct1">
     <table:cell-address table:column="0" table:row="2" table:table="0"/>
     <office:change-info><dc:creator>Кузнецова Мария</dc:creator><dc:date>2026-01-02T10:00:00</dc:date></office:change-info>
     <table:previous><table:change-track-table-cell office:value-type="string"><text:p>Смирнов Олег Петрович 4510 123890</text:p></table:change-track-table-cell></table:previous>
    </table:cell-content-change>
   </table:tracked-changes>`, 1)
	raw := buildODFArchive(t, "application/vnd.oasis.opendocument.spreadsheet", content)
	h := NewODSHandler(anonymizer.New("wrk195-ods"))
	var out bytes.Buffer
	if _, err := h.Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil); err != nil {
		t.Fatalf("Process: %v", err)
	}
	got := odfEntries(t, out.Bytes())["content.xml"]
	assertNoLeak(t, map[string]string{"content.xml": got}, "tracked-changes", "Кузнецова", "Смирнов", "4510 123890", "Сидоров")
	if _, err := parseODSDoc([]byte(got)); err != nil {
		t.Fatalf("output does not parse: %v", err)
	}
}

// An annotation inside the cell paragraph is not part of the value either.
func TestWRK195_ODSAnnotationInsideParagraph(t *testing.T) {
	content := strings.Replace(odsHiddenContentXML,
		`<text:p>Петров Пётр Петрович</text:p>`,
		`<text:p>Петров Пётр Петрович<office:annotation><dc:creator>Сидоров Алексей</dc:creator><text:p>Звонить +7 916 222-33-44</text:p></office:annotation></text:p>`, 1)
	doc, err := parseODSDoc([]byte(content))
	if err != nil {
		t.Fatalf("parseODSDoc: %v", err)
	}
	if got := doc.sheets[0].rows[2].cells[0].fullText; got != "Петров Пётр Петрович" {
		t.Errorf("cell = %q", got)
	}
	raw := buildODFArchive(t, "application/vnd.oasis.opendocument.spreadsheet", content)
	var out bytes.Buffer
	if _, err := NewODSHandler(anonymizer.New("wrk195-ods")).Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil); err != nil {
		t.Fatalf("Process: %v", err)
	}
	got := odfEntries(t, out.Bytes())["content.xml"]
	assertNoLeak(t, map[string]string{"content.xml": got}, "Сидоров", "222-33-44", "Петров Пётр")
}

func TestWRK195_ManifestAndLinkForms(t *testing.T) {
	manifest := []byte(`<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0">
 <manifest:file-entry manifest:full-path='Thumbnails/thumbnail.png' manifest:media-type='image/png'></manifest:file-entry>
 <m:file-entry xmlns:m="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" m:full-path="Thumbnails/" m:media-type=""/>
 <manifest:file-entry manifest:full-path="content.xml" manifest:media-type="text/xml"/>
</manifest:manifest>`)
	got := string(sanitizeODFManifest(manifest))
	if strings.Contains(got, "Thumbnails") || !strings.Contains(got, `"content.xml"`) {
		t.Errorf("manifest = %s", got)
	}

	for _, tag := range []string{
		`<text:a xlink:href = "mailto:ivanov@mail.ru">`,
		`<text:a xlink:type="simple" xlink:href='tel:+79161234567'>`,
	} {
		out, ok := setTagAttrValue([]byte(tag), "xlink:href", "#")
		if !ok || strings.Contains(string(out), "ivanov") || strings.Contains(string(out), "7916") || !strings.Contains(string(out), `"#"`) {
			t.Errorf("setTagAttrValue(%s) = %s, %v", tag, out, ok)
		}
	}
	if _, ok := setTagAttrValue([]byte(`<text:a my-xlink:href="x">`), "xlink:href", "#"); ok {
		t.Error("must not match a longer attribute name")
	}
}

func assertWellFormedXML(t *testing.T, entries map[string]string) {
	t.Helper()
	for name, body := range entries {
		if !strings.HasSuffix(name, ".xml") && !strings.HasSuffix(name, ".rels") {
			continue
		}
		dec := xml.NewDecoder(strings.NewReader(body))
		for {
			if _, err := dec.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Errorf("%s is not well-formed XML: %v", name, err)
				break
			}
		}
	}
}
