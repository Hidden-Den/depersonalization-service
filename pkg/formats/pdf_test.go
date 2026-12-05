package formats

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
)

// buildTestPDF constructs a syntactically valid PDF with the provided content stream.
func buildTestPDF(contentStream string, compress bool) []byte {
	var streamBytes []byte
	filterStr := ""
	if compress {
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		_, _ = zw.Write([]byte(contentStream))
		_ = zw.Close()
		streamBytes = buf.Bytes()
		filterStr = "\n  /Filter /FlateDecode"
	} else {
		streamBytes = []byte(contentStream)
	}

	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")

	offsets := make([]int, 6)

	// 1 0 obj: Catalog
	offsets[1] = b.Len()
	b.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")

	// 2 0 obj: Pages
	offsets[2] = b.Len()
	b.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")

	// 3 0 obj: Page
	offsets[3] = b.Len()
	b.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>\nendobj\n")

	// 4 0 obj: Contents stream
	offsets[4] = b.Len()
	fmt.Fprintf(&b, "4 0 obj\n<< /Length %d%s >>\nstream\n", len(streamBytes), filterStr)
	b.Write(streamBytes)
	b.WriteString("\nendstream\nendobj\n")

	// 5 0 obj: Font
	offsets[5] = b.Len()
	b.WriteString("5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n")

	// xref table
	startXref := b.Len()
	b.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&b, "%010d 00000 n \n", offsets[i])
	}

	// trailer
	b.WriteString("trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n")
	fmt.Fprintf(&b, "%d\n%%%%EOF\n", startXref)

	return b.Bytes()
}

// extractAllStreamContents decompresses and extracts all stream data from a PDF byte slice.
func extractAllStreamContents(pdfData []byte) (string, error) {
	var combined strings.Builder
	idx := 0
	for {
		streamTag := []byte("stream")
		sPos := bytes.Index(pdfData[idx:], streamTag)
		if sPos == -1 {
			break
		}
		streamStart := idx + sPos + len(streamTag)
		// Skip \r\n or \n
		if streamStart < len(pdfData) && pdfData[streamStart] == '\r' {
			streamStart++
		}
		if streamStart < len(pdfData) && pdfData[streamStart] == '\n' {
			streamStart++
		}

		endstreamTag := []byte("endstream")
		ePos := bytes.Index(pdfData[streamStart:], endstreamTag)
		if ePos == -1 {
			break
		}
		streamEnd := streamStart + ePos
		// Trim trailing \r or \n
		rawStream := bytes.TrimRight(pdfData[streamStart:streamEnd], "\r\n")

		// Try decompressing with zlib
		zr, err := zlib.NewReader(bytes.NewReader(rawStream))
		if err == nil {
			decompressed, err := io.ReadAll(zr)
			_ = zr.Close()
			if err == nil {
				combined.Write(decompressed)
				combined.WriteString("\n")
				idx = streamEnd + len(endstreamTag)
				continue
			}
		}

		// Otherwise raw uncompressed
		combined.Write(rawStream)
		combined.WriteString("\n")
		idx = streamEnd + len(endstreamTag)
	}

	return combined.String(), nil
}

func TestPDFHandler_SupportedExtensions(t *testing.T) {
	anon := anonymizer.New("test-salt")
	h := NewPDFHandler(anon)
	exts := h.SupportedExtensions()
	if len(exts) == 0 {
		t.Fatal("expected at least one supported extension")
	}
	found := false
	for _, ext := range exts {
		if ext == ".pdf" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected .pdf in supported extensions, got %v", exts)
	}
}

