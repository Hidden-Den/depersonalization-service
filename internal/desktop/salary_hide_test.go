package desktop_test

import (
	"context"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/internal/service/preview"
)

// A salary column is found by header, an unrecognised column is hidden by hand,
// grade tokens carry unordered numbers, and everything comes back from the key.
func TestSalaryAndHiddenColumns_ProcessAndRestore(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.xlsx")
	f := excelize.NewFile()
	rows := [][]interface{}{
		{"ФИО", "Оклад", "Уровень", "Грейд", "Город"},
		{"Иванов Иван Иванович", "185000", "L3", "1", "Москва"},
		{"Петров Пётр Петрович", "240000", "L4", "2", "Казань"},
		{"Сидорова Анна Сергеевна", "310000", "L5", "3", "Тула"},
	}
	for i, r := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = f.SetSheetRow("Sheet1", cell, &r)
	}
	if err := f.SaveAs(in); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	modes := map[string]map[int]string{"Sheet1": {3: "hide"}}

	prevRows, err := preview.New().GetSheetRowsWithOptions(context.Background(), in, "Sheet1", 0, 10, "s", domain.PreviewOptions{HiddenCols: []int{3}})
	if err != nil {
		t.Fatal(err)
	}
	if len(prevRows) == 0 || prevRows[0].After[2] == "L3" || prevRows[0].After[1] == "185000" {
		t.Fatalf("preview kept hidden or salary value: %+v", prevRows)
	}

	app := newTestApp()
	out := filepath.Join(dir, "out.xlsx")
	key := filepath.Join(dir, "out.depmap")
	if _, err := app.ProcessFileWithOptions(domain.ProcessOptions{
		InputPath: in, OutputPath: out, ColumnModesBySheet: modes,
		CreateKey: true, KeyPassword: "Test-pass-123!", KeyPath: key,
	}); err != nil {
		t.Fatal(err)
	}

	of, err := excelize.OpenFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := of.GetRows("Sheet1")
	_ = of.Close()
	reSalary := regexp.MustCompile(`^\[Зарплата_\d{4}\]$`)
	reHidden := regexp.MustCompile(`^\[Скрыто_\d{4}\]$`)
	reGrade := regexp.MustCompile(`^\[Грейд_(\d{4})\]$`)
	for r := 1; r < len(got); r++ {
		if !reSalary.MatchString(got[r][1]) {
			t.Errorf("row %d salary = %q", r, got[r][1])
		}
		if !reHidden.MatchString(got[r][2]) {
			t.Errorf("row %d hidden = %q", r, got[r][2])
		}
		if !reGrade.MatchString(got[r][3]) || got[r][3] == "[Грейд_0001]" {
			t.Errorf("row %d grade = %q", r, got[r][3])
		}
	}

	restored := filepath.Join(dir, "restored.xlsx")
	if _, err := app.RestoreFileTo(out, key, "Test-pass-123!", restored); err != nil {
		t.Fatal(err)
	}
	rf, err := excelize.OpenFile(restored)
	if err != nil {
		t.Fatal(err)
	}
	back, _ := rf.GetRows("Sheet1")
	_ = rf.Close()
	for r := range rows {
		for c := range rows[r] {
			if back[r][c] != rows[r][c] {
				t.Errorf("restored [%d][%d] = %q, want %q", r, c, back[r][c], rows[r][c])
			}
		}
	}
}
