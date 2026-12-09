package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
)

const docxThumbContentTypes = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
 <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
 <Default Extension="xml" ContentType="application/xml"/>
 <Default Extension="jpeg" ContentType="image/jpeg"/>
 <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
 <Override PartName="/docProps/thumbnail.emf" ContentType="image/x-emf"/>
</Types>`

const docxThumbRootRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
 <Relationship Id="rId3" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/thumbnail" Target="docProps/thumbnail.jpeg"/>
 <Relationship Id="rId4" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/thumbnail" Target="/docProps/thumbnail.emf"/>
 <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`

const docxThumbDocument = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
 <w:body><w:p><w:r><w:t>Договор с клиентом.</w:t></w:r></w:p></w:body>
</w:document>`

func buildZip(t *testing.T, entries [][2]string) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatalf("create %s: %v", e[0], err)
		}
		if _, err := w.Write([]byte(e[1])); err != nil {
			t.Fatalf("write %s: %v", e[0], err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// The DOCX thumbnail is a render of the first page: it goes, with its
// relationship and content type, so the package stays consistent.
func TestWRK204_DOCXThumbnailRemoved(t *testing.T) {
	raw := buildZip(t, [][2]string{
		{"[Content_Types].xml", docxThumbContentTypes},
		{"_rels/.rels", docxThumbRootRels},
		{"word/document.xml", docxThumbDocument},
		{"docProps/thumbnail.jpeg", "JPEG Иванов Иван Иванович"},
		{"docProps/thumbnail.emf", "EMF Иванов Иван Иванович"},
	})
	var out bytes.Buffer
	if _, err := NewDOCXHandler(anonymizer.New("wrk204")).Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil); err != nil {
		t.Fatalf("Process: %v", err)
	}
	entries := odfEntries(t, out.Bytes())
	assertNoLeak(t, entries, "Иванов", "thumbnail")
	assertWellFormedXML(t, entries)
	if !strings.Contains(entries["_rels/.rels"], `Target="word/document.xml"`) {
		t.Errorf("officeDocument relationship lost: %s", entries["_rels/.rels"])
	}
	if !strings.Contains(entries["[Content_Types].xml"], `PartName="/word/document.xml"`) {
		t.Errorf("document content type lost: %s", entries["[Content_Types].xml"])
	}
}

const odfTestSettingsXML = `<?xml version="1.0" encoding="UTF-8"?>
<office:document-settings xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:config="urn:oasis:names:tc:opendocument:xmlns:config:1.0">
 <office:settings>
  <config:config-item-set config:name="ooo:configuration-settings">
   <config:config-item config:name="PrinterName" config:type="string">HP-Ivanov-Office</config:config-item>
   <config:config-item config:name="PrintFaxName" config:type="string">Fax-Ivanov</config:config-item>
   <config:config-item config:name="PrinterSetup" config:type="base64Binary">SVZBTk9WLVBSSU5URVI=</config:config-item>
   <config:config-item config:name="CurrentDatabaseDataSource" config:type="string">/home/ivanov/clients.odb</config:config-item>
   <config:config-item config:name="CurrentDatabaseCommand" config:type="string">SELECT * FROM clients_ivanov</config:config-item>
   <config:config-item config:name="LoadReadonly" config:type="boolean">false</config:config-item>
  </config:config-item-set>
 </office:settings>
</office:document-settings>`

func assertSettingsCleaned(t *testing.T, entries map[string]string) {
	t.Helper()
	assertNoLeak(t, entries, "Ivanov", "ivanov", "SVZBTk9W")
	if !strings.Contains(entries["settings.xml"], `config:name="LoadReadonly" config:type="boolean">false<`) {
		t.Errorf("other settings must stay: %s", entries["settings.xml"])
	}
}

func TestWRK204_ODTSettingsCleaned(t *testing.T) {
	raw := buildODFArchiveWith(t, "application/vnd.oasis.opendocument.text", odtHiddenContentXML,
		map[string]string{"settings.xml": odfTestSettingsXML})
	var out bytes.Buffer
	if _, err := NewODTHandler(anonymizer.New("wrk204")).Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil); err != nil {
		t.Fatalf("Process: %v", err)
	}
	entries := odfEntries(t, out.Bytes())
	assertSettingsCleaned(t, entries)
	assertWellFormedXML(t, entries)
}

const odsTestStylesXML = `<?xml version="1.0" encoding="UTF-8"?>
<office:document-styles xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
 <office:master-styles>
  <style:master-page style:name="Default">
   <style:header>
    <style:region-left><text:p>Ответственный: Петров Петр Петрович, тел. +7 925 555-44-33</text:p></style:region-left>
    <style:region-right><text:p>Стр. <text:page-number>1</text:page-number></text:p></style:region-right>
   </style:header>
   <style:footer><text:p><text:sheet-name>???</text:sheet-name></text:p></style:footer>
  </style:master-page>
 </office:master-styles>
