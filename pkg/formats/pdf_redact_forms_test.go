package formats

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"dep_service/internal/domain"
)

// buildPDF writes the objects (dictionaries, or "dict\nstream\ndata" for
// streams without /Length) as objects 1..n; object 1 is the catalog.
func buildPDF(objs ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	for i, o := range objs {
		if dict, data, ok := strings.Cut(o, "\nstream\n"); ok {
			dict = strings.TrimSuffix(strings.TrimSpace(dict), ">>")
			o = fmt.Sprintf("%s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
		}
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	b.WriteString("trailer\n<< /Root 1 0 R >>\n%%EOF\n")
	return b.Bytes()
}

// pageTexts returns the text each page shows, forms drawn with Do included,
// without whitespace.
func pageTexts(t *testing.T, pdf []byte) []string {
	t.Helper()
	objects, _, err := parsePDF(pdf)
	if err != nil {
		t.Fatal(err)
	}
	objMap := make(map[int]*pdfObject)
	for i := range objects {
		objMap[objects[i].ID] = &objects[i]
	}
	fs := newPDFFontSet(objMap)
	fallback, _ := extractFontCMaps(objMap)
	var walk func(raw []byte, res []string, depth int, sb *strings.Builder)
	walk = func(raw []byte, res []string, depth int, sb *strings.Builder) {
		_, glyphs, placements := collectShowGlyphs(raw, &pdfStreamCtx{fonts: fs.fontsFor(res...), fontSet: fs, fallback: fallback, ctm: identityMatrix, toPage: identityMatrix})
		for _, g := range glyphs {
			sb.WriteString(g.text)
		}
		for _, pl := range placements {
			for i := len(res) - 1; i >= 0; i-- {
				if id, ok := fs.xobjectNames(res[i])[pl.name]; ok {
					if obj := objMap[id]; obj != nil && depth < 10 {
						data, _ := pdfInflate(obj)
						walk(data, append(res[:i+1:i+1], string(obj.DictHeader)), depth+1, sb)
					}
					break
				}
			}
		}
	}
	var out []string
	for _, p := range getPDFPageTree(pdf, objMap, objects) {
		var sb strings.Builder
		for _, id := range p.ContentRefs[:p.NumContents] {
			data, _ := pdfInflate(objMap[id])
			walk(data, []string{p.Res}, 0, &sb)
		}
		out = append(out, squash(sb.String()))
	}
	return out
}

const (
	courierFont = "<< /Type /Font /Subtype /Type1 /BaseFont /Courier >>"
	// "Secret Name" at (0, 0) and "Public Line" at (0, 100) of the form, Courier 10 pt.
	secretForm = "<< /Type /XObject /Subtype /Form /BBox [0 0 300 300] /Resources << /Font << /F1 3 0 R >> >> >>\nstream\nBT /F1 10 Tf 0 0 Td (Secret Name) Tj 0 100 Td (Public Line) Tj ET"
)

// A form drawn on two pages, a box over it only on the first: the second page
// keeps its text, the first loses it.
func TestPDFRedactionBoxes_FormOnTwoPages(t *testing.T) {
	src := buildPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [5 0 R 6 0 R] /Count 2 /Resources << /Font << /F1 3 0 R >> /XObject << /Fm0 4 0 R >> >> >>",
		courierFont,
		secretForm,
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 7 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 7 0 R >>",
		"<< >>\nstream\nq 1 0 0 1 100 500 cm /Fm0 Do Q",
	)
	out := processPDF(t, src, map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{{Page: 1, X: 98, Y: 496, Width: 70, Height: 14}},
	})
	texts := pageTexts(t, out)
	if len(texts) != 2 {
		t.Fatalf("want 2 pages, got %q", texts)
	}
	if strings.Contains(texts[0], "Secret") || !strings.Contains(texts[0], "PublicLine") {
		t.Errorf("page 1: want only the boxed text removed, got %q", texts[0])
	}
	if texts[1] != "SecretNamePublicLine" {
		t.Errorf("page 2 has no box and must keep its text, got %q", texts[1])
	}
}

