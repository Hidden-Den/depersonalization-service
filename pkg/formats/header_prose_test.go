package formats

import "testing"

// A comments table: data rows mention "почта", "mail" and "дата рождения" inside
// sentences and must not outscore the real header row "id | Примечание".
func TestFindHeaderRow_ProseDataRowsDoNotWin(t *testing.T) {
	rows := [][]string{
		{"id", "Примечание"},
		{"1", "Артём Андреев в отпуске до конца месяца."},
		{"2", "Паспорт 2918 403358 выдан ОВД района."},
		{"3", "Перезвонил Орлов Игорь Дмитриевич, тел. +79237113321, почта orlov.igor@corp.test."},
		{"4", "Смирнова П. И., дата рождения 25.10.1987."},
		{"5", "Перезвонил Тарасов Михаил Николаевич, тел. +7 955 242-10-50, почта tarasov.mihail@mail.test."},
		{"6", "Офис далеко от метро."},
	}
	b := DetectHeaderBounds(rows, nil)
	if b.HeaderStartIdx != 0 || b.LeafHeaderIdx != 0 || b.DataStartIdx != 1 {
		t.Fatalf("bounds = %+v, want header at row 0", b)
	}
	types := ResolveColumnTypesWithSamples(rows[0], rows[1:], nil)
	if types[1] == ColDate {
		t.Fatalf("comment column typed DATE")
	}
}

// A list of names under "Текст" is typed by content; prose under it is not.
func TestOpenTextHeader_WholeNamesTypedByContent(t *testing.T) {
	names := []string{"Иванов Иван Иванович", "ПЕТРОВ ПЁТР ПЕТРОВИЧ", "Сидорова А.В.", "смирнов олег игоревич", "Кузнецова Анна Сергеевна"}
	if got := DetectColumnTypeWithSamples("Текст", names); got != ColFIO {
		t.Fatalf("names under Текст = %v, want FIO", got)
	}
	prose := []string{"Иванов Иван Иванович", "Петров Пётр Петрович просил перезвонить", "Офис далеко от метро", "Нравится гибкий график"}
	if got := DetectColumnTypeWithSamples("Текст", prose); got != ColUnknown {
		t.Fatalf("prose under Текст = %v, want UNKNOWN", got)
	}
}

// Abbreviated headers keep their keyword bonus.
func TestIsDataLikeCell_Headers(t *testing.T) {
	for _, h := range []string{"Дата рожд. сотрудника", "Ф.И.О.", "Серия, номер паспорта", "Телефон (моб.)", "Кем выдан паспорт"} {
		if isDataLikeCell(h) {
			t.Errorf("%q taken for prose", h)
		}
	}
	for _, v := range []string{"Офис далеко от метро.", "ivan@mail.test", "Нравится гибкий график, но мало обучения."} {
		if !isDataLikeCell(v) {
			t.Errorf("%q taken for a header", v)
		}
	}
}

// A survey export: long questions in the header row, short answers below.
func TestFindHeaderRow_SurveyQuestionsStayHeader(t *testing.T) {
	rows := [][]string{
		{"ФИО", "Насколько вы удовлетворены работой своего непосредственного руководителя?", "Порекомендуете ли вы компанию как место работы своим друзьям и знакомым?"},
		{"Иванов Иван Иванович", "8", "9"},
		{"Петров Пётр Петрович", "6", "7"},
		{"Сидорова Анна Сергеевна", "10", "10"},
	}
	if idx, _ := FindHeaderRow(rows); idx != 0 {
		t.Fatalf("header row = %d, want 0", idx)
	}
}
