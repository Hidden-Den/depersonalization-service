package formats

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/ascii85"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/detector"
)

// buildQuartzLikePDF lays out lines the way macOS cupsfilter (Quartz) does:
// Monaco 12 pt given by the text matrix with "1 Tf", a translation in cm, and
// every line split into runs of two TrueType subsets. ASCII goes to /TT1,
// which has no ToUnicode; Cyrillic goes to /TT2 as single-byte codes from 0x21
// that only its ToUnicode CMap can read.
func buildQuartzLikePDF(lines []string) []byte {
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

	var content strings.Builder
	content.WriteString("q Q q /Cs1 cs 0 sc ")
	for i, line := range lines {
		fmt.Fprintf(&content, "q 1 0 0 1 16.6 0 cm BT 0.0001 Tc 12 0 0 12 0 %.3f Tm\n", 763.284-float64(i)*12)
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
		content.WriteString("ET Q\n")
	}
	content.WriteString("Q\n")

	var cmap strings.Builder
	cmap.WriteString("/CIDInit /ProcSet findresource begin 12 dict begin begincmap\n")
	cmap.WriteString("/CMapName /Adobe-Identity-UCS def /CMapType 2 def\n1 begincodespacerange\n<00><FF>\nendcodespacerange\n")
	fmt.Fprintf(&cmap, "%d beginbfchar\n", len(order))
	for _, r := range order {
		fmt.Fprintf(&cmap, "<%02x> <%04x>\n", codes[r], r)
	}
	cmap.WriteString("endbfchar\nendcmap CMapName currentdict /CMap defineresource pop end end\n")

	widths := func(n int) string { return strings.TrimSpace(strings.Repeat("600 ", n)) }

	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write([]byte(content.String()))
	_ = zw.Close()

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /MediaBox [0 0 612 792] /Count 1 /Kids [ 3 0 R ] >>",
		"<< /Type /Page /Parent 2 0 R /Resources 4 0 R /Contents 5 0 R >>",
		"<< /ProcSet [ /PDF /Text ] /Font << /TT1 6 0 R /TT2 7 0 R >> >>",
		"", // content stream, written below
		fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /AAAAAB+Monaco /FirstChar 32 /LastChar 126 /Widths [ %s ] >>", widths(95)),
		fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /AAAAAC+Monaco /ToUnicode 8 0 R /FirstChar 33 /LastChar %d /Widths [ %s ] >>", 0x20+len(order), widths(len(order))),
	}

	var b bytes.Buffer
	b.WriteString("%PDF-1.3\n")
	offsets := make([]int, 9)
	for i, o := range objs {
		id := i + 1
		offsets[id] = b.Len()
		if id == 5 {
			fmt.Fprintf(&b, "5 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", zbuf.Len())
			b.Write(zbuf.Bytes())
			b.WriteString("\nendstream\nendobj\n")
			continue
		}
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", id, o)
	}
	offsets[8] = b.Len()
	fmt.Fprintf(&b, "8 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", cmap.Len(), cmap.String())
	xref := b.Len()
	b.WriteString("xref\n0 9\n0000000000 65535 f \n")
	for id := 1; id <= 8; id++ {
		fmt.Fprintf(&b, "%010d 00000 n \n", offsets[id])
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 9 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return b.Bytes()
}

var quartzLines = []string{
	"г. Санкт-Петербург                    12 октября 2026 года",
	"Я, гражданка РФ Морозова Елена Сергеевна, дата",
	"рождения: 25.04.1994, паспорт серия 4014 номер",
	"382910, телефон: +7 (921) 987-65-43;",
	"Субъект: ____________ / Морозова Е.С. /",
	"Дата подписания: 12 октября 2026 года",
}

// previewBox is the box the preview draws over line[from:from+n] of quartzLines:
// pdf.js character width times the column, from 2 pt under the baseline, 4 pt
// taller than the font.
func previewBox(line, from, n int) domain.PDFRedactionBox {
	return domain.PDFRedactionBox{Page: 1, X: 16.6 + float64(from)*7.2, Y: 763.284 - float64(line)*12 - 2, Width: float64(n) * 7.2, Height: 16}
}

func runeIndex(s, sub string) int {
	return utf8.RuneCountInString(s[:strings.Index(s, sub)])
}

// pdfPlainText is the text layer of a PDF without whitespace.
func pdfPlainText(t *testing.T, pdf []byte) string {
	t.Helper()
	pages, err := ExtractPDFPageTexts(pdf)
	if err != nil {
		t.Fatalf("ExtractPDFPageTexts: %v", err)
	}
	var sb strings.Builder
	for _, p := range pages {
		sb.WriteString(strings.Join(strings.Fields(p.Text), ""))
	}
	return sb.String()
}

