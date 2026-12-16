package formats

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/xuri/excelize/v2"
)

// Excel offers to repair a package whose parts state a ZIP version below 2.0 (deflate) or whose
// local header disagrees with the central directory.
func TestXLSXZipVersions(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	var buf bytes.Buffer
	z := newXLSXZip(&buf)
	err := z.writeSheet(sheetPath(f, "Sheet1"), 2, nil, func(add func(int, []string) error) error {
		return add(1, []string{"Иванов", "1"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := z.finish(f); err != nil {
		t.Fatal(err)
	}
	checkZipVersions(t, buf.Bytes())
}

func TestParallelDeflateZipVersions(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := createParallelDeflate(zw, "content.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("<office:document-content/>")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	checkZipVersions(t, buf.Bytes())
}

// checkZipVersions requires every entry to state version 2.0 or later, the same in its local
// header and in the central directory.
func checkZipVersions(t *testing.T, data []byte) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) == 0 {
		t.Fatal("empty archive")
	}
	// Version needed to extract, by entry, from the local headers.
	locals := map[string]uint16{}
	for i := 0; i+zipLocalHeaderSize <= len(data); i++ {
		if !bytes.HasPrefix(data[i:], []byte("PK\x03\x04")) {
			continue
		}
		n := int(binary.LittleEndian.Uint16(data[i+26:]))
		if end := i + zipLocalHeaderSize + n; end <= len(data) {
			locals[string(data[i+zipLocalHeaderSize:end])] = binary.LittleEndian.Uint16(data[i+4:])
		}
	}
	for _, e := range zr.File {
		local, ok := locals[e.Name]
		if !ok {
			t.Fatalf("%s: local header not found", e.Name)
		}
		if e.ReaderVersion < zipVersion20 || local != e.ReaderVersion {
			t.Errorf("%s: version needed %d in the local header and %d in the central directory, want both 20 or more", e.Name, local, e.ReaderVersion)
		}
		if e.CreatorVersion&0xff < zipVersion20 {
			t.Errorf("%s: version made by %d, want 20 or more", e.Name, e.CreatorVersion&0xff)
		}
	}
}