func TestPDFHandler_Process_BlackoutRedaction(t *testing.T) {
	anon := anonymizer.New("test-salt-pdf")
	h := NewPDFHandler(anon)

	rawContent := `BT
/F1 12 Tf
72 700 Td
(Сотрудник: Иванов Иван Иванович) Tj
0 -20 Td
(СНИЛС: 112-233-445 95) Tj
0 -20 Td
(Паспорт: 4510 123890) Tj
0 -20 Td
(ИНН: 500100732259) Tj
0 -20 Td
(Телефон: +7 (999) 123-45-67) Tj
ET`

	inputPDF := buildTestPDF(rawContent, false)

	var out bytes.Buffer
	err := h.Process(context.Background(), bytes.NewReader(inputPDF), &out, nil)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	outputPDF := out.Bytes()
	if !bytes.HasPrefix(outputPDF, []byte("%PDF-")) {
		t.Fatal("output does not have valid PDF header")
	}

	extractedStreams, err := extractAllStreamContents(outputPDF)
	if err != nil {
		t.Fatalf("failed to extract streams from output: %v", err)
	}

	// 1. Sensitive text must be physically absent from output
	sensitiveStrings := []string{
		"112-233-445 95",
		"4510 123890",
		"500100732259",
		"+7 (999) 123-45-67",
		"Иванов Иван Иванович",
	}

	for _, s := range sensitiveStrings {
		if strings.Contains(extractedStreams, s) {
			t.Errorf("sensitive string %q is still physically present in PDF content stream!", s)
		}
		if bytes.Contains(outputPDF, []byte(s)) {
			t.Errorf("sensitive string %q is physically present in output PDF bytes!", s)
		}
	}

	// 2. A black box covers each removed value; no marker text is added.
	assertBlackedOut(t, inputPDF, outputPDF, sensitiveStrings...)
	if strings.Contains(extractedStreams, BlackoutMarker) {
		t.Errorf("marker text written into the PDF: %s", extractedStreams)
	}
	// 3. The labels stay.
	if text := pdfPlainText(t, outputPDF); !strings.Contains(text, "СНИЛС:") || !strings.Contains(text, "Телефон:") {
		t.Errorf("labels were removed: %s", text)
	}
}

func TestPDFHandler_Process_FlateCompressed(t *testing.T) {
	anon := anonymizer.New("test-salt-pdf-compressed")
	h := NewPDFHandler(anon)

	rawContent := `BT
/F1 14 Tf
100 750 Td
(Клиент: Смирнова Ольга Алексеевна) Tj
0 -25 Td
(СНИЛС: 112-233-445 95) Tj
0 -25 Td
(Паспорт РФ: 45 10 123890) Tj
ET`

	inputPDF := buildTestPDF(rawContent, true)

	var out bytes.Buffer
	err := h.Process(context.Background(), bytes.NewReader(inputPDF), &out, nil)
	if err != nil {
		t.Fatalf("Process failed on compressed PDF: %v", err)
	}

	outputPDF := out.Bytes()
	extractedStreams, err := extractAllStreamContents(outputPDF)
	if err != nil {
		t.Fatalf("failed to extract streams: %v", err)
	}

	for _, s := range []string{"112-233-445 95", "45 10 123890", "Смирнова Ольга Алексеевна"} {
		if strings.Contains(extractedStreams, s) {
			t.Errorf("sensitive string %q found in compressed output stream!", s)
		}
		if bytes.Contains(outputPDF, []byte(s)) {
			t.Errorf("sensitive string %q found in raw output PDF bytes!", s)
		}
	}

	assertBlackedOut(t, inputPDF, outputPDF, "112-233-445 95", "45 10 123890", "Смирнова Ольга Алексеевна")
}

func TestPDFHandler_Process_TJOperator(t *testing.T) {
	anon := anonymizer.New("test-salt-tj")
	h := NewPDFHandler(anon)

	rawContent := `BT
/F1 12 Tf
50 600 Td
[(Номер СНИЛС: ) 10 (112-233-445 95)] TJ
0 -20 Td
[(Серия и номер: ) 10 (4510 123890)] TJ
ET`

	inputPDF := buildTestPDF(rawContent, false)

	var out bytes.Buffer
	err := h.Process(context.Background(), bytes.NewReader(inputPDF), &out, nil)
	if err != nil {
		t.Fatalf("Process failed with TJ operator: %v", err)
	}

	extractedStreams, err := extractAllStreamContents(out.Bytes())
	if err != nil {
		t.Fatalf("failed to extract streams: %v", err)
	}

	for _, s := range []string{"112-233-445 95", "4510 123890"} {
		if strings.Contains(extractedStreams, s) {
			t.Errorf("sensitive string %q found in TJ output stream!", s)
		}
	}
	if !strings.Contains(extractedStreams, "0 0 0 rg") || !strings.Contains(extractedStreams, "re f") {
		t.Errorf("blackout rectangle operator missing from TJ output streams")
	}
}