func squash(s string) string { return strings.Join(strings.Fields(s), "") }

// pdfGlyphs returns the glyphs of all the /Contents streams of the first page.
func pdfGlyphs(t *testing.T, pdf []byte) []pdfShowGlyph {
	t.Helper()
	objects, _, err := parsePDF(pdf)
	if err != nil {
		t.Fatal(err)
	}
	objMap := make(map[int]*pdfObject)
	for i := range objects {
		objMap[objects[i].ID] = &objects[i]
	}
	fontSet := newPDFFontSet(objMap)
	fallback, _ := extractFontCMaps(objMap)
	page := getPDFPageTree(pdf, objMap, objects)[0]
	var glyphs []pdfShowGlyph
	for _, id := range page.ContentRefs[:page.NumContents] {
		data, _ := pdfInflate(objMap[id])
		_, g, _ := collectShowGlyphs(data, &pdfStreamCtx{fonts: fontSet.fontsFor(page.Res), fontSet: fontSet, fallback: fallback, ctm: identityMatrix, toPage: identityMatrix})
		glyphs = append(glyphs, g...)
	}
	return glyphs
}

func processPDF(t *testing.T, pdf []byte, options map[string]interface{}) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := NewPDFHandler(anonymizer.New("salt")).Process(context.Background(), bytes.NewReader(pdf), &out, options); err != nil {
		t.Fatalf("Process: %v", err)
	}
	return out.Bytes()
}

func TestQuartzLikePDF_ReadsAsWritten(t *testing.T) {
	text := pdfPlainText(t, buildQuartzLikePDF(quartzLines))
	if want := squash(strings.Join(quartzLines, "")); text != want {
		t.Fatalf("extracted text\n%s\nwant\n%s", text, want)
	}
}

// A box from the preview removes the glyphs under it although the name is
// spread over several operators and fonts, its size comes from the text
// matrix and its position from cm.
func TestPDFRedactionBoxes_SplitFontsUnderBox(t *testing.T) {
	src := buildQuartzLikePDF(quartzLines)
	name := "Морозова Елена Сергеевна"
	out := processPDF(t, src, map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{previewBox(1, runeIndex(quartzLines[1], name), utf8.RuneCountInString(name))},
	})

	text := pdfPlainText(t, out)
	for _, gone := range []string{"Елена", "Сергеевна", squash(name)} {
		if strings.Contains(text, gone) {
			t.Errorf("text layer still has %q:\n%s", gone, text)
		}
	}
	for _, kept := range []string{"Я,гражданкаРФ", ",дата", "МорозоваЕ.С."} {
		if !strings.Contains(text, kept) {
			t.Errorf("text layer lost %q:\n%s", kept, text)
		}
	}

	// The remaining glyphs stay where they were.
	type key struct {
		text string
		x, y float64
	}
	at := func(g pdfShowGlyph) key {
		return key{g.text, math.Round(g.box.minX*100) / 100, math.Round(g.box.minY*100) / 100}
	}
	before := make(map[key]bool)
	for _, g := range pdfGlyphs(t, src) {
		before[at(g)] = true
	}
	after := pdfGlyphs(t, out)
	if len(after) == 0 {
		t.Fatal("no glyphs left")
	}
	for _, g := range after {
		if !before[at(g)] {
			t.Errorf("glyph %q moved to (%.2f, %.2f)", g.text, g.box.minX, g.box.minY)
		}
	}
}

// What the preview sends for this PDF: boxes for the values it placed and,
// as terms, every value Go detected. No detected value may stay in the text
// layer, except the occurrence the user switched off.
func TestPDFRedaction_SplitFontsTermsAndKeptOccurrence(t *testing.T) {
	src := buildQuartzLikePDF(quartzLines)

	pages, err := ExtractPDFPageTexts(src)
	if err != nil {
		t.Fatal(err)
	}
	var terms []string
	for _, p := range pages {
		for _, m := range detector.FindTextMatchesWithOptions(p.Text, nil) {
			terms = append(terms, m.Value)
		}
	}
	date := "12 октября 2026"
	terms = append(terms, "Морозова Е.С.", date)
	if len(terms) < 5 {
		t.Fatalf("detector found too little: %q", terms)
	}

	name := "Морозова Елена Сергеевна"
	out := processPDF(t, src, map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{previewBox(1, runeIndex(quartzLines[1], name), utf8.RuneCountInString(name))},
		"keep_boxes":      []domain.PDFRedactionBox{previewBox(0, runeIndex(quartzLines[0], date), utf8.RuneCountInString(date))},
		"redact_terms":    terms,
	})

	text := pdfPlainText(t, out)
	for _, term := range terms {
		if term == date {
			continue
		}
		if strings.Contains(text, squash(term)) {
			t.Errorf("text layer still has %q", term)
		}
	}
	if n := strings.Count(text, squash(date)); n != 1 {
		t.Errorf("want the switched-off date once in the text layer, got %d:\n%s", n, text)
	}
	if !strings.Contains(text, "Датаподписания:года") {
		t.Errorf("signature line lost its words:\n%s", text)
	}

	streams, _ := extractAllStreamContents(out)
	if strings.Count(streams, "re f") < 4 {
		t.Errorf("expected black boxes over the removed values, got:\n%s", streams)
	}
}