// The same form drawn twice on a page, the box over the first copy only.
func TestPDFRedactionBoxes_FormTwiceOnPage(t *testing.T) {
	src := buildPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 >>",
		courierFont,
		secretForm,
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 6 0 R /Resources << /XObject << /Fm0 4 0 R >> >> >>",
		"<< >>\nstream\nq 1 0 0 1 100 500 cm /Fm0 Do Q q 1 0 0 1 300 500 cm /Fm0 Do Q",
	)
	box := domain.PDFRedactionBox{Page: 1, X: 98, Y: 496, Width: 70, Height: 14}
	out := processPDF(t, src, map[string]interface{}{"redaction_boxes": []domain.PDFRedactionBox{box}})
	if got := pageTexts(t, out)[0]; got != "PublicLineSecretNamePublicLine" {
		t.Errorf("want the first Secret Name removed and the second kept, got %q", got)
	}

	// The other way round: the box over the second copy.
	box.X = 298
	out = processPDF(t, src, map[string]interface{}{"redaction_boxes": []domain.PDFRedactionBox{box}})
	if got := pageTexts(t, out)[0]; got != "SecretNamePublicLinePublicLine" {
		t.Errorf("want the second Secret Name removed and the first kept, got %q", got)
	}
}

// Terms come out of every placement of a form without copying it.
func TestPDFRedactionTerms_FormOnTwoPagesNotCopied(t *testing.T) {
	src := buildPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [5 0 R 6 0 R] /Count 2 /Resources << /XObject << /Fm0 4 0 R >> >> >>",
		courierFont,
		secretForm,
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 7 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 8 0 R >>",
		"<< >>\nstream\nq 1 0 0 1 100 500 cm /Fm0 Do Q",
		"<< >>\nstream\nq 2 0 0 2 50 50 cm /Fm0 Do Q",
	)
	out := processPDF(t, src, map[string]interface{}{"redact_terms": []string{"Secret Name"}})
	for i, text := range pageTexts(t, out) {
		if text != "PublicLine" {
			t.Errorf("page %d: got %q", i+1, text)
		}
	}
	if bytes.Contains(out, []byte("_r1")) {
		t.Error("form copied although every placement gives the same result")
	}
	// The black box is drawn once, in the form's space, over "Secret Name"
	// (x 0..66, from 2 pt under the baseline to 8 pt above, 1 pt of margin).
	streams, _ := extractAllStreamContents(out)
	if n := strings.Count(streams, "re f"); n != 1 {
		t.Errorf("want one black box, got %d:\n%s", n, streams)
	}
	if !strings.Contains(streams, "q 0 0 0 rg -1.000 -3.000 68.000 12.000 re f Q") {
		t.Errorf("black box is not over Secret Name:\n%s", streams)
	}
}

// A form drawn by a form: the box is in page space, through both placements.
func TestPDFRedactionBoxes_NestedForm(t *testing.T) {
	src := buildPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [5 0 R] /Count 1 >>",
		courierFont,
		secretForm,
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 6 0 R /Resources << /XObject << /Outer 7 0 R >> >> >>",
		"<< >>\nstream\nq 1 0 0 1 100 50 cm /Outer Do Q",
		// The outer form scales by 2 and draws the inner one 10 units up.
		"<< /Type /XObject /Subtype /Form /BBox [0 0 595 842] /Matrix [2 0 0 2 0 0] /Resources << /XObject << /Inner 4 0 R >> >> >>\nstream\nq 1 0 0 1 0 10 cm /Inner Do Q",
	)
	// "Secret Name" on the page: x 100..232, baseline 50 + 2×10 = 70, 20 pt.
	out := processPDF(t, src, map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{{Page: 1, X: 98, Y: 64, Width: 136, Height: 24}},
	})
	if got := pageTexts(t, out)[0]; got != "PublicLine" {
		t.Errorf("want Secret Name removed through the nested form, got %q", got)
	}
}

// Times-Roman without /Widths: the glyphs are placed with the real Times
// widths, so a box over a word that follows narrow and wide letters removes
// that word and nothing else.
func TestPDFRedactionBoxes_TimesWithoutWidths(t *testing.T) {
	src := buildPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		"<< >>\nstream\nBT /F1 10 Tf 100 700 Td (iiiiiiii WWWWWWWW Secret) Tj ET",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Times-Roman /Encoding /WinAnsiEncoding >>",
	)
	// Times: i 278, space 250, W 944. "Secret" starts at 100 + (8×278 + 250 +
	// 8×944 + 250)/100 = 202.76 and is 30.54 wide (S 556, e 444, c 444, r 333, e 444, t 278).
	out := processPDF(t, src, map[string]interface{}{
		"redaction_boxes": []domain.PDFRedactionBox{{Page: 1, X: 202, Y: 697, Width: 32, Height: 12}},
	})
	if got := pageTexts(t, out)[0]; got != "iiiiiiiiWWWWWWWW" {
		t.Errorf("want only Secret removed, got %q", got)
	}
}

