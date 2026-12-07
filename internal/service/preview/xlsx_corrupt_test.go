package preview

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/service/inspector"
)

func TestCorruptXLSXSheetIsAnError(t *testing.T) {
	f := excelize.NewFile()
	if _, err := f.NewSheet("Второй"); err != nil {
		t.Fatal(err)
	}
	_ = f.SetCellValue("Sheet1", "A1", "Заголовок")
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, e := range zr.File {
		w, _ := zw.Create(e.Name)
		if e.Name == "xl/worksheets/sheet2.xml" {
			_, _ = io.WriteString(w, `<worksheet><sheetData><row r="1"><c r="A1"><v>1</v></c></row>`)
			continue
		}
		rc, _ := e.Open()
		_, _ = io.Copy(w, rc)
		_ = rc.Close()
	}
	_ = zw.Close()
	path := filepath.Join(t.TempDir(), "corrupt.xlsx")
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := inspector.New().Inspect(context.Background(), path); err == nil {
		t.Error("inspection must fail")
	}
	if _, err := New().GetSheetRows(context.Background(), path, "Второй", 0, 50, "s", nil); err == nil {
		t.Error("preview must fail")
	}
	if _, err := New().GetSheetRows(context.Background(), path, "Sheet1", 0, 50, "s", nil); err != nil {
		t.Errorf("a readable sheet: %v", err)
	}
}