func TestPDFHandler_Process_CustomRedactTerms(t *testing.T) {
	anon := anonymizer.New("test-salt-custom")
	h := NewPDFHandler(anon)

	rawContent := `BT
/F1 12 Tf
72 700 Td
(Договор с ООО Альфа-Банк по проекту ПроектДельта) Tj
ET`

	inputPDF := buildTestPDF(rawContent, false)

	opts := map[string]interface{}{
		"redact_terms": []string{"ООО Альфа-Банк", "ПроектДельта"},
	}

	var out bytes.Buffer
	err := h.Process(context.Background(), bytes.NewReader(inputPDF), &out, opts)
	if err != nil {
		t.Fatalf("Process failed with custom terms: %v", err)
	}

	extracted, err := extractAllStreamContents(out.Bytes())
	if err != nil {
		t.Fatalf("failed to extract streams: %v", err)
	}

	if strings.Contains(extracted, "ООО Альфа-Банк") {
		t.Errorf("custom term 'ООО Альфа-Банк' still present in stream!")
	}
	if strings.Contains(extracted, "ПроектДельта") {
		t.Errorf("custom term 'ПроектДельта' still present in stream!")
	}
	if strings.Contains(extracted, BlackoutMarker) {
		t.Errorf("marker text written into the PDF instead of a black box")
	}
	assertBlackedOut(t, inputPDF, out.Bytes(), "ООО Альфа-Банк", "ПроектДельта")
	if text := pdfPlainText(t, out.Bytes()); !strings.Contains(text, "Договорс") || !strings.Contains(text, "попроекту") {
		t.Errorf("text around the terms was removed: %s", text)
	}
}

// PDF redaction does not depend on the anonymizer.
func TestPDFHandler_NilAnonymizer(t *testing.T) {
	h := &PDFHandler{Anon: nil}
	inputPDF := buildTestPDF("BT\n/F1 12 Tf\n72 700 Td\n(Иванов Иван Иванович) Tj\nET", false)
	var out bytes.Buffer
	if err := h.Process(context.Background(), bytes.NewReader(inputPDF), &out, nil); err != nil {
		t.Fatalf("expected PDF processing without anonymizer, got %v", err)
	}
	if err := h.Process(context.Background(), strings.NewReader("dummy"), io.Discard, nil); err == nil {
		t.Fatal("expected error for non-PDF input, got nil")
	}
}

func TestPDFHandler_InvalidPDF(t *testing.T) {
	anon := anonymizer.New("salt")
	h := NewPDFHandler(anon)
	err := h.Process(context.Background(), strings.NewReader("Not a PDF file"), io.Discard, nil)
	if err == nil {
		t.Fatal("expected error for non-PDF input, got nil")
	}
}

func TestPDFHandler_ContextCancellation(t *testing.T) {
	anon := anonymizer.New("salt")
	h := NewPDFHandler(anon)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	inputPDF := buildTestPDF(`BT /F1 12 Tf 72 700 Td (test) Tj ET`, false)
	err := h.Process(ctx, bytes.NewReader(inputPDF), io.Discard, nil)
	if err == nil {
		t.Fatal("expected context error, got nil")
	}
}

func TestPDFHandler_TimeoutDuringProcessing(t *testing.T) {
	anon := anonymizer.New("salt")
	h := NewPDFHandler(anon)

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
	defer cancel()
	time.Sleep(2 * time.Millisecond)

	inputPDF := buildTestPDF(`BT /F1 12 Tf 72 700 Td (test) Tj ET`, false)
	err := h.Process(ctx, bytes.NewReader(inputPDF), io.Discard, nil)
	if err == nil {
		t.Fatal("expected context timeout error, got nil")
	}
}

