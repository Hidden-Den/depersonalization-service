package processor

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

	"dep_service/internal/domain"
	"dep_service/internal/service/preview"
	"dep_service/internal/service/restorer"
)

// outputText returns the file bytes and, for ZIP containers, the bytes of every entry.
func outputText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	sb.Write(b)
	if zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b))); err == nil {
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				continue
			}
			inner, _ := io.ReadAll(rc)
			rc.Close()
			sb.Write(inner)
		}
	}
	return sb.String()
}

// WRK-205, WRK-206: rows above the data — a report title, the header, or data rows taken for
// the header when a table has none — are written out, so their PII must be replaced too.
func TestWRK206LeadingRowsAreAnonymized(t *testing.T) {
	withTitle := [][]string{
		{"Ведомость. Ответственный: Сидоров Пётр Алексеевич, sidorov@mail.ru, +7 903 555-12-34"},
		{"ФИО", "Email", "Телефон"},
	}
	for i := 0; i < 6; i++ {
		withTitle = append(withTitle, []string{"Иванов Иван Иванович", "ivanov@mail.ru", "+7 916 123-45-67"})
	}
	noHeader := [][]string{
		{"Петров Пётр Петрович", "petrov@mail.ru", "+7 903 555-12-35"},
		{"Смирнова Мария Ивановна", "smirnova@mail.ru", "+7 903 555-12-36"},
		{"Кузнецов Олег Игоревич", "kuznetsov@mail.ru", "+7 903 555-12-37"},
		{"Сидорова Анна Олеговна", "sidorova@mail.ru", "+7 903 555-12-38"},
	}
	secrets := map[string][]string{
		"title":    {"Сидоров", "sidorov@", "555-12-34", "Иванов", "ivanov@"},
		"noheader": {"Петров", "petrov@", "555-12-35", "Смирнова", "smirnova@", "Кузнецов", "kuznetsov@"},
	}

	csvWith := func(dir string, rows [][]string) string {
		var sb strings.Builder
		for _, r := range rows {
			sb.WriteString(strings.Join(r, ";") + "\n")
		}
		p := filepath.Join(dir, "in.csv")
		if err := os.WriteFile(p, []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	type format struct {
		name, outExt string
		build        func(t *testing.T, dir string, rows [][]string) string
	}
	formatsList := []format{
		{"csv", ".csv", func(_ *testing.T, dir string, rows [][]string) string { return csvWith(dir, rows) }},
		{"xlsx", ".xlsx", buildWRK192XLSX},
		{"xlsb", ".xlsx", buildWRK192XLSB},
		{"xls", ".xlsx", buildWRK192XLS},
		{"ods", ".ods", buildWRK192ODS},
		{"ods-to-xlsx", ".xlsx", buildWRK192ODS},
	}
	for _, f := range formatsList {
		for name, rows := range map[string][][]string{"title": withTitle, "noheader": noHeader} {
			t.Run(f.name+"/"+name, func(t *testing.T) {
				dir := t.TempDir()
				in := f.build(t, dir, rows)
				out := filepath.Join(dir, "out"+f.outExt)
				res, err := New(nil).Process(context.Background(), domain.ProcessOptions{
					InputPath: in, OutputPath: out, Salt: "wrk206",
					CreateKey: true, KeyPassword: "Correct-Horse-Battery-1",
				}, nil)
				if err != nil {
					t.Fatalf("process: %v", err)
				}
				text := outputText(t, res.OutputPath)
				for _, s := range secrets[name] {
					if strings.Contains(text, s) {
						t.Errorf("output still contains %q", s)
					}
				}

				restored := filepath.Join(dir, "restored"+f.outExt)
				if _, err := restorer.New().Restore(context.Background(), domain.RestoreOptions{
					InputPath: res.OutputPath, KeyPath: res.KeyPath, Password: "Correct-Horse-Battery-1", OutputPath: restored,
				}, nil); err != nil {
					t.Fatalf("restore: %v", err)
				}
				back := outputText(t, restored)
				for _, s := range secrets[name] {
					if !strings.Contains(back, s) {
						t.Errorf("restored file lacks %q", s)
					}
				}
			})
		}
	}
}

// The preview does not show rows above the data, but the file numbers their tokens first:
// the preview must number the data rows the same way the saved file does.
func TestWRK206PreviewTokensMatchFile(t *testing.T) {
	rows := [][]string{
		{"Ответственный: Сидоров Пётр Алексеевич, sidorov@mail.ru"},
		{"ФИО", "Email", "Комментарий"},
	}
	people := []string{"Иванов Иван Иванович", "Петров Пётр Петрович", "Смирнова Анна Сергеевна"}
	for i, p := range people {
		rows = append(rows, []string{p, fmt.Sprintf("user%d@mail.ru", i), "звонил Сидоров Пётр Алексеевич"})
	}
	csvBuild := func(t *testing.T, dir string, rows [][]string) string {
		var sb strings.Builder
		for _, r := range rows {
			sb.WriteString(strings.Join(r, ";") + "\n")
		}
		p := filepath.Join(dir, "in.csv")
		if err := os.WriteFile(p, []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := []struct {
		name, sheet, outExt string
		build               func(t *testing.T, dir string, rows [][]string) string
	}{
		{"csv", "", ".csv", csvBuild},
		{"xlsx", "Sheet1", ".xlsx", buildWRK192XLSX},
		{"xls", "Sheet1", ".xlsx", buildWRK192XLS},
		{"xlsb", "Sheet1", ".xlsx", buildWRK192XLSB},
		{"ods", "Sheet1", ".ods", buildWRK192ODS},
	}
	prev := preview.New()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			in := tc.build(t, dir, rows)
			modes := map[string]map[int]string{tc.sheet: {3: "free_text"}}
			got, err := prev.GetSheetRowsWithOptions(context.Background(), in, tc.sheet, 0, 10, "wrk206p", domain.PreviewOptions{FreeTextCols: []int{3}})
			if err != nil {
				t.Fatalf("preview: %v", err)
			}
			out := filepath.Join(dir, "out"+tc.outExt)
			res, err := New(nil).Process(context.Background(), domain.ProcessOptions{
				InputPath: in, OutputPath: out, Salt: "wrk206p", ColumnModesBySheet: modes,
			}, nil)
			if err != nil {
				t.Fatalf("process: %v", err)
			}
			saved, err := preview.New().GetSheetRowsWithOptions(context.Background(), res.OutputPath, tc.sheet, 0, 10, "wrk206p", domain.PreviewOptions{})
			if err != nil {
				t.Fatalf("read back: %v", err)
			}
			if len(got) != len(people) || len(saved) != len(people) {
				t.Fatalf("rows: preview %d, saved %d, want %d", len(got), len(saved), len(people))
			}
			for i := range people {
				for c := 0; c < 3; c++ {
					if got[i].After[c] != saved[i].Before[c] {
						t.Errorf("row %d col %d: preview %q, file %q", i, c, got[i].After[c], saved[i].Before[c])
					}
				}
			}
		})
	}
}
