package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