// A form XObject draws in its own space: a page box applies to it where the
// page content places it, and text elsewhere in the form stays.
func TestPDFRedactionBoxes_FormXObjectPlacement(t *testing.T) {
	form := "BT /F1 10 Tf 0 0 Td (Secret Name) Tj 0 100 Td (Public Line) Tj ET"
	page := "q 1 0 0 1 100 50 cm /Fm0 Do Q"
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 6 0 R >> /XObject << /Fm0 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(page), page),
		fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 595 842] /Matrix [2 0 0 2 0 0] /Resources << /Font << /F1 6 0 R >> >> /Length %d >>\nstream\n%s\nendstream", len(form), form),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>",
	}
	for i, o := range objs {
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	b.WriteString("trailer\n<< /Root 1 0 R >>\n%%EOF\n")

	// "Secret Name" in form space: x 0..66, baseline 0, Courier 10 pt; the form
	// is scaled by 2 and moved by (100, 50) on the page.
	out := processPDF(t, b.Bytes(), map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{{Page: 1, X: 98, Y: 46, Width: 136, Height: 24}},
	})
	text := pdfPlainText(t, out)
	if strings.Contains(text, "Secret") || strings.Contains(text, "Name") {
		t.Errorf("text under the box survived: %q", text)
	}
	if !strings.Contains(text, "PublicLine") {
		t.Errorf("text outside the box was removed: %q", text)
	}
}

// buildCourierPagePDF builds a one-page PDF whose /Contents is the given list
// of stream objects (dictionary extras and payloads). Courier 10 pt: every
// glyph is 6 pt wide.
func buildCourierPagePDF(streams []struct{ extra, data string }) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var refs []string
	for i := range streams {
		refs = append(refs, fmt.Sprintf("%d 0 R", 5+i))
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents [" + strings.Join(refs, " ") + "] /Resources << /Font << /F1 4 0 R >> >> >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>",
	}
	for _, s := range streams {
		objs = append(objs, fmt.Sprintf("<< %s/Length %d >>\nstream\n%s\nendstream", s.extra, len(s.data), s.data))
	}
	for i, o := range objs {
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	b.WriteString("trailer\n<< /Root 1 0 R >>\n%%EOF\n")
	return b.Bytes()
}

// "Secret Name" at x 100..166, baseline 700; "Public Line" at baseline 650.
const courierPageText = "BT /F1 10 Tf 100 700 Td (Secret Name) Tj 0 -50 Td (Public Line) Tj ET"

var secretNameBox = domain.PDFRedactionBox{Page: 1, X: 98, Y: 696, Width: 70, Height: 14}

func TestPDFRedactionBoxes_ASCII85FlateChain(t *testing.T) {
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	_, _ = zw.Write([]byte(courierPageText))
	_ = zw.Close()
	var a85 bytes.Buffer
	enc := ascii85.NewEncoder(&a85)
	_, _ = enc.Write(z.Bytes())
	_ = enc.Close()
	a85.WriteString("~>")

	src := buildCourierPagePDF([]struct{ extra, data string }{
		{"/Filter [/ASCII85Decode /FlateDecode] ", a85.String()},
	})
	out := processPDF(t, src, map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{secretNameBox},
	})
	text := pdfPlainText(t, out)
	if strings.Contains(text, "Secret") || strings.Contains(text, "Name") {
		t.Errorf("text under the box survived in an ASCII85+Flate stream: %q", text)
	}
	if !strings.Contains(text, "PublicLine") {
		t.Errorf("text outside the box was removed: %q", text)
	}
	if bytes.Contains(out, []byte("/ASCII85Decode")) {
		t.Error("rewritten stream still declares ASCII85Decode")
	}
}

