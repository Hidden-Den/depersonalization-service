package restorer_test

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/internal/service/keymanager"
	"dep_service/internal/service/restorer"
	"dep_service/pkg/depmap"
)

// The files in testdata/v1_19_0 were produced by the public v1.19.0 release:
// mock documents processed with the options its interface sent (semantic tokens),
// plus the file that v1.19.0 itself restored from them. A key made by a public
// release must keep restoring exactly the same content.
const v119KeyPassword = "Golden-v1.19.0!"

func TestRestore_KeysFromV1_19_0(t *testing.T) {
	cases := []struct {
		base string
		ext  string
	}{
		{"contract_docx", ".docx"},
		{"contract_odt", ".odt"},
		{"contract_txt", ".txt"},
		{"registry_csv", ".csv"},
		{"registry_ods", ".ods"},
		{"registry_xlsx", ".xlsx"},
		{"clients_shuffled_xlsx", ".xlsx"},
	}
	dir := filepath.Join("testdata", "v1_19_0")
	rest := restorer.New(keymanager.New())

	for _, c := range cases {
		t.Run(c.base, func(t *testing.T) {
			keyPath := filepath.Join(dir, c.base+".depmap")

			dm, err := depmap.LoadFile(keyPath, v119KeyPassword)
			if err != nil {
				t.Fatalf("load v1.19.0 key: %v", err)
			}
			if len(dm.Mapping) == 0 {
				t.Fatalf("v1.19.0 key has an empty token mapping")
			}

			out := filepath.Join(t.TempDir(), c.base+".restored"+c.ext)
			_, err = rest.Restore(context.Background(), domain.RestoreOptions{
				InputPath:  filepath.Join(dir, c.base+".anon"+c.ext),
				KeyPath:    keyPath,
				Password:   v119KeyPassword,
				OutputPath: out,
			}, nil)
			if err != nil {
				t.Fatalf("restore: %v", err)
			}

			want := fileContent(t, filepath.Join(dir, c.base+".restored"+c.ext))
			got := fileContent(t, out)
			if got != want {
				t.Errorf("restored content differs from what v1.19.0 restored\n--- got ---\n%s\n--- want ---\n%s", got, want)
			}
			for token := range dm.Mapping {
				if strings.Contains(got, token) {
					t.Errorf("token %s left unrestored", token)
				}
			}
		})
	}
}

// fileContent returns the part of a file that carries its text: the whole file for
// plain text formats, the document XML for DOCX/ODT/ODS, and every cell value for XLSX.
func fileContent(t *testing.T, path string) string {
	t.Helper()
	switch filepath.Ext(path) {
	case ".txt", ".csv":
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	case ".docx":
		return zipEntry(t, path, "word/document.xml")
	case ".odt", ".ods":
		return zipEntry(t, path, "content.xml")
	case ".xlsx":
		f, err := excelize.OpenFile(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var sb strings.Builder
		for _, sheet := range f.GetSheetList() {
			rows, err := f.GetRows(sheet)
			if err != nil {
				t.Fatal(err)
			}
			sb.WriteString("# " + sheet + "\n")
			for _, row := range rows {
				sb.WriteString(strings.Join(row, "\t") + "\n")
			}
		}
		return sb.String()
	}
	t.Fatalf("unsupported extension: %s", path)
	return ""
}

func zipEntry(t *testing.T, path, name string) string {
	t.Helper()
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	t.Fatalf("%s not found in %s", name, path)
	return ""
}
