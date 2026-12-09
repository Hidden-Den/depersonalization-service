package formats

import (
	"strings"
	"testing"
	"unicode/utf8"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
)

func TestProcessFreeTextCell_ReplacesOnlyPII(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	got, pairs := ProcessFreeTextCell(ts, "Перезвоните Иванову Петру по номеру 8-916-123-45-67")
	want := "Перезвоните [ФИО_0001] по номеру [Тел_0001]"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if len(pairs) != 2 || pairs[0].Original == "" || pairs[1].Original == "" {
		t.Fatalf("pairs %v", pairs)
	}
}

func TestProcessFreeTextCell_NoPII(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	in := "Обычный комментарий без персональных данных и номеров"
	got, pairs := ProcessFreeTextCell(ts, in)
	if got != in {
		t.Fatalf("got %q want %q", got, in)
	}
	if len(pairs) != 0 {
		t.Fatalf("expected empty pairs, got %v", pairs)
	}
}

func TestProcessFreeTextCell_RepeatedValue(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	in := "Иванов Пётр Сергеевич звонил, затем Иванов Пётр Сергеевич перезвонил"
	got, pairs := ProcessFreeTextCell(ts, in)
	want := "[ФИО_0001] звонил, затем [ФИО_0001] перезвонил"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if len(pairs) != 1 {
		t.Fatalf("expected 1 unique pair, got %d: %v", len(pairs), pairs)
	}
	if pairs[0].Token != "[ФИО_0001]" || pairs[0].Original != "Иванов Пётр Сергеевич" {
		t.Fatalf("unexpected pair: %+v", pairs[0])
	}
}

func TestProcessFreeTextCell_MultibyteOffsets(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	in := "Ёлка 🎄, тел. +7 916 123-45-67 — ок"
	got, pairs := ProcessFreeTextCell(ts, in)
	if !utf8.ValidString(got) {
		t.Fatalf("result is not valid UTF-8: %q", got)
	}
	if !strings.Contains(got, "🎄") {
		t.Fatalf("emoji lost in %q", got)
	}
	if !strings.Contains(got, "[Тел_0001]") {
		t.Fatalf("phone token missing in %q", got)
	}
	if len(pairs) != 1 {
		t.Fatalf("expected 1 pair, got %v", pairs)
	}
}

func TestProcessFreeTextCell_Multiline(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	in := "строка1\nemail a@b.ru\nстрока3"
	got, pairs := ProcessFreeTextCell(ts, in)
	want := "строка1\nemail [Email_0001]\nстрока3"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if len(pairs) != 1 || pairs[0].Original != "a@b.ru" {
		t.Fatalf("unexpected pairs: %v", pairs)
	}
}

func TestProcessFreeTextCell_KeepsExistingTokens(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	in := "уже [ФИО_0001] и [Тел_0002]"
	got, pairs := ProcessFreeTextCell(ts, in)
	if got != in {
		t.Fatalf("got %q want %q", got, in)
	}
	if len(pairs) != 0 {
		t.Fatalf("expected 0 pairs, got %v", pairs)
	}
}

func TestApplyCell_FreeTextWritesPairsOnly(t *testing.T) {
	dm := depmap.New("tokens")
	ts := anonymizer.NewTokenSession("s")
	val := "Клиент Иванов Пётр Сергеевич, email ivanov@mail.ru"
	newVal, changed := ApplyCell(ts, ColFreeText, val, dm)
	if !changed {
		t.Fatalf("expected changed=true")
	}
	if newVal == val {
		t.Fatalf("expected newVal to differ from val")
	}
	if len(dm.Mapping) != 2 {
		t.Fatalf("expected exactly 2 entries in depmap, got %d: %v", len(dm.Mapping), dm.Mapping)
	}
	for k, v := range dm.Mapping {
		if v == val {
			t.Fatalf("depmap entry %q contains entire free-text cell %q", k, v)
		}
	}
}