func TestPDFHandler_Process_UnprefixedCyrillicFIO(t *testing.T) {
	anon := anonymizer.New("test-salt-fio-unprefixed")
	h := NewPDFHandler(anon)

	// Test names without any role prefixes like "Сотрудник:" or "ФИО:"
	rawContent := `BT
/F1 12 Tf
72 700 Td
(Иванов Иван Иванович) Tj
0 -20 Td
(Петрова Анна Сергеевна) Tj
0 -20 Td
(Сидоров-Михайлов Алексей Дмитриевич) Tj
ET`

	inputPDF := buildTestPDF(rawContent, false)

	var out bytes.Buffer
	err := h.Process(context.Background(), bytes.NewReader(inputPDF), &out, nil)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	extractedStreams, err := extractAllStreamContents(out.Bytes())
	if err != nil {
		t.Fatalf("failed to extract streams: %v", err)
	}

	unprefixedNames := []string{
		"Иванов Иван Иванович",
		"Петрова Анна Сергеевна",
		"Сидоров-Михайлов Алексей Дмитриевич",
	}

	for _, name := range unprefixedNames {
		if strings.Contains(extractedStreams, name) {
			t.Errorf("unprefixed Cyrillic name %q is still present in stream!", name)
		}
		if bytes.Contains(out.Bytes(), []byte(name)) {
			t.Errorf("unprefixed Cyrillic name %q is still present in output PDF bytes!", name)
		}
	}

	assertBlackedOut(t, inputPDF, out.Bytes(), unprefixedNames...)
}

func TestPDFHandler_SkipNonContentStreams(t *testing.T) {
	anon := anonymizer.New("salt")
	h := NewPDFHandler(anon)

	// Construct a PDF that has a non-content stream with /Subtype /Image
	imageStream := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x0A} // Ends with 0x0A
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	b.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	b.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	b.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R >>\nendobj\n")
	b.WriteString("4 0 obj\n<< /Length 38 >>\nstream\nBT /F1 12 Tf 72 700 Td (Clean text) Tj ET\nendstream\nendobj\n")
	fmt.Fprintf(&b, "5 0 obj\n<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /Length %d >>\nstream\n", len(imageStream))
	b.Write(imageStream)
	b.WriteString("\nendstream\nendobj\n")
	b.WriteString("xref\n0 6\n0000000000 65535 f \n")
	b.WriteString("trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n500\n%%EOF\n")

	var out bytes.Buffer
	err := h.Process(context.Background(), bytes.NewReader(b.Bytes()), &out, nil)
	if err != nil {
		t.Fatalf("Process failed on PDF with image stream: %v", err)
	}

	// Verify image stream binary bytes were not corrupted or truncated
	if !bytes.Contains(out.Bytes(), imageStream) {
		t.Errorf("image stream binary bytes were modified or corrupted!")
	}
}

func TestPDFHandler_RealFormaTipovogoDogovora(t *testing.T) {
	pdfPath := "../../forma_tipovogo_dogovora_vyezdnoe_obsluzhivanie.pdf"
	data, err := os.ReadFile(pdfPath)
	if err != nil {
		t.Skipf("File not found: %v", err)
	}

	// 1. Raw text and page count extraction test
	pageCount, rawText, err := extractPDFRawTextAndPageCount(data)
	if err != nil {
		t.Fatalf("extractPDFRawTextAndPageCount failed: %v", err)
	}
	if pageCount != 5 {
		t.Errorf("expected 5 pages, got %d", pageCount)
	}
	if len(rawText) == 0 {
		t.Fatalf("expected non-empty text")
	}
	t.Logf("rawText len=%d, first 500 chars: %s", len(rawText), rawText[:min(len(rawText), 500)])
	if !strings.Contains(rawText, "ДОГОВОР") && !strings.Contains(rawText, "договор") && !strings.Contains(rawText, "Заказчик") {
		t.Errorf("expected contract text in rawText")
	}

	anon := anonymizer.New("test-salt-real")
	h := NewPDFHandler(anon)

	var out bytes.Buffer
	options := map[string]interface{}{
		"redact_terms": []string{"Соляника Юрия Яковлевича", "7705401340", "4050181044030200"},
	}
	err = h.Process(context.Background(), bytes.NewReader(data), &out, options)
	if err != nil {
		t.Fatalf("Process failed on real PDF: %v", err)
	}

	outBytes := out.Bytes()
	extractedStreams, err := extractAllStreamContents(outBytes)
	if err != nil {
		t.Fatalf("failed to extract streams: %v", err)
	}

	if !strings.Contains(extractedStreams, "re f") {
		t.Errorf("expected blackout rectangles 're f' in redacted PDF stream output")
	}

	for _, s := range []string{"7705401340", "4050181044030200"} {
		if strings.Contains(extractedStreams, s) {
			t.Errorf("sensitive term %q still present in stream contents", s)
		}
	}
}

