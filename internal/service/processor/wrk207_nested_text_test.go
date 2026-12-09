package processor

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dep_service/internal/domain"
)

func writeTestZip(t *testing.T, path string, files [][2]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(f[1]))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func zipEntry(t *testing.T, path, name string) string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == name {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			return string(b)
		}
	}
	t.Fatalf("%s not found in %s", name, path)
	return ""
}

// WRK-207: text of a text box or of a frame's title/description inside a paragraph was glued
// to the paragraph text, so a name right after it was only partly replaced.
func TestWRK207NestedTextIsSeparated(t *testing.T) {
	const wns = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:v="urn:schemas-microsoft-com:vml"`
	const ons = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" xmlns:xlink="http://www.w3.org/1999/xlink"`
	cases := []struct {
		name, ext, part string
		files           [][2]string
	}{
		{"docx", ".docx", "word/document.xml", [][2]string{
			{"[Content_Types].xml", `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`},
			{"word/document.xml", `<?xml version="1.0"?><w:document ` + wns + `><w:body>` +
				`<w:p><w:r><w:t>Фото</w:t></w:r><w:r><w:pict><v:shape><v:textbox><w:txbxContent><w:p><w:r><w:t>Скан страницы</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r><w:r><w:t>Петров Пётр Петрович</w:t></w:r></w:p>` +
				`<w:p><w:r><w:t>Договор</w:t></w:r><w:r><w:pict><v:shape><v:textbox><w:txbxContent><w:p><w:r><w:t>Подпись: Смирнова Анна Сергеевна</w:t></w:r></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r><w:r><w:t xml:space="preserve"> тел. +7 903 555-12-34</w:t></w:r></w:p>` +
				`</w:body></w:document>`},
		}},
		{"odt", ".odt", "content.xml", [][2]string{
			{"mimetype", "application/vnd.oasis.opendocument.text"},
			{"content.xml", `<?xml version="1.0"?><office:document-content ` + ons + `><office:body><office:text>` +
				`<text:p>Фото<draw:frame draw:name="i1"><draw:image xlink:href="Pictures/a.png"/><svg:title>Скан</svg:title><svg:desc>Скан страницы</svg:desc></draw:frame>Петров Пётр Петрович</text:p>` +
				`<text:p>Договор<draw:frame draw:name="f1"><draw:text-box><text:p>Подпись: Смирнова Анна Сергеевна</text:p></draw:text-box></draw:frame> тел. +7 903 555-12-34</text:p>` +
				`</office:text></office:body></office:document-content>`},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			in := filepath.Join(dir, "in"+tc.ext)
			writeTestZip(t, in, tc.files)
			out := filepath.Join(dir, "out"+tc.ext)
			if _, err := New(nil).Process(context.Background(), domain.ProcessOptions{InputPath: in, OutputPath: out, Salt: "wrk207"}, nil); err != nil {
				t.Fatalf("process: %v", err)
			}
			xml := zipEntry(t, out, tc.part)
			for _, s := range []string{"Петров", "Пётр", "Смирнова", "Анна", "555-12-34"} {
				if strings.Contains(xml, s) {
					t.Errorf("output still contains %q:\n%s", s, xml)
				}
			}
			for _, s := range []string{"Скан страницы", "Подпись: [ФИО_", "Фото", "Договор"} {
				if !strings.Contains(xml, s) {
					t.Errorf("output lost %q:\n%s", s, xml)
				}
			}
		})
	}
}