func TestApplyColumnModes(t *testing.T) {
	colTypes := []ColumnType{ColFIO, ColUnknown, ColPhone}
	opts := map[string]interface{}{
		"column_modes_by_sheet": map[string]map[int]string{
			"Sheet1": {
				1:  "off",
				2:  "free_text",
				99: "free_text", // out of range
				0:  "off",       // out of range (1-based)
			},
			"Sheet2": {
				3: "off",
			},
		},
	}
	ApplyColumnModes("Sheet1", colTypes, opts)
	if colTypes[0] != ColUnknown || colTypes[1] != ColFreeText || colTypes[2] != ColPhone {
		t.Fatalf("unexpected colTypes after typed map: %v", colTypes)
	}

	// Sheet2 overrides apply only to Sheet2.
	colTypesSheet2 := []ColumnType{ColFIO, ColUnknown, ColPhone}
	ApplyColumnModes("Sheet2", colTypesSheet2, opts)
	if colTypesSheet2[0] != ColFIO || colTypesSheet2[1] != ColUnknown || colTypesSheet2[2] != ColUnknown {
		t.Fatalf("unexpected Sheet2 colTypes: %v", colTypesSheet2)
	}

	// JSON-unmarshaled map[string]interface{} shape
	colTypes2 := []ColumnType{ColFIO, ColUnknown, ColPhone}
	optsJSON := map[string]interface{}{
		"column_modes_by_sheet": map[string]interface{}{
			"": map[string]interface{}{
				"2": "free_text",
				"3": "off",
			},
		},
	}
	ApplyColumnModes("", colTypes2, optsJSON)
	if colTypes2[0] != ColFIO || colTypes2[1] != ColFreeText || colTypes2[2] != ColUnknown {
		t.Fatalf("unexpected colTypes after JSON map: %v", colTypes2)
	}
}

// Open-text columns are never typed automatically: the user switches them to
// free-text search in the preview, and their samples must not turn them into FIO.
func TestDetect_FreeTextHeaderLeftToUser(t *testing.T) {
	samples := []string{"Иванов Иван Иванович", "Петров Пётр Петрович просил перезвонить"}
	if got := DetectColumnTypeWithSamples("Комментарий", samples); got != ColUnknown {
		t.Fatalf("got %v, want ColUnknown", got)
	}
	if got := DetectColumnTypeWithSamples("ФИО", samples[:1]); got != ColFIO {
		t.Fatalf("got %v, want ColFIO", got)
	}
}

func TestDetect_ProseColumnLeftToUser(t *testing.T) {
	samples := []string{
		"Клиент просил перезвонить по номеру 8-916-123-45-67 завтра",
		"Заявка принята в работу без замечаний",
		"Повторное обращение по вопросу доставки заказа",
		"Уточнить детали у менеджера отдела продаж",
		"Срок",
	}
	if got := DetectColumnTypeWithSamples("Поле 7", samples); got != ColUnknown {
		t.Fatalf("got %v, want ColUnknown", got)
	}
}

func TestDetect_LongTextWithoutPII(t *testing.T) {
	samples := []string{
		"Ведущий специалист отдела сопровождения корпоративных клиентов",
		"Руководитель направления развития региональной розничной сети",
		"Старший инженер по эксплуатации автоматизированных систем",
	}
	if got := DetectColumnTypeWithSamples("Должность", samples); got == ColFreeText {
		t.Fatalf("got ColFreeText for non-PII long text")
	}
	if got := DetectColumnTypeWithSamples("Поле 8", samples); got == ColFreeText {
		t.Fatalf("got ColFreeText without any PII match")
	}
}

func TestIsFreeTextHeader(t *testing.T) {
	trueCases := []string{
		"Комментарий",
		"Описание обращения",
		"Текст обращения",
		"Суть обращения",
		"Суть жалобы",
		"Примечание",
		"Comment",
		"Доп. информация",
		"Тема обращения",
		"Описание проблемы",
		"Раздел / Комментарий",
	}
	for _, h := range trueCases {
		if !IsFreeTextHeader(h) {
			t.Errorf("IsFreeTextHeader(%q) = false, want true", h)
		}
	}

	falseCases := []string{
		"ФИО",
		"Телефон",
		"Должность",
		"Дата обращения",
		"Номер обращения",
		"№ обращения",
		"ID обращения",
		"Тип обращения",
		"Статус обращения",
		"Канал обращения",
		"Категория жалобы",
		"Время сообщения",
		"Количество обращений",
		"Кол. обращений",
		"Ном. обращения",
	}
	for _, h := range falseCases {
		if IsFreeTextHeader(h) {
			t.Errorf("IsFreeTextHeader(%q) = true, want false", h)
		}
	}

	if got := DetectColumnTypeWithSamples("Дата обращения", []string{"12.03.2025", "13.03.2025"}); got == ColFreeText {
		t.Fatalf("DetectColumnTypeWithSamples(\"Дата обращения\", dates) = ColFreeText, want non-free-text (got %v)", got)
	}

	if ColFreeText.String() != "FREE_TEXT" {
		t.Fatalf("ColFreeText.String() = %q, want FREE_TEXT", ColFreeText.String())
	}
	if ParseColumnType("FREE_TEXT") != ColFreeText {
		t.Fatalf("ParseColumnType(FREE_TEXT) = %v, want ColFreeText", ParseColumnType("FREE_TEXT"))
	}
}