func TestPDFHandler_ExactRedactionBoxes(t *testing.T) {
	anon := anonymizer.New("test-salt")
	h := NewPDFHandler(anon)

	rawPDF := buildTestPDF("BT /F1 12 Tf 100 200 Td (Secret Employee) Tj ET", false)

	boxes := []domain.PDFRedactionBox{
		{Page: 1, X: 95.5, Y: 195.0, Width: 110.0, Height: 18.0},
	}

	var out bytes.Buffer
	options := map[string]interface{}{
		"redaction_boxes": boxes,
	}

	err := h.Process(context.Background(), bytes.NewReader(rawPDF), &out, options)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	outBytes := out.Bytes()
	streams, err := extractAllStreamContents(outBytes)
	if err != nil {
		t.Fatalf("extractAllStreamContents failed: %v", err)
	}

	expectedCmd := "95.500 195.000 110.000 18.000 re f"
	if !strings.Contains(streams, expectedCmd) {
		t.Errorf("expected stream to contain %q, got:\n%s", expectedCmd, streams)
	}
}

func TestPDFHandler_ExactRedactionBoxes_DoesNotBlindlyRedactUncheckedText(t *testing.T) {
	anon := anonymizer.New("test-salt")
	h := NewPDFHandler(anon)

	// Stream contains a phone number and an employee name
	rawPDF := buildTestPDF("BT /F1 12 Tf 100 200 Td (+7 999 123-45-67) Tj 100 180 Td (Иванов Иван Иванович) Tj ET", false)

	// User only approved redaction box for the phone number
	boxes := []domain.PDFRedactionBox{
		{Page: 1, X: 95.0, Y: 195.0, Width: 120.0, Height: 18.0},
	}

	var out bytes.Buffer
	options := map[string]interface{}{
		"redaction_boxes": boxes,
	}

	err := h.Process(context.Background(), bytes.NewReader(rawPDF), &out, options)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	outBytes := out.Bytes()
	streams, err := extractAllStreamContents(outBytes)
	if err != nil {
		t.Fatalf("extractAllStreamContents failed: %v", err)
	}

	// 1. Approved box must be added
	expectedCmd := "95.000 195.000 120.000 18.000 re f"
	if !strings.Contains(streams, expectedCmd) {
		t.Errorf("expected stream to contain approved box %q, got:\n%s", expectedCmd, streams)
	}

	// 2. Unchecked FIO must NOT have been blacked out or replaced with [ ПДн СКРЫТО ]
	if strings.Contains(streams, "[ ПДн СКРЫТО ]") {
		t.Errorf("expected stream NOT to contain automatic blackout marker, but got:\n%s", streams)
	}
	if !strings.Contains(streams, "Иванов Иван Иванович") {
		t.Errorf("expected original text 'Иванов Иван Иванович' to remain in stream when unchecked, got:\n%s", streams)
	}
}