</office:document-styles>`

// ODS headers and footers are visible text: they are anonymized and restored
// like the text of ODT documents.
func TestWRK204_ODSStylesAndSettings(t *testing.T) {
	raw := buildODFArchiveWith(t, "application/vnd.oasis.opendocument.spreadsheet", odsHiddenContentXML,
		map[string]string{"styles.xml": odsTestStylesXML, "settings.xml": odfTestSettingsXML})
	var out bytes.Buffer
	dm, err := NewODSHandler(anonymizer.New("wrk204")).Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	entries := odfEntries(t, out.Bytes())
	assertNoLeak(t, entries, "Петров Петр", "555-44-33")
	assertSettingsCleaned(t, entries)
	assertWellFormedXML(t, entries)
	for _, keep := range []string{"<text:page-number>1</text:page-number>", "<text:sheet-name>???</text:sheet-name>", "Ответственный:"} {
		if !strings.Contains(entries["styles.xml"], keep) {
			t.Errorf("styles.xml lost %q:\n%s", keep, entries["styles.xml"])
		}
	}

	anon := out.Bytes()
	var restored bytes.Buffer
	if _, err := RestoreODS(context.Background(), bytes.NewReader(anon), int64(len(anon)), &restored, dm); err != nil {
		t.Fatalf("RestoreODS: %v", err)
	}
	styles := odfEntries(t, restored.Bytes())["styles.xml"]
	for _, want := range []string{"Петров Петр Петрович", "+7 925 555-44-33", "<text:page-number>1</text:page-number>"} {
		if !strings.Contains(styles, want) {
			t.Errorf("restored styles.xml lacks %q:\n%s", want, styles)
		}
	}
}

// ODS saved as XLSX gets a new workbook: header text is not carried over.
func TestWRK204_ODSToXLSXHasNoStyles(t *testing.T) {
	raw := buildODFArchiveWith(t, "application/vnd.oasis.opendocument.spreadsheet", odsHiddenContentXML,
		map[string]string{"styles.xml": odsTestStylesXML, "settings.xml": odfTestSettingsXML})
	var out bytes.Buffer
	if _, err := NewODSHandler(anonymizer.New("wrk204")).ProcessToXLSX(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil); err != nil {
		t.Fatalf("ProcessToXLSX: %v", err)
	}
	assertNoLeak(t, odfEntries(t, out.Bytes()), "Петров Петр", "555-44-33", "Ivanov", "ivanov", "Сидоров")
}

// A thumbnail relationship is trusted only for non-XML targets, and its target
// matches the zip entry whatever the case or percent-encoding.
func TestWRK204_DOCXThumbnailRelationshipTargets(t *testing.T) {
	rels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
 <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
 <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/thumbnail" Target="word/document.xml"/>
 <Relationship Id="rId3" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/thumbnail" Target="media/Thumb%20Page.JPEG"/>
</Relationships>`
	types := strings.Replace(docxThumbContentTypes, `<Override PartName="/docProps/thumbnail.emf" ContentType="image/x-emf"/>`,
		`<Override PartName="/media/Thumb%20Page.JPEG" ContentType="image/jpeg"/>`, 1)
	raw := buildZip(t, [][2]string{
		{"[Content_Types].xml", types},
		{"_rels/.rels", rels},
		{"word/document.xml", docxThumbDocument},
		{"media/thumb page.jpeg", "JPEG Иванов Иван Иванович"},
	})
	var out bytes.Buffer
	if _, err := NewDOCXHandler(anonymizer.New("wrk204")).Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil); err != nil {
		t.Fatalf("Process: %v", err)
	}
	entries := odfEntries(t, out.Bytes())
	if _, ok := entries["word/document.xml"]; !ok {
		t.Fatal("a thumbnail relationship to an XML part must not remove that part")
	}
	if _, ok := entries["media/thumb page.jpeg"]; ok {
		t.Error("thumbnail named by a percent-encoded, differently cased target must be removed")
	}
	if strings.Contains(entries["[Content_Types].xml"], "Thumb") {
		t.Errorf("thumbnail override must be removed: %s", entries["[Content_Types].xml"])
	}
	assertWellFormedXML(t, entries)
}

// Header and footer tokens count among the restored values.
func TestWRK204_ODSRestoreCountsStyles(t *testing.T) {
	restoreCount := func(extra map[string]string) int {
		raw := buildODFArchiveWith(t, "application/vnd.oasis.opendocument.spreadsheet", odsHiddenContentXML, extra)
		var out bytes.Buffer
		dm, err := NewODSHandler(anonymizer.New("wrk204")).Process(context.Background(), bytes.NewReader(raw), int64(len(raw)), &out, nil)
		if err != nil {
			t.Fatalf("Process: %v", err)
		}
		anon := out.Bytes()
		n, err := RestoreODS(context.Background(), bytes.NewReader(anon), int64(len(anon)), io.Discard, dm)
		if err != nil {
			t.Fatalf("RestoreODS: %v", err)
		}
		return n
	}
	without := restoreCount(nil)
	with := restoreCount(map[string]string{"styles.xml": odsTestStylesXML})
	if with <= without {
		t.Errorf("restore count with headers = %d, without = %d", with, without)
	}
}