// A page without /Resources uses those of its parent, not a font of the same
// name that another page declares.
func TestPDFRedactionBoxes_InheritedResources(t *testing.T) {
	src := buildPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /Resources << /Font << /F1 5 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 6 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 6 0 R /Resources << /Font << /F1 7 0 R >> >> >>",
		courierFont,
		"<< >>\nstream\nBT /F1 10 Tf 100 700 Td (WWWWWWWW Secret) Tj ET",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>",
	)
	// Courier 10 pt: "Secret" at 100 + 9×6 = 154, 36 wide.
	box := domain.PDFRedactionBox{Page: 1, X: 153, Y: 697, Width: 38, Height: 12}
	for i := 0; i < 5; i++ { // the old document-wide lookup picked a font at random
		out := processPDF(t, src, map[string]interface{}{"redaction_boxes": []domain.PDFRedactionBox{box}})
		if got := pageTexts(t, out); got[0] != "WWWWWWWW" || got[1] != "WWWWWWWWSecret" {
			t.Fatalf("want Secret removed from page 1 only, got %q", got)
		}
	}
}

func TestStandardFontNames(t *testing.T) {
	for base, want := range map[string]string{
		"Helvetica":                           "Helvetica",
		"Helvetica-BoldOblique":               "Helvetica-Bold",
		"ArialMT":                             "Helvetica",
		"Arial-BoldMT":                        "Helvetica-Bold",
		"Arial,Bold":                          "Helvetica-Bold",
		"ABCDEF+TimesNewRomanPS-BoldItalicMT": "Times-BoldItalic",
		"TimesNewRomanPSMT":                   "Times-Roman",
		"Times-Italic":                        "Times-Italic",
		"Symbol":                              "Symbol",
		"ArialNarrow":                         "",
		"Arial-Black":                         "",
		"HelveticaNeue":                       "",
		"Helvetica-Narrow":                    "",
		"TimesTen-Roman":                      "",
	} {
		if got, _ := standardFont(base); got != want {
			t.Errorf("standardFont(%q) = %q, want %q", base, got, want)
		}
	}
	if _, mono := standardFont("CourierNewPS-BoldMT"); !mono {
		t.Error("Courier New is not monospaced")
	}
}

// The widths follow the font's encoding and its /Differences.
func TestStandardFontEncodings(t *testing.T) {
	cases := []struct {
		dict string
		code byte
		want uint16
	}{
		{"/BaseFont /Times-Roman", 'W', 944},
		{"/BaseFont /Times-Roman", 0x8E, 0},                               // not in StandardEncoding
		{"/BaseFont /Times-Roman", 0xE9, 722},                             // Oslash in StandardEncoding
		{"/BaseFont /Times-Roman /Encoding /WinAnsiEncoding", 0xE9, 444},  // eacute
		{"/BaseFont /Times-Roman /Encoding /MacRomanEncoding", 0x8E, 444}, // eacute
		{"/BaseFont /Times-Roman /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [ 65 /W /i 200/eacute ] >>", 'A', 944},
		{"/BaseFont /Times-Roman /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [ 65 /W /i 200/eacute ] >>", 'B', 278},
		{"/BaseFont /Times-Roman /Encoding << /BaseEncoding /WinAnsiEncoding /Differences [ 65 /W /i 200/eacute ] >>", 200, 444},
		{"/BaseFont /Symbol /Encoding /WinAnsiEncoding", 'a', 631}, // alpha: Symbol keeps its own encoding
	}
	for _, c := range cases {
		name, _ := standardFont(reBaseFont.FindStringSubmatch(c.dict)[1])
		w, _ := stdWidthsByCode(name, c.dict)
		if w[c.code] != c.want {
			t.Errorf("%s: code %d width %d, want %d", c.dict, c.code, w[c.code], c.want)
		}
	}
}