// A page that shows the word "begincmap" is still page content.
func TestPDFRedactionBoxes_TextMentioningBegincmap(t *testing.T) {
	data := "BT /F1 10 Tf 100 700 Td (Secret Name) Tj 0 -50 Td (begincmap endcmap) Tj ET"
	src := buildCourierPagePDF([]struct{ extra, data string }{{"", data}})
	out := processPDF(t, src, map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{secretNameBox},
	})
	if text := pdfPlainText(t, out); strings.Contains(text, "Secret") {
		t.Errorf("stream mentioning begincmap was skipped: %q", text)
	}
}

// An empty stream first or last in /Contents must not drop the black boxes.
func TestPDFRedactionBoxes_EmptyEdgeStreamStillDrawsBoxes(t *testing.T) {
	src := buildCourierPagePDF([]struct{ extra, data string }{
		{"", ""}, {"", courierPageText}, {"", ""},
	})
	out := processPDF(t, src, map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{secretNameBox},
	})
	if text := pdfPlainText(t, out); strings.Contains(text, "Secret") {
		t.Errorf("text under the box survived: %q", text)
	}
	if !bytes.Contains(out, []byte("98.000 696.000 70.000 14.000 re f")) {
		t.Error("black box was not drawn")
	}
}

func TestIsCMapStream(t *testing.T) {
	cmap := "/CIDInit /ProcSet findresource begin 12 dict begin begincmap 1 begincodespacerange <00> <FF> endcodespacerange endcmap end end"
	if !isCMapStream([]byte(cmap)) {
		t.Error("CMap program not recognised")
	}
	if isCMapStream([]byte("BT (begincmap endcmap) Tj ET")) {
		t.Error("page content mistaken for a CMap")
	}
}

var reBlackRect = regexp.MustCompile(`q 0 0 0 rg ([-\d.]+) ([-\d.]+) ([-\d.]+) ([-\d.]+) re f Q`)

// blackRects returns the black boxes drawn in a PDF's streams.
func blackRects(t *testing.T, pdf []byte) []pdfRect {
	t.Helper()
	streams, err := extractAllStreamContents(pdf)
	if err != nil {
		t.Fatal(err)
	}
	var rects []pdfRect
	for _, m := range reBlackRect.FindAllStringSubmatch(streams, -1) {
		var v [4]float64
		for i := range v {
			v[i], _ = strconv.ParseFloat(m[i+1], 64)
		}
		rects = append(rects, pdfRect{v[0], v[1], v[0] + v[2], v[1] + v[3]})
	}
	return rects
}

// assertBlackedOut checks that every occurrence of each value in the page
// content of the one-page source PDF is gone from the text layer of out and
// lies under a black box there.
func assertBlackedOut(t *testing.T, src, out []byte, values ...string) {
	t.Helper()
	text := pdfPlainText(t, out)
	rects := blackRects(t, out)
	glyphs := pdfGlyphs(t, src)
	for _, v := range values {
		if strings.Contains(text, squash(v)) {
			t.Errorf("text layer still has %q", v)
		}
		runs := findTermRuns(glyphs, []string{v})
		if len(runs) == 0 {
			t.Errorf("%q is not in the source", v)
		}
		for _, run := range runs {
			for _, line := range runRects(glyphs, run) { // one per line, 1 pt of margin
				assertCovered(t, v, pdfRect{line.X + 1, line.Y + 1, line.X + line.W - 1, line.Y + line.H - 1}, rects)
			}
		}
	}
}

func assertCovered(t *testing.T, v string, span pdfRect, rects []pdfRect) {
	t.Helper()
	for _, r := range rects {
		if r.minX <= span.minX+0.5 && r.maxX >= span.maxX-0.5 && r.minY <= span.minY+0.5 && r.maxY >= span.maxY-0.5 {
			return
		}
	}
	t.Errorf("no black box over %q at %+v; boxes %+v", v, span, rects)
}

// Without the preview: the values Go finds are removed from the text layer
// and blacked out, although every line is split into runs of two fonts.
func TestPDFRedaction_NoBoxesSplitFonts(t *testing.T) {
	src := buildQuartzLikePDF(quartzLines)
	pages, err := ExtractPDFPageTexts(src)
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	for _, m := range detector.FindTextMatchesWithOptions(pages[0].Text, nil) {
		values = append(values, m.Value)
	}
	if len(values) < 4 {
		t.Fatalf("detector found too little: %q", values)
	}

	// As the processor calls it: the detected values as terms.
	assertBlackedOut(t, src, processPDF(t, src, map[string]interface{}{"redact_terms": values}), values...)
	// And with no options at all: the handler finds them itself.
	out := processPDF(t, src, nil)
	assertBlackedOut(t, src, out, values...)
	if text := pdfPlainText(t, out); !strings.Contains(text, "Датаподписания:") {
		t.Errorf("text around the values was removed:\n%s", text)
	}
}