func TestPDFHandler_RedactionBoxes_ActuallyErasesTextUnderBox(t *testing.T) {
	data, err := os.ReadFile("../../forma_tipovogo_dogovora_vyezdnoe_obsluzhivanie.pdf")
	if err != nil {
		t.Skip("sample pdf not present, skipping")
	}

	anon := anonymizer.New("salt")
	h := NewPDFHandler(anon)

	// User approved box for "Соляника Юрия Яковлевича" on Page 1
	// Bounding box: x=199.957, y=663.86, w=175.958, h=16.96
	boxes := []domain.PDFRedactionBox{
		{
			Page:   1,
			X:      199.95696,
			Y:      663.86,
			Width:  175.95792,
			Height: 16.96,
		},
	}
	terms := []string{
		"Соляника Юрия Яковлевича",
	}

	var out bytes.Buffer
	options := map[string]interface{}{
		"redaction_boxes": boxes,
		"redact_terms":    terms,
	}

	err = h.Process(context.Background(), bytes.NewReader(data), &out, options)
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	outBytes := out.Bytes()
	streams, err := extractAllStreamContents(outBytes)
	if err != nil {
		t.Fatalf("extractAllStreamContents failed: %v", err)
	}
	if !strings.Contains(streams, "199.957 663.860 175.958 16.960 re f") {
		t.Errorf("blackout rectangle not found in stream")
	}

	// The underlying text MUST NOT be extractable!
	_, rawText, err := extractPDFRawTextAndPageCount(outBytes)
	if err != nil {
		t.Fatalf("extractPDFRawTextAndPageCount failed: %v", err)
	}
	if strings.Contains(rawText, "Соляник") || strings.Contains(rawText, "Яковлев") {
		t.Errorf("CRITICAL SECURITY DEFECT: redacted text 'Соляника Юрия Яковлевича' is still extractable from PDF!")
	}
}

