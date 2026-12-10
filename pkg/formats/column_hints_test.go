package formats

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// proseRows builds n data rows of [id, comment, date] where the comment of every row in
// piiRows mentions a person, and the others are plain prose.
func proseRows(n int, piiRows map[int]string) [][]string {
	rows := make([][]string, n)
	for i := range n {
		comment := fmt.Sprintf("Заявка обработана, замечаний по поставке номер %d нет", i+1)
		if text, ok := piiRows[i]; ok {
			comment = text
		}
		rows[i] = []string{fmt.Sprint(i + 1), comment, "в работе"}
	}
	return rows
}

func TestResolveColumnTypesAndHints_PIIAfterRow40(t *testing.T) {
	headers := []string{"№", "Примечание", "Статус"}
	rows := proseRows(SheetSampleRows, map[int]string{
		150: "Позвонить Смирновой Анне Петровне по номеру +7 916 123-45-67",
	})
	types, hints := ResolveColumnTypesAndHints(headers, rows, nil)
	if types[1] != ColUnknown {
		t.Fatalf("comment column typed %v, want unknown", types[1])
	}
	if len(hints) != 1 {
		t.Fatalf("hints = %+v, want one for the comment column", hints)
	}
	h := hints[0]
	if h.ColumnIndex != 2 || h.Cells != 1 || h.Sampled != SheetSampleRows {
		t.Fatalf("hint = %+v, want column 2, 1 of %d cells", h, SheetSampleRows)
	}
	for _, cat := range []string{"FIO", "PHONE"} {
		if !slices.Contains(h.Categories, cat) {
			t.Errorf("categories %v miss %s", h.Categories, cat)
		}
	}

	// With the old 40-row sample the same column gave no hint.
	if _, hints := ResolveColumnTypesAndHints(headers, rows[:40], nil); len(hints) != 0 {
		t.Fatalf("40-row sample gave hints %+v", hints)
	}
}

func TestResolveColumnTypesAndHints_DatesAloneNeedThreeCells(t *testing.T) {
	headers := []string{"№", "Примечание", "Статус"}
	dated := func(n int) map[int]string {
		m := make(map[int]string)
		for i := range n {
			m[i*10] = fmt.Sprintf("Поставка перенесена на %02d.03.2026 по просьбе склада", i+10)
		}
		return m
	}
	if _, hints := ResolveColumnTypesAndHints(headers, proseRows(60, dated(2)), nil); len(hints) != 0 {
		t.Fatalf("two dated cells gave hints %+v", hints)
	}
	_, hints := ResolveColumnTypesAndHints(headers, proseRows(60, dated(3)), nil)
	if len(hints) != 1 || hints[0].Cells != 3 || !slices.Equal(hints[0].Categories, []string{"DATE"}) {
		t.Fatalf("three dated cells: hints = %+v", hints)
	}
}

func TestResolveColumnTypesAndHints_NoHintForTypedOrMappedColumns(t *testing.T) {
	headers := []string{"ФИО", "Примечание"}
	rows := [][]string{
		{"Иванов Иван Иванович", "Связаться с Петровым Петром Сергеевичем"},
		{"Сидорова Мария Олеговна", "Звонила Кузнецова Ольга Игоревна"},
	}
	types, hints := ResolveColumnTypesAndHints(headers, rows, nil)
	if types[0] != ColFIO || len(hints) != 1 || hints[0].ColumnIndex != 2 {
		t.Fatalf("types %v hints %+v, want FIO and one hint for column 2", types, hints)
	}
	opts := map[string]interface{}{"columns": map[string]string{"Примечание": "skip"}}
	if _, hints := ResolveColumnTypesAndHints(headers, rows, opts); len(hints) != 0 {
		t.Fatalf("column mapped by the user got hints %+v", hints)
	}
}

func TestResolveColumnTypesAndHints_MatchesSequentialTyping(t *testing.T) {
	headers := []string{"Сотрудник", "Телефон", "Примечание", "Город", "Сумма", "Дата"}
	var rows [][]string
	for i := range 120 {
		rows = append(rows, []string{
			"Иванов Иван Иванович",
			fmt.Sprintf("+7 916 555-%02d-%02d", i%100, (i*7)%100),
			fmt.Sprintf("Комментарий %d без персональных данных", i),
			"Москва",
			fmt.Sprint(1000 + i),
			"01.02.2026",
		})
	}
	types, _ := ResolveColumnTypesAndHints(headers, rows, nil)
	for i, h := range headers {
		if want := DetectColumnTypeWithSamples(h, columnSamples(rows, i)); types[i] != want {
			t.Errorf("column %q: parallel %v, sequential %v", h, types[i], want)
		}
	}
}

func TestSheetColumnInfoCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.csv")
	if err := os.WriteFile(path, []byte("a\n1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	types := []ColumnType{ColUnknown, ColFIO}
	SetCachedSheetColumnTypes(path, "S", types)
	if _, _, ok := GetCachedSheetColumnInfo(path, "S"); ok {
		t.Fatal("an entry stored without hints must not serve hints")
	}
	hints := []ColumnTextHint{{ColumnIndex: 1, Cells: 2, Sampled: 5, Categories: []string{"FIO"}}}
	SetCachedSheetColumnInfo(path, "S", types, hints)
	hints[0].Categories[0] = "changed"
	gotTypes, gotHints, ok := GetCachedSheetColumnInfo(path, "S")
	if !ok || !slices.Equal(gotTypes, types) || len(gotHints) != 1 || gotHints[0].Categories[0] != "FIO" {
		t.Fatalf("cache returned %v %+v %v", gotTypes, gotHints, ok)
	}
	if cached, ok := GetCachedSheetColumnTypes(path, "S"); !ok || !slices.Equal(cached, types) {
		t.Fatalf("types-only read returned %v %v", cached, ok)
	}
}
