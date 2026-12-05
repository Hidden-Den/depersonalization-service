package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
)

func buildMinimalZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestReadLimited(t *testing.T) {
	exact, err := readLimited(strings.NewReader("12345"), 5, "test-entry")
	if err != nil || string(exact) != "12345" {
		t.Fatalf("expected exact read to succeed, got %q, err=%v", string(exact), err)
	}
	if _, err := readLimited(strings.NewReader("123456"), 5, "test-entry"); err == nil {
		t.Fatalf("expected error when input exceeds maxBytes")
	}
}

func TestArchiveEntrySizeLimits(t *testing.T) {
	origLimit := maxArchiveEntryBytes
	maxArchiveEntryBytes = 64
	defer func() { maxArchiveEntryBytes = origLimit }()

	largeXML := "<root>" + strings.Repeat("a", 100) + "</root>"
	ctx := context.Background()
	anon := anonymizer.New("salt")

	docxBytes := buildMinimalZip(t, map[string]string{"word/document.xml": largeXML})
	if _, _, _, _, _, err := NewDOCXHandler(anon).Inspect(bytes.NewReader(docxBytes), int64(len(docxBytes))); err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected DOCX Inspect size-limit error, got %v", err)
	}
	if _, err := NewDOCXHandler(anon).Process(ctx, bytes.NewReader(docxBytes), int64(len(docxBytes)), &bytes.Buffer{}, nil); err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected DOCX Process size-limit error, got %v", err)
	}
	if _, err := RestoreDOCX(ctx, bytes.NewReader(docxBytes), int64(len(docxBytes)), &bytes.Buffer{}, depmap.New("x.docx")); err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected RestoreDOCX size-limit error, got %v", err)
	}

	odtBytes := buildMinimalZip(t, map[string]string{"content.xml": largeXML})
	if _, _, _, _, _, err := NewODTHandler(anon).Inspect(bytes.NewReader(odtBytes), int64(len(odtBytes))); err == nil {
		t.Fatalf("expected ODT Inspect to reject oversized entry")
	}
	if _, err := NewODTHandler(anon).Process(ctx, bytes.NewReader(odtBytes), int64(len(odtBytes)), &bytes.Buffer{}, nil); err == nil {
		t.Fatalf("expected ODT Process to reject oversized entry")
	}
	if _, err := RestoreODT(ctx, bytes.NewReader(odtBytes), int64(len(odtBytes)), &bytes.Buffer{}, depmap.New("x.odt")); err == nil {
		t.Fatalf("expected RestoreODT to reject oversized entry")
	}

	odsBytes := buildMinimalZip(t, map[string]string{"content.xml": largeXML})
	zr, err := zip.NewReader(bytes.NewReader(odsBytes), int64(len(odsBytes)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	if _, err := readZipEntry(zr, "content.xml"); err == nil {
		t.Fatalf("expected ODS readZipEntry to reject oversized entry")
	}
}

func TestPDFInputSizeLimit(t *testing.T) {
	origLimit := maxPDFInputBytes
	maxPDFInputBytes = 16
	defer func() { maxPDFInputBytes = origLimit }()

	err := NewPDFHandler(anonymizer.New("salt")).Process(context.Background(), strings.NewReader("%PDF-1.4\n"+strings.Repeat("x", 32)), &bytes.Buffer{}, nil)
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected PDFHandler.Process size-limit error, got %v", err)
	}
}

func TestArchiveTotalXMLBudgetAndODTProtections(t *testing.T) {
	origTotal := maxArchiveTotalXMLBytes
	origMime := maxMimetypeEntryBytes
	origRepeat := maxODTSpaceRepeat
	maxArchiveTotalXMLBytes = 100
	maxMimetypeEntryBytes = 16
	maxODTSpaceRepeat = 32
	defer func() {
		maxArchiveTotalXMLBytes = origTotal
		maxMimetypeEntryBytes = origMime
		maxODTSpaceRepeat = origRepeat
	}()

	ctx := context.Background()
	anon := anonymizer.New("salt")

	// Cumulative DOCX XML budget across multiple entries (<64B each, >100B total)
	part := "<w:document><w:body><w:p><w:r><w:t>ok</w:t></w:r></w:p></w:body></w:document>"
	docxBytes := buildMinimalZip(t, map[string]string{
		"word/header1.xml": part,
		"word/header2.xml": part,
	})
	if _, err := NewDOCXHandler(anon).Process(ctx, bytes.NewReader(docxBytes), int64(len(docxBytes)), &bytes.Buffer{}, nil); err == nil {
		t.Fatalf("expected DOCX Process to reject cumulative XML exceeding budget")
	}

	// ODT text:s space expansion limit
	odtSpaceBomb := `<office:document-content><office:body><office:text><text:p><text:s text:c="9999"/></text:p></office:text></office:body></office:document-content>`
	if _, err := parseODTXML([]byte(odtSpaceBomb)); err == nil || !strings.Contains(err.Error(), "space expansion exceeds") {
		t.Fatalf("expected parseODTXML to reject oversized text:s expansion, got %v", err)
	}

	// ODT oversized mimetype rejected in Process and RestoreODT
	odtBadMime := buildMinimalZip(t, map[string]string{
		"mimetype":    strings.Repeat("x", 64),
		"content.xml": `<office:document-content><office:body><office:text><text:p>ok</text:p></office:text></office:body></office:document-content>`,
	})
	if _, err := NewODTHandler(anon).Process(ctx, bytes.NewReader(odtBadMime), int64(len(odtBadMime)), &bytes.Buffer{}, nil); err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected ODT Process to reject oversized mimetype, got %v", err)
	}
	if _, err := RestoreODT(ctx, bytes.NewReader(odtBadMime), int64(len(odtBadMime)), &bytes.Buffer{}, depmap.New("x.odt")); err == nil || !strings.Contains(err.Error(), "exceeds maximum allowed size") {
		t.Fatalf("expected RestoreODT to reject oversized mimetype, got %v", err)
	}
}
