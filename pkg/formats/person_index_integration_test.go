package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
)

const wrk175ExampleDoc = "Работник Петров Иван Сергеевич принят на должность.\n" +
	"Петров обязуется соблюдать режим.\n" +
	"Передать Петрову пропуск.\n" +
	"Подпись: И.С. Петров.\n" +
	"Иван Сергеевич ознакомлен.\n" +
	"Петровская улица рядом."

func assertWRK175ReplacedAndNotStreet(t *testing.T, text string) {
	t.Helper()
	for _, leak := range []string{"Петров Иван Сергеевич", "Петров ", "Петрову", "И.С. Петров", "Иван Сергеевич"} {
		if strings.Contains(text, leak) {
			t.Errorf("anonymized output still contains %q:\n%s", leak, text)
		}
	}
	if !strings.Contains(text, "Петровская улица рядом.") {
		t.Errorf("street name must remain unmasked:\n%s", text)
	}
}

type nonSeekerReader struct {
	r io.Reader
}

func (n nonSeekerReader) Read(p []byte) (int, error) {
	return n.r.Read(p)
}

func TestWRK176_TXT_InspectProcessRestore(t *testing.T) {
	ctx := context.Background()
	h := NewTXTHandler(anonymizer.New("salt-txt"))

	// Inspect and Process must find the same mentions.
	_, counts, _, _, _, err := h.Inspect(strings.NewReader(wrk175ExampleDoc))
	if err != nil {
		t.Fatalf("TXT Inspect: %v", err)
	}
	var fioCount int
	for _, c := range counts {
		if c.Type == "FIO" {
			fioCount = c.Count
		}
	}
	if fioCount != 5 {
		t.Fatalf("TXT Inspect FIO count = %d, want 5 (counts=%+v)", fioCount, counts)
	}

	// Process using non-seekable reader, then Restore byte-for-byte.
	dm := depmap.New("doc.txt")
	var out bytes.Buffer
	if err := h.Process(ctx, nonSeekerReader{r: strings.NewReader(wrk175ExampleDoc)}, &out, map[string]interface{}{"depmap": dm}); err != nil {
		t.Fatalf("TXT Process: %v", err)
	}
	assertWRK175ReplacedAndNotStreet(t, out.String())

	var restored bytes.Buffer
	if _, err := RestoreTXT(ctx, bytes.NewReader(out.Bytes()), &restored, dm); err != nil {
		t.Fatalf("TXT Restore: %v", err)
	}
	if restored.String() != wrk175ExampleDoc {
		t.Fatalf("TXT restore mismatch:\ngot:  %q\nwant: %q", restored.String(), wrk175ExampleDoc)
	}

	// When FIO is disabled, PersonIndex must not run or mask any mention.
	var outDisabled bytes.Buffer
	if err := h.Process(ctx, strings.NewReader(wrk175ExampleDoc), &outDisabled, map[string]interface{}{
		"disabled_entity_types": []string{"FIO"},
	}); err != nil {
		t.Fatalf("TXT Process disabled FIO: %v", err)
	}
	if outDisabled.String() != wrk175ExampleDoc {
		t.Fatalf("disabled FIO should leave text unchanged, got %q", outDisabled.String())
	}
}