func TestPDFHandler_IncrementalUpdatesDeduplicateObjects(t *testing.T) {
	base := buildTestPDF("BT /F1 12 Tf 72 720 Td (test1@old.ru) Tj ET", false)
	newStream := "BT /F1 12 Tf 72 720 Td (NEW_REV_MARKER test2@new.ru) Tj ET"

	var inc bytes.Buffer
	inc.Write(base)
	obj4Off := inc.Len()
	fmt.Fprintf(&inc, "4 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(newStream), newStream)
	xrefOff := inc.Len()
	fmt.Fprintf(&inc, "xref\n4 1\n%010d 00000 n \ntrailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", obj4Off, xrefOff)

	h := NewPDFHandler(anonymizer.New("salt"))
	var out bytes.Buffer
	if err := h.Process(context.Background(), bytes.NewReader(inc.Bytes()), &out, nil); err != nil {
		t.Fatalf("Process failed: %v", err)
	}

	outBytes := out.Bytes()
	if count := bytes.Count(outBytes, []byte("4 0 obj")); count != 1 {
		t.Fatalf("expected exactly 1 revision of object 4, got %d", count)
	}
	if !bytes.Contains(outBytes, []byte("NEW_REV_MARKER")) {
		t.Fatalf("expected replacement stream marker NEW_REV_MARKER in output PDF")
	}
	if bytes.Contains(outBytes, []byte("test1@old.ru")) || bytes.Contains(outBytes, []byte("test2@new.ru")) {
		t.Fatalf("incremental-update PII leaked into output PDF")
	}
}

func TestPDFHandler_IncrementalUpdateFreedObjectOmitted(t *testing.T) {
	base := buildTestPDF("BT /F1 12 Tf 72 720 Td (keep@ok.ru) Tj ET", false)
	var inc bytes.Buffer
	inc.Write(base)
	// Add object 6 with PII, then free it in the incremental xref.
	fmt.Fprintf(&inc, "6 0 obj\n<< /Length 38 >>\nstream\nBT (freed_secret@old.ru) Tj ET\nendstream\nendobj\n")
	xrefOff := inc.Len()
	fmt.Fprintf(&inc, "xref\n6 1\n0000000000 65535 f \ntrailer\n<< /Size 7 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOff)

	h := NewPDFHandler(anonymizer.New("salt"))
	var out bytes.Buffer
	if err := h.Process(context.Background(), bytes.NewReader(inc.Bytes()), &out, nil); err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if bytes.Contains(out.Bytes(), []byte("freed_secret@old.ru")) || bytes.Contains(out.Bytes(), []byte("6 0 obj")) {
		t.Fatalf("freed object from incremental update leaked into output PDF")
	}
}

func TestWritePDF_PreservesGenerationNumbersInXref(t *testing.T) {
	objs := []pdfObject{
		{ID: 1, Gen: 0, DictHeader: []byte("<< /Type /Catalog /Pages 2 0 R >>")},
		{ID: 2, Gen: 3, DictHeader: []byte("<< /Type /Pages /Count 0 >>")},
	}
	var out bytes.Buffer
	if err := writePDF(&out, objs, "1 0 R"); err != nil {
		t.Fatalf("writePDF failed: %v", err)
	}
	if !bytes.Contains(out.Bytes(), []byte(" 00003 n \n")) {
		t.Fatalf("expected generation 00003 in xref table, got:\n%s", out.String())
	}
}

func TestParseCMapStream_RejectsHugeAndInvertedRanges(t *testing.T) {
	cmap := []byte(`begincmap
1 beginbfrange
<00000000> <FFFFFFFF> <0000>
<0010> <0005> <0041>
<0020> <0021> [<0041> <0042>]
<0030> <0025> [<0043>]
endbfrange
endcmap`)
	parsed := parseCMapStream(cmap)
	if len(parsed.mapping) != 2 || parsed.mapping[0x20] != "A" || parsed.mapping[0x21] != "B" {
		t.Fatalf("unexpected CMap mapping: %#v", parsed.mapping)
	}
}

func TestPDFInflate_RejectsOversizedStream(t *testing.T) {
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	chunk := make([]byte, 1024*1024)
	for i := 0; i < 65; i++ {
		if _, err := zw.Write(chunk); err != nil {
			t.Fatalf("zlib write failed: %v", err)
		}
	}
	_ = zw.Close()

	obj := &pdfObject{
		ID:         10,
		DictHeader: []byte("<< /Filter /FlateDecode >>"),
		StreamData: zbuf.Bytes(),
		HasStream:  true,
		Compressed: true,
	}
	if _, ok, err := pdfInflateChecked(obj); ok || err == nil {
		t.Fatalf("expected pdfInflateChecked to reject Flate stream exceeding %d bytes", maxPDFStreamDecompressed)
	}

	// Oversized ASCII85 stream (each "z" decodes to 4 zero bytes; 17M "z" -> 68 MB decoded).
	a85Obj := &pdfObject{
		ID:         11,
		DictHeader: []byte("<< /Filter /ASCII85Decode >>"),
		StreamData: bytes.Repeat([]byte("z"), 17*1024*1024),
		HasStream:  true,
	}
	if _, ok, err := pdfInflateChecked(a85Obj); ok || err == nil {
		t.Fatalf("expected pdfInflateChecked to reject oversized ASCII85 stream")
	}

	// Oversized ASCIIHex stream (> 128M hex digits -> > 64 MB decoded).
	hexObj := &pdfObject{
		ID:         12,
		DictHeader: []byte("<< /Filter /ASCIIHexDecode >>"),
		StreamData: bytes.Repeat([]byte("00"), maxPDFStreamDecompressed+1),
		HasStream:  true,
	}
	if _, ok, err := pdfInflateChecked(hexObj); ok || err == nil {
		t.Fatalf("expected pdfInflateChecked to reject oversized ASCIIHex stream")
	}

	// PDFHandler.Process must fail instead of silently skipping an oversized FlateDecode content stream.
	var bigPDF bytes.Buffer
	bigPDF.WriteString("%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	bigPDF.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	bigPDF.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R >>\nendobj\n")
	fmt.Fprintf(&bigPDF, "4 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", zbuf.Len())
	bigPDF.Write(zbuf.Bytes())
	bigPDF.WriteString("\nendstream\nendobj\ntrailer\n<< /Size 5 /Root 1 0 R >>\n%%EOF\n")

	h := NewPDFHandler(anonymizer.New("salt"))
	var out bytes.Buffer
	if err := h.Process(context.Background(), bytes.NewReader(bigPDF.Bytes()), &out, nil); err == nil {
		t.Fatalf("expected PDFHandler.Process to reject oversized FlateDecode stream")
	}
}