func buildWRK176DOCX(t *testing.T, headerText string, bodyParagraphs []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip %s: %v", name, err)
		}
	}
	writeEntry("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
  <Override PartName="/word/header1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.header+xml"/>
</Types>`)
	writeEntry("_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`)

	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range bodyParagraphs {
		fmt.Fprintf(&body, `<w:p><w:r><w:t>%s</w:t></w:r></w:p>`, p)
	}
	body.WriteString(`</w:body></w:document>`)
	writeEntry("word/document.xml", body.String())

	hdr := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:hdr>`, headerText)
	writeEntry("word/header1.xml", hdr)
	_ = zw.Close()
	return buf.Bytes()
}

func extractAllDOCXText(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open docx zip: %v", err)
	}
	var sb strings.Builder
	for _, f := range zr.File {
		if !isDocumentXML(f.Name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		blocks, err := parseDocxXML(raw)
		if err != nil {
			t.Fatalf("parse %s: %v", f.Name, err)
		}
		for _, p := range extractParagraphsFromBlocks(blocks) {
			for _, n := range p.nodes {
				sb.WriteString(n.text)
			}
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func TestWRK176_DOCX_InspectProcessRestore(t *testing.T) {
	ctx := context.Background()
	lines := strings.Split(wrk175ExampleDoc, "\n")
	// Put "Петров обязуется..." in header1.xml to verify cross-part indexing too.
	src := buildWRK176DOCX(t, lines[1], append([]string{lines[0]}, lines[2:]...))
	h := NewDOCXHandler(anonymizer.New("salt-docx"))

	_, counts, _, _, _, err := h.Inspect(bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatalf("DOCX Inspect: %v", err)
	}
	var fioCount int
	for _, c := range counts {
		if c.Type == "FIO" {
			fioCount = c.Count
		}
	}
	if fioCount != 5 {
		t.Fatalf("DOCX Inspect FIO count = %d, want 5 (%+v)", fioCount, counts)
	}

	var anonBuf bytes.Buffer
	dm, err := h.Process(ctx, bytes.NewReader(src), int64(len(src)), &anonBuf, nil)
	if err != nil {
		t.Fatalf("DOCX Process: %v", err)
	}
	anonText := extractAllDOCXText(t, anonBuf.Bytes())
	assertWRK175ReplacedAndNotStreet(t, anonText)

	var restoredBuf bytes.Buffer
	if _, err := RestoreDOCX(ctx, bytes.NewReader(anonBuf.Bytes()), int64(len(anonBuf.Bytes())), &restoredBuf, dm); err != nil {
		t.Fatalf("DOCX Restore: %v", err)
	}
	if got, want := extractAllDOCXText(t, restoredBuf.Bytes()), extractAllDOCXText(t, src); got != want {
		t.Fatalf("DOCX restore text mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestWRK176_ODT_InspectProcessRestore(t *testing.T) {
	ctx := context.Background()
	lines := strings.Split(wrk175ExampleDoc, "\n")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mw, _ := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	_, _ = mw.Write([]byte("application/vnd.oasis.opendocument.text"))

	var content strings.Builder
	content.WriteString(`<?xml version="1.0" encoding="UTF-8"?><office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:text>`)
	for _, l := range lines {
		fmt.Fprintf(&content, `<text:p>%s</text:p>`, l)
	}
	content.WriteString(`</office:text></office:body></office:document-content>`)
	cw, _ := zw.CreateHeader(&zip.FileHeader{Name: "content.xml", Method: zip.Deflate})
	_, _ = cw.Write([]byte(content.String()))
	_ = zw.Close()
	src := buf.Bytes()

	h := NewODTHandler(anonymizer.New("salt-odt"))
	_, counts, _, _, _, err := h.Inspect(bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatalf("ODT Inspect: %v", err)
	}
	var fioCount int
	for _, c := range counts {
		if c.Type == "FIO" {
			fioCount = c.Count
		}
	}
	if fioCount != 5 {
		t.Fatalf("ODT Inspect FIO count = %d, want 5 (%+v)", fioCount, counts)
	}

	var anonBuf bytes.Buffer
	dm, err := h.Process(ctx, bytes.NewReader(src), int64(len(src)), &anonBuf, nil)
	if err != nil {
		t.Fatalf("ODT Process: %v", err)
	}
	extractODTText := func(b []byte) string {
		zr, _ := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		for _, f := range zr.File {
			if f.Name == "content.xml" {
				rc, _ := f.Open()
				raw, _ := io.ReadAll(rc)
				_ = rc.Close()
				blocks, _ := parseODTXML(raw)
				var sb strings.Builder
				for _, p := range extractODTParagraphsFromBlocks(blocks) {
					for _, n := range p.nodes {
						sb.WriteString(n.text)
					}
					sb.WriteByte('\n')
				}
				return sb.String()
			}
		}
		return ""
	}
	assertWRK175ReplacedAndNotStreet(t, extractODTText(anonBuf.Bytes()))

	var restored bytes.Buffer
	if _, err := RestoreODT(ctx, bytes.NewReader(anonBuf.Bytes()), int64(len(anonBuf.Bytes())), &restored, dm); err != nil {
		t.Fatalf("ODT Restore: %v", err)
	}
	if got, want := extractODTText(restored.Bytes()), extractODTText(src); got != want {
		t.Fatalf("ODT restore mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestWRK176_XLSX_FreeTextPersonIndexRoundTrip(t *testing.T) {
	ctx := context.Background()
	f := excelize.NewFile()
	defer f.Close()
	rows := [][]interface{}{
		{"ФИО", "Комментарий"},
		// Put mention BEFORE full FIO appears in later row, plus variants!
		{"Смирнова Ольга", "Передать Петрову пропуск."},
		{"Петров Иван Сергеевич", "Работник Петров Иван Сергеевич принят на должность. Петров обязуется соблюдать режим. Подпись: И.С. Петров. Иван Сергеевич ознакомлен. Петровская улица рядом."},
	}
	for i, r := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = f.SetSheetRow("Sheet1", cell, &r)
	}
	var srcBuf bytes.Buffer
	if err := f.Write(&srcBuf); err != nil {
		t.Fatalf("write xlsx: %v", err)
	}

	dm := depmap.New("sheet.xlsx")
	h := NewExcelHandler(anonymizer.New("salt-xlsx"))
	var outBuf bytes.Buffer
	err := h.Process(ctx, bytes.NewReader(srcBuf.Bytes()), &outBuf, map[string]interface{}{
		"depmap": dm,
		"column_modes_by_sheet": map[string]map[int]string{
			"Sheet1": {2: "FREE_TEXT"},
		},
	})
	if err != nil {
		t.Fatalf("Excel Process: %v", err)
	}

	anonXL, err := excelize.OpenReader(bytes.NewReader(outBuf.Bytes()))
	if err != nil {
		t.Fatalf("open anonymized xlsx: %v", err)
	}
	r2c2, _ := anonXL.GetCellValue("Sheet1", "B2")
	r3c2, _ := anonXL.GetCellValue("Sheet1", "B3")
	_ = anonXL.Close()

	if strings.Contains(r2c2, "Петрову") {
		t.Fatalf("row 2 comment should mask 'Петрову' seeded from row 3 ColFIO/free-text, got %q", r2c2)
	}
	assertWRK175ReplacedAndNotStreet(t, r3c2)

	tmpDir := t.TempDir()
	procPath := filepath.Join(tmpDir, "anon.xlsx")
	restPath := filepath.Join(tmpDir, "restored.xlsx")
	if err := os.WriteFile(procPath, outBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreExcel(ctx, procPath, restPath, dm, nil); err != nil {
		t.Fatalf("RestoreExcel: %v", err)
	}
	resXL, err := excelize.OpenFile(restPath)
	if err != nil {
		t.Fatalf("open restored xlsx: %v", err)
	}
	defer resXL.Close()
	gotR2C2, _ := resXL.GetCellValue("Sheet1", "B2")
	gotR3C2, _ := resXL.GetCellValue("Sheet1", "B3")
	if gotR2C2 != rows[1][1].(string) || gotR3C2 != rows[2][1].(string) {
		t.Fatalf("XLSX restore mismatch: got (%q, %q)", gotR2C2, gotR3C2)
	}
}

func buildMultiPageQuartzLikePDF(pagesLines [][]string) []byte {
	codes := map[rune]byte{}
	var order []rune
	code := func(r rune) byte {
		if c, ok := codes[r]; ok {
			return c
		}
		c := byte(0x21 + len(order))
		codes[r] = c
		order = append(order, r)
		return c
	}
	escape := func(b []byte) string {
		var sb strings.Builder
		for _, c := range b {
			if c == '(' || c == ')' || c == '\\' {
				sb.WriteByte('\\')
			}
			sb.WriteByte(c)
		}
		return sb.String()
	}

	pageStreams := make([]string, len(pagesLines))
	for pi, lines := range pagesLines {
		var content strings.Builder
		content.WriteString("q /Cs1 cs 0 sc ")
		for i, line := range lines {
			fmt.Fprintf(&content, "BT 12 0 0 12 40 %.3f Tm\n", 740.0-float64(i)*14)
			var run []byte
			runFont := ""
			flush := func() {
				if len(run) > 0 {
					fmt.Fprintf(&content, "/%s 1 Tf (%s) Tj\n", runFont, escape(run))
					run = run[:0]
				}
			}
			for _, r := range line {
				font, c := "TT1", byte(r)
				if r >= utf8.RuneSelf {
					font, c = "TT2", code(r)
				}
				if font != runFont {
					flush()
					runFont = font
				}
				run = append(run, c)
			}
			flush()
			content.WriteString("ET\n")
		}
		content.WriteString("Q\n")
		pageStreams[pi] = content.String()
	}

	var cmap strings.Builder
	cmap.WriteString("/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n")
	cmap.WriteString("/CMapName /Adobe-Identity-UCS def /CMapType 2 def\n1 begincodespacerange\n<00><FF>\nendcodespacerange\n")
	fmt.Fprintf(&cmap, "%d beginbfchar\n", len(order))
	for _, r := range order {
		fmt.Fprintf(&cmap, "<%02x> <%04x>\n", codes[r], r)
	}
	cmap.WriteString("endbfchar\nendcmap CMapName currentdict /CMap defineresource pop end end\n")

	// Object layout: 1: Catalog, 2: Pages, 3: TT1 font, 4: TT2 font, 5: ToUnicode, 6..: Page + Content per page
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	var offs []int
	emit := func(id int, body string) {
		for len(offs) < id {
			offs = append(offs, 0)
		}
		offs[id-1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", id, body)
	}

	var kids strings.Builder
	for pi := range pagesLines {
		fmt.Fprintf(&kids, "%d 0 R ", 6+pi*2)
	}
	emit(1, "<< /Type /Catalog /Pages 2 0 R >>")
	emit(2, fmt.Sprintf("<< /Type /Pages /Kids [ %s] /Count %d >>", kids.String(), len(pagesLines)))
	emit(3, "<< /Type /Font /Subtype /TrueType /BaseFont /Helvetica >>")
	emit(4, "<< /Type /Font /Subtype /TrueType /BaseFont /ArialMT /ToUnicode 5 0 R >>")
	emit(5, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", cmap.Len(), cmap.String()))
	for pi, s := range pageStreams {
		pageID := 6 + pi*2
		contID := pageID + 1
		emit(pageID, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /TT1 3 0 R /TT2 4 0 R >> >> /Contents %d 0 R >>", contID))
		emit(contID, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(s), s))
	}
	xrefOff := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&buf, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xrefOff)
	return buf.Bytes()
}

func TestWRK176_PDF_CrossPagePersonIndexRedaction(t *testing.T) {
	pdf := buildMultiPageQuartzLikePDF([][]string{
		{"Работник Петров Иван Сергеевич принят на должность."},
		{"Петров обязуется соблюдать режим. Передать Петрову пропуск."},
	})

	var out bytes.Buffer
	if err := NewPDFHandler(anonymizer.New("salt-pdf")).Process(context.Background(), bytes.NewReader(pdf), &out, nil); err != nil {
		t.Fatalf("PDF Process: %v", err)
	}
	pages, err := ExtractPDFPageTexts(out.Bytes())
	if err != nil {
		t.Fatalf("ExtractPDFPageTexts: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("expected 2 pages, got %d", len(pages))
	}
	if strings.Contains(pages[0].Text, "Петров") {
		t.Errorf("page 1 still contains Петров: %q", pages[0].Text)
	}
	if strings.Contains(pages[1].Text, "Петров") || strings.Contains(pages[1].Text, "Петрову") {
		t.Errorf("page 2 still contains second-pass mention: %q", pages[1].Text)
	}
}

func BenchmarkWRK176_LargeDOCX(b *testing.B) {
	paras := make([]string, 0, 500)
	for i := 0; i < 500; i++ {
		if i%50 == 0 {
			paras = append(paras, fmt.Sprintf("Работник Петров Иван Сергеевич (запись %d), ИНН 7707083893.", i))
		} else if i%10 == 0 {
			paras = append(paras, fmt.Sprintf("Передать Петрову документы по договору № %d.", i))
		} else {
			paras = append(paras, fmt.Sprintf("Обычный пункт документа № %d без персональных данных.", i))
		}
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
	} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(content))
	}
	var doc strings.Builder
	doc.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paras {
		fmt.Fprintf(&doc, `<w:p><w:r><w:t>%s</w:t></w:r></w:p>`, p)
	}
	doc.WriteString(`</w:body></w:document>`)
	dw, _ := zw.Create("word/document.xml")
	_, _ = dw.Write([]byte(doc.String()))
	_ = zw.Close()
	raw := buf.Bytes()

	h := NewDOCXHandler(anonymizer.New("bench-docx"))
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out bytes.Buffer
		if _, err := h.Process(ctx, bytes.NewReader(raw), int64(len(raw)), &out, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWRK176_LargeXLSX(b *testing.B) {
	f := excelize.NewFile()
	header := []interface{}{"ID", "ФИО", "Телефон", "Комментарий"}
	_ = f.SetSheetRow("Sheet1", "A1", &header)
	for i := 2; i <= 1001; i++ {
		row := []interface{}{i, "Смирнова Анна Петровна", "+7 (916) 111-22-33", "Согласовано: Петрову"}
		if i == 2 {
			row[1] = "Петров Иван Сергеевич"
		}
		cell, _ := excelize.CoordinatesToCellName(1, i)
		_ = f.SetSheetRow("Sheet1", cell, &row)
	}
	var buf bytes.Buffer
	_ = f.Write(&buf)
	_ = f.Close()
	raw := buf.Bytes()

	h := NewExcelHandler(anonymizer.New("bench-xlsx"))
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out bytes.Buffer
		if err := h.Process(ctx, bytes.NewReader(raw), &out, map[string]interface{}{
			"column_modes_by_sheet": map[string]map[int]string{"Sheet1": {4: "FREE_TEXT"}},
		}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestWRK176_CSV_And_DisabledFIO(t *testing.T) {
	ctx := context.Background()
	hCSV := NewCSVHandler(anonymizer.New("salt-csv"))
	csvIn := "ФИО,Комментарий\nСмирнова Ольга,Выдать пропуск Петрову.\nПетров Иван Сергеевич,Петров ознакомлен.\n"
	dm := depmap.New("data.csv")
	var outCSV bytes.Buffer
	err := hCSV.Process(ctx, strings.NewReader(csvIn), &outCSV, map[string]interface{}{
		"depmap": dm,
		"column_modes_by_sheet": map[string]map[int]string{
			"": {2: "FREE_TEXT"},
		},
	})
	if err != nil {
		t.Fatalf("CSV Process: %v", err)
	}
	if strings.Contains(outCSV.String(), "Петрову") || strings.Contains(outCSV.String(), "Петров ") {
		t.Fatalf("CSV free-text should mask all second-pass mentions, got %s", outCSV.String())
	}
	var restCSV bytes.Buffer
	if _, err := RestoreCSV(ctx, bytes.NewReader(outCSV.Bytes()), &restCSV, dm, false); err != nil {
		t.Fatalf("RestoreCSV: %v", err)
	}
	if restCSV.String() != csvIn {
		t.Fatalf("CSV restore mismatch:\ngot:  %q\nwant: %q", restCSV.String(), csvIn)
	}

	// DOCX with FIO disabled must skip PersonIndex and keep all mentions intact.
	lines := strings.Split(wrk175ExampleDoc, "\n")
	srcDOCX := buildWRK176DOCX(t, lines[1], append([]string{lines[0]}, lines[2:]...))
	var outDOCX bytes.Buffer
	if _, err := NewDOCXHandler(anonymizer.New("salt-off")).Process(ctx, bytes.NewReader(srcDOCX), int64(len(srcDOCX)), &outDOCX, map[string]interface{}{
		"disabled_entity_types": []string{"FIO"},
	}); err != nil {
		t.Fatalf("DOCX Process disabled FIO: %v", err)
	}
	gotDOCX := extractAllDOCXText(t, outDOCX.Bytes())
	if !strings.Contains(gotDOCX, "Петров Иван Сергеевич") || !strings.Contains(gotDOCX, "Передать Петрову пропуск.") {
		t.Fatalf("DOCX disabled FIO must not mask mentions, got:\n%s", gotDOCX)
	}
}

func TestWRK176_TXT_NonSeekableFailClosedOverCap(t *testing.T) {
	prevCap := maxTXTIndexBufferBytes
	maxTXTIndexBufferBytes = 40
	t.Cleanup(func() { maxTXTIndexBufferBytes = prevCap })

	ctx := context.Background()
	h := NewTXTHandler(anonymizer.New("salt-txt-cap"))
	bigLine := strings.Repeat("Петров Иван Сергеевич подписал акт.\n", 4)
	// Wrap in struct{ io.Reader } so it does NOT implement io.ReadSeeker.
	nonSeekable := struct{ io.Reader }{strings.NewReader(bigLine)}
	var out bytes.Buffer
	err := h.Process(ctx, nonSeekable, &out, nil)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected fail-closed cap error for non-seekable TXT over limit, got err=%v", err)
	}

	nonSeekable2 := struct{ io.Reader }{strings.NewReader(bigLine)}
	if _, _, _, _, _, err := h.Inspect(nonSeekable2); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected fail-closed cap error on Inspect for non-seekable TXT over limit, got err=%v", err)
	}
}

func TestWRK176_CSV_SeekableStreamingRoundTrip(t *testing.T) {
	ctx := context.Background()
	h := NewCSVHandler(anonymizer.New("salt-csv-stream"))
	dm := depmap.New("stream.csv")
	csvIn := "ФИО,Комментарий\nСмирнова Ольга,Выдать пропуск Петрову.\nПетров Иван Сергеевич,Подпись И.С. Петров.\n"
	var out bytes.Buffer
	err := h.Process(ctx, strings.NewReader(csvIn), &out, map[string]interface{}{
		"depmap": dm,
		"column_modes_by_sheet": map[string]map[int]string{
			"": {2: "FREE_TEXT"},
		},
	})
	if err != nil {
		t.Fatalf("CSV seekable Process: %v", err)
	}
	if strings.Contains(out.String(), "Петрову") || strings.Contains(out.String(), "И.С. Петров") {
		t.Fatalf("CSV seekable streaming should mask mentions, got:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "[ФИО_") {
		t.Fatalf("expected [ФИО_ token in CSV output, got:\n%s", out.String())
	}
	var restored bytes.Buffer
	if _, err := RestoreCSV(ctx, bytes.NewReader(out.Bytes()), &restored, dm, false); err != nil {
		t.Fatalf("RestoreCSV: %v", err)
	}
	if restored.String() != csvIn {
		t.Fatalf("CSV restore mismatch:\ngot:  %q\nwant: %q", restored.String(), csvIn)
	}
}

func TestWRK176_XLSX_OverflowSecondPass(t *testing.T) {
	prevMax := maxBufferedFreeTextRows
	maxBufferedFreeTextRows = 5
	t.Cleanup(func() { maxBufferedFreeTextRows = prevMax })

	f := excelize.NewFile()
	_ = f.SetSheetRow("Sheet1", "A1", &[]interface{}{"Отчёт за май"}) // preamble
	_ = f.SetSheetRow("Sheet1", "A2", &[]interface{}{"ФИО", "Комментарий"})
	for r := 3; r <= 14; r++ {
		fio := "Смирнова Анна Петровна"
		if r == 14 {
			fio = "Петров Иван Сергеевич"
		}
		comment := fmt.Sprintf("Запись %d для Петрову", r-2)
		cell, _ := excelize.CoordinatesToCellName(1, r)
		_ = f.SetSheetRow("Sheet1", cell, &[]interface{}{fio, comment})
	}
	var srcBuf bytes.Buffer
	if err := f.Write(&srcBuf); err != nil {
		t.Fatalf("write src xlsx: %v", err)
	}
	_ = f.Close()

	h := NewExcelHandler(anonymizer.New("salt-overflow"))
	dm := depmap.New("overflow.xlsx")
	var outBuf bytes.Buffer
	err := h.Process(context.Background(), bytes.NewReader(srcBuf.Bytes()), &outBuf, map[string]interface{}{
		"depmap": dm,
		"column_modes_by_sheet": map[string]map[int]string{
			"Sheet1": {2: "FREE_TEXT"},
		},
	})
	if err != nil {
		t.Fatalf("Excel overflow Process: %v", err)
	}

	outXl, err := excelize.OpenReader(bytes.NewReader(outBuf.Bytes()))
	if err != nil {
		t.Fatalf("open out xlsx: %v", err)
	}
	defer outXl.Close()
	rows, err := outXl.GetRows("Sheet1")
	if err != nil {
		t.Fatalf("get rows: %v", err)
	}
	if len(rows) != 14 {
		t.Fatalf("expected 14 rows (1 preamble + 1 header + 12 data), got %d", len(rows))
	}
	if rows[0][0] != "Отчёт за май" || rows[1][0] != "ФИО" {
		t.Fatalf("unexpected preamble/header rows: %v / %v", rows[0], rows[1])
	}
	if strings.Contains(rows[2][1], "Петрову") || !strings.Contains(rows[2][1], "[ФИО_") {
		t.Fatalf("row 1 free-text should mask Петрову using row 12 FIO, got %q", rows[2][1])
	}
}

func buildCustomODS(t *testing.T, sheetName string, rows [][]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mw, _ := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	_, _ = mw.Write([]byte("application/vnd.oasis.opendocument.spreadsheet"))
	sw, _ := zw.Create("styles.xml")
	_, _ = sw.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"/>`))

	var xmlBuf strings.Builder
	xmlBuf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
 <office:body><office:spreadsheet><table:table table:name="` + sheetName + `">`)
	for _, r := range rows {
		xmlBuf.WriteString(`<table:table-row>`)
		for _, cell := range r {
			xmlBuf.WriteString(`<table:table-cell office:value-type="string"><text:p>`)
			xmlBuf.WriteString(cell)
			xmlBuf.WriteString(`</text:p></table:table-cell>`)
		}
		xmlBuf.WriteString(`</table:table-row>`)
	}
	xmlBuf.WriteString(`</table:table></office:spreadsheet></office:body></office:document-content>`)
	cw, _ := zw.Create("content.xml")
	_, _ = cw.Write([]byte(xmlBuf.String()))
	if err := zw.Close(); err != nil {
		t.Fatalf("close ods zip: %v", err)
	}
	return buf.Bytes()
}

func TestWRK176_ODS_FreeTextPersonIndex(t *testing.T) {
	ctx := context.Background()
	rawODS := buildCustomODS(t, "Лист1", [][]string{
		{"ФИО", "Комментарий"},
		{"Смирнова Ольга", "Согласовано: Петрову и И.С. Петров."},
		{"Петров Иван Сергеевич", "Утверждено."},
	})

	h := NewODSHandler(anonymizer.New("salt-ods-pi"))
	dm := depmap.New("data.ods")
	var outODS bytes.Buffer
	_, err := h.Process(ctx, bytes.NewReader(rawODS), int64(len(rawODS)), &outODS, map[string]interface{}{
		"depmap": dm,
		"column_modes_by_sheet": map[string]map[int]string{
			"Лист1": {2: "FREE_TEXT"},
		},
	})
	if err != nil {
		t.Fatalf("ODS Process: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(outODS.Bytes()), int64(outODS.Len()))
	if err != nil {
		t.Fatalf("open out ods: %v", err)
	}
	contentBytes, err := readZipEntry(zr, "content.xml")
	if err != nil {
		t.Fatalf("read content.xml: %v", err)
	}
	contentStr := string(contentBytes)
	if strings.Contains(contentStr, "Петрову") || strings.Contains(contentStr, "И.С. Петров") {
		t.Fatalf("ODS Process should mask second-pass mentions, got:\n%s", contentStr)
	}
	if !strings.Contains(contentStr, "[ФИО_") {
		t.Fatalf("expected [ФИО_ token in ODS output, got:\n%s", contentStr)
	}

	var restODS bytes.Buffer
	if _, err := RestoreODS(ctx, bytes.NewReader(outODS.Bytes()), int64(outODS.Len()), &restODS, dm); err != nil {
		t.Fatalf("RestoreODS: %v", err)
	}
	zrRest, err := zip.NewReader(bytes.NewReader(restODS.Bytes()), int64(restODS.Len()))
	if err != nil {
		t.Fatalf("open restored ods: %v", err)
	}
	restContent, err := readZipEntry(zrRest, "content.xml")
	if err != nil {
		t.Fatalf("read restored content.xml: %v", err)
	}
	if !strings.Contains(string(restContent), "Согласовано: Петрову и И.С. Петров.") {
		t.Fatalf("restored ODS mismatch:\n%s", string(restContent))
	}

	var outXLSX bytes.Buffer
	if _, err := h.ProcessToXLSX(ctx, bytes.NewReader(rawODS), int64(len(rawODS)), &outXLSX, map[string]interface{}{
		"column_modes_by_sheet": map[string]map[int]string{
			"Лист1": {2: "FREE_TEXT"},
		},
	}); err != nil {
		t.Fatalf("ODS ProcessToXLSX: %v", err)
	}
	xl, err := excelize.OpenReader(bytes.NewReader(outXLSX.Bytes()))
	if err != nil {
		t.Fatalf("open ODS->XLSX: %v", err)
	}
	defer xl.Close()
	rows, err := xl.GetRows("Лист1")
	if err != nil || len(rows) < 2 {
		t.Fatalf("get rows ODS->XLSX: err=%v len=%d", err, len(rows))
	}
	if strings.Contains(rows[1][1], "Петрову") || !strings.Contains(rows[1][1], "[ФИО_") {
		t.Fatalf("ODS ProcessToXLSX should mask Петрову, got %q", rows[1][1])
	}
}

func buildBIFF8XLS(t *testing.T, sheetName string, rows [][]string) []byte {
	t.Helper()
	var stringsList []string
	strIdx := make(map[string]uint32)
	for _, r := range rows {
		for _, c := range r {
			if _, ok := strIdx[c]; !ok {
				strIdx[c] = uint32(len(stringsList))
				stringsList = append(stringsList, c)
			}
		}
	}

	rec := func(id uint16, payload []byte) []byte {
		var b bytes.Buffer
		_ = binary.Write(&b, binary.LittleEndian, id)
		_ = binary.Write(&b, binary.LittleEndian, uint16(len(payload)))
		b.Write(payload)
		return b.Bytes()
	}
	encodeUTF16 := func(s string, twoByteLen bool) []byte {
		u := utf16.Encode([]rune(s))
		var b bytes.Buffer
		if twoByteLen {
			_ = binary.Write(&b, binary.LittleEndian, uint16(len(u)))
		} else {
			b.WriteByte(byte(len(u)))
		}
		b.WriteByte(1) // UTF-16LE flag
		for _, ch := range u {
			_ = binary.Write(&b, binary.LittleEndian, ch)
		}
		return b.Bytes()
	}

	var globals bytes.Buffer
	var bofWB [16]byte
	binary.LittleEndian.PutUint16(bofWB[0:], 0x0600)
	binary.LittleEndian.PutUint16(bofWB[2:], 0x0005)
	globals.Write(rec(0x0809, bofWB[:]))

	var cp [2]byte
	binary.LittleEndian.PutUint16(cp[:], 1200)
	globals.Write(rec(0x0042, cp[:]))

	bsName := encodeUTF16(sheetName, false)
	bsPayloadPrefix := make([]byte, 6+len(bsName))
	copy(bsPayloadPrefix[6:], bsName)
	bsRecLen := 4 + len(bsPayloadPrefix)

	var sst bytes.Buffer
	_ = binary.Write(&sst, binary.LittleEndian, uint32(len(rows)*len(rows[0])))
	_ = binary.Write(&sst, binary.LittleEndian, uint32(len(stringsList)))
	for _, s := range stringsList {
		sst.Write(encodeUTF16(s, true))
	}
	sstRec := rec(0x00FC, sst.Bytes())
	eofRec := rec(0x000A, nil)

	sheetOffset := uint32(globals.Len() + bsRecLen + len(sstRec) + len(eofRec))
	binary.LittleEndian.PutUint32(bsPayloadPrefix[0:], sheetOffset)
	globals.Write(rec(0x0085, bsPayloadPrefix))
	globals.Write(sstRec)
	globals.Write(eofRec)

	var ws bytes.Buffer
	var bofWS [16]byte
	binary.LittleEndian.PutUint16(bofWS[0:], 0x0600)
	binary.LittleEndian.PutUint16(bofWS[2:], 0x0010)
	ws.Write(rec(0x0809, bofWS[:]))
	for rIdx, r := range rows {
		var ri [16]byte
		binary.LittleEndian.PutUint16(ri[0:], uint16(rIdx))
		binary.LittleEndian.PutUint16(ri[2:], 0)
		binary.LittleEndian.PutUint16(ri[4:], uint16(len(r)))
		ws.Write(rec(0x0208, ri[:]))
		for cIdx, c := range r {
			var ls [10]byte
			binary.LittleEndian.PutUint16(ls[0:], uint16(rIdx))
			binary.LittleEndian.PutUint16(ls[2:], uint16(cIdx))
			binary.LittleEndian.PutUint32(ls[6:], strIdx[c])
			ws.Write(rec(0x00FD, ls[:]))
		}
	}
	ws.Write(eofRec)

	wbBytes := append(globals.Bytes(), ws.Bytes()...)
	for len(wbBytes) < 4096 || len(wbBytes)%512 != 0 {
		wbBytes = append(wbBytes, 0)
	}
	numWBSectors := len(wbBytes) / 512

	// OLE2 CDF layout: Header (512B) + Sector 0 (FAT) + Sectors 1..N (Workbook) + Sector N+1 (Directory)
	dirSector := uint32(1 + numWBSectors)
	totalSectors := int(dirSector) + 1

	var out bytes.Buffer
	hdr := make([]byte, 512)
	copy(hdr[0:8], []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	binary.LittleEndian.PutUint16(hdr[24:], 0x003E) // minor version
	binary.LittleEndian.PutUint16(hdr[26:], 0x0003) // major version v3
	binary.LittleEndian.PutUint16(hdr[28:], 0xFFFE) // little endian
	binary.LittleEndian.PutUint16(hdr[30:], 9)      // sector size 512
	binary.LittleEndian.PutUint16(hdr[32:], 6)      // mini sector size 64
	binary.LittleEndian.PutUint32(hdr[44:], 1)      // 1 FAT sector
	binary.LittleEndian.PutUint32(hdr[48:], dirSector)
	binary.LittleEndian.PutUint32(hdr[56:], 4096)
	binary.LittleEndian.PutUint32(hdr[60:], 0xFFFFFFFE) // no miniFAT
	binary.LittleEndian.PutUint32(hdr[68:], 0xFFFFFFFE) // no DIFAT
	binary.LittleEndian.PutUint32(hdr[76:], 0)          // FAT sector 0
	for i := 1; i < 109; i++ {
		binary.LittleEndian.PutUint32(hdr[76+i*4:], 0xFFFFFFFF)
	}
	out.Write(hdr)

	fat := make([]byte, 512)
	for i := 0; i < 128; i++ {
		binary.LittleEndian.PutUint32(fat[i*4:], 0xFFFFFFFF)
	}
	binary.LittleEndian.PutUint32(fat[0:], 0xFFFFFFFD) // FATSECT
	for s := 1; s < numWBSectors; s++ {
		binary.LittleEndian.PutUint32(fat[s*4:], uint32(s+1))
	}
	binary.LittleEndian.PutUint32(fat[numWBSectors*4:], 0xFFFFFFFE)
	binary.LittleEndian.PutUint32(fat[dirSector*4:], 0xFFFFFFFE)
	out.Write(fat)
	out.Write(wbBytes)

	dir := make([]byte, 512)
	writeDirEntry := func(slot int, name string, objType byte, child, left, right uint32, startSec, size uint32) {
		e := dir[slot*128 : (slot+1)*128]
		u := utf16.Encode([]rune(name))
		for i, ch := range u {
			binary.LittleEndian.PutUint16(e[i*2:], ch)
		}
		binary.LittleEndian.PutUint16(e[64:], uint16((len(u)+1)*2))
		e[66] = objType
		e[67] = 1 // black
		binary.LittleEndian.PutUint32(e[68:], left)
		binary.LittleEndian.PutUint32(e[72:], right)
		binary.LittleEndian.PutUint32(e[76:], child)
		binary.LittleEndian.PutUint32(e[116:], startSec)
		binary.LittleEndian.PutUint32(e[120:], size)
	}
	writeDirEntry(0, "Root Entry", 5, 1, 0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFE, 0)
	writeDirEntry(1, "Workbook", 2, 0xFFFFFFFF, 0xFFFFFFFF, 0xFFFFFFFF, 1, uint32(len(wbBytes)))
	for s := 2; s < 4; s++ {
		e := dir[s*128 : (s+1)*128]
		binary.LittleEndian.PutUint32(e[68:], 0xFFFFFFFF)
		binary.LittleEndian.PutUint32(e[72:], 0xFFFFFFFF)
		binary.LittleEndian.PutUint32(e[76:], 0xFFFFFFFF)
	}
	out.Write(dir)
	if out.Len() != (totalSectors+1)*512 {
		t.Fatalf("unexpected OLE2 size %d, want %d", out.Len(), (totalSectors+1)*512)
	}
	return out.Bytes()
}

func TestWRK176_XLS_FreeTextPersonIndex(t *testing.T) {
	rawXLS := buildBIFF8XLS(t, "Sheet1", [][]string{
		{"ФИО", "Комментарий"},
		{"Смирнова Ольга", "Передать Петрову приказ."},
		{"Петров Иван Сергеевич", "Ознакомлен."},
	})
	xlsPath := filepath.Join(t.TempDir(), "test_pi.xls")
	if err := os.WriteFile(xlsPath, rawXLS, 0644); err != nil {
		t.Fatalf("write xls: %v", err)
	}

	h := NewXLSHandler(anonymizer.New("salt-xls-pi"))
	var outXLSX bytes.Buffer
	_, err := h.ProcessToXLSX(context.Background(), xlsPath, &outXLSX, map[string]interface{}{
		"column_modes_by_sheet": map[string]map[int]string{
			"Sheet1": {2: "FREE_TEXT"},
		},
	})
	if err != nil {
		t.Fatalf("XLS ProcessToXLSX: %v", err)
	}
	xl, err := excelize.OpenReader(bytes.NewReader(outXLSX.Bytes()))
	if err != nil {
		t.Fatalf("open XLS->XLSX: %v", err)
	}
	defer xl.Close()
	rows, err := xl.GetRows("Sheet1")
	if err != nil || len(rows) < 2 {
		t.Fatalf("get rows XLS->XLSX: err=%v len=%d", err, len(rows))
	}
	if strings.Contains(rows[1][1], "Петрову") || !strings.Contains(rows[1][1], "[ФИО_") {
		t.Fatalf("XLS ProcessToXLSX should mask Петрову with [ФИО_], got %q", rows[1][1])
	}
}
