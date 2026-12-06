package detector

import (
	"slices"
	"testing"
)

func TestWRK175_PersonIndex_MainExample(t *testing.T) {
	text := "Работник Петров Иван Сергеевич принят на должность. " +
		"Петров обязуется соблюдать режим. " +
		"Передать Петрову пропуск. " +
		"Подпись: И.С. Петров. " +
		"Иван Сергеевич ознакомлен. " +
		"Петровская улица рядом."

	idx := NewPersonIndex()
	idx.AddText(text)
	got := fioValues(FindTextMatchesInContext(text, nil, idx))
	want := []string{
		"Петров Иван Сергеевич",
		"Петров",
		"Петрову",
		"И.С. Петров",
		"Иван Сергеевич",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("FindTextMatchesInContext FIO = %v, want %v", got, want)
	}
}

func TestWRK175_PersonIndex_Cases(t *testing.T) {
	cases := []struct {
		name      string
		colFIO    []string
		colLast   []string
		text      string
		wantFIO   []string
		forbidFIO []string
	}{
		{
			name: "female_surname_cases",
			text: "Сотрудник Смирнова Мария Андреевна. Доверить Смирновой. Уведомить Смирнову. Подпись М.А. Смирновой. Марии Андреевне выдано.",
			wantFIO: []string{
				"Смирнова Мария Андреевна",
				"Смирновой",
				"Смирнову",
				"М.А. Смирновой",
				"Марии Андреевне",
			},
		},
		{
			name: "adjectival_skiy",
			text: "Инженер Ковальский Дмитрий Олегович назначен. Отчёт Ковальского принят. Направить Ковальскому. Виза Д.О. Ковальским.",
			wantFIO: []string{
				"Ковальский Дмитрий Олегович",
				"Ковальского",
				"Ковальскому",
				"Д.О. Ковальским",
			},
		},
		{
			name: "indeclinable_longer_than_3",
			text: "Автор Шевченко Тарас Григорьевич. Передано Шевченко. Примечание Т.Г. Шевченко. Тарасу Григорьевичу спасибо.",
			wantFIO: []string{
				"Шевченко Тарас Григорьевич",
				"Шевченко",
				"Т.Г. Шевченко",
				"Тарасу Григорьевичу",
			},
		},
		{
			name: "short_surname_not_standalone_but_initials",
			text: "Подрядчик Ким Алексей Николаевич. Заявка Ким без отчества не трогается, но Ким А.Н. и А.Н. Ким и Алексею Николаевичу закрыты.",
			wantFIO: []string{
				"Ким Алексей Николаевич",
				"Ким А.Н.",
				"А.Н. Ким",
				"Алексею Николаевичу",
			},
			forbidFIO: []string{"Ким"},
		},
		{
			name: "hyphenated_double_surname",
			text: "Писатель Мамин-Сибиряк Дмитрий Наркисович. Книги Мамина-Сибиряка. Письмо Мамину-Сибиряку.",
			wantFIO: []string{
				"Мамин-Сибиряк Дмитрий Наркисович",
				"Мамина-Сибиряка",
				"Мамину-Сибиряку",
			},
		},
		{
			name: "consonant_male_and_female",
			text: "Руководитель Бондарь Иван Сергеевич. Передать Бондарю. Исполнитель Мельник Ирина Викторовна. Приказ для Мельник готов.",
			wantFIO: []string{
				"Бондарь Иван Сергеевич",
				"Бондарю",
				"Мельник Ирина Викторовна",
				"Мельник",
			},
		},
		{
			name: "ambiguous_surname_not_standalone",
			text: "Представитель Мороз Анна Петровна. Мороз усилился к вечеру. Подпись: Мороз А.П. Передано Анне Петровне.",
			wantFIO: []string{
				"Мороз Анна Петровна",
				"Мороз А.П.",
				"Анне Петровне",
			},
			forbidFIO: []string{"Мороз"},
		},
		{
			name: "inflected_anchor_first_pass",
			text: "Выдано Петрову Ивану Сергеевичу. Затем Петров подписал акт и Петров И.С. ушёл.",
			wantFIO: []string{
				"Петрову Ивану Сергеевичу",
				"Петров",
				"Петров И.С.",
			},
		},
		{
			name:    "column_values_seeded",
			colFIO:  []string{"Козлова Ольга"},
			colLast: []string{"Захаров"},
			text:    "Договор по Козловой направлен Захарову для согласования.",
			wantFIO: []string{"Козловой", "Захарову"},
		},
		{
			name:      "single_given_name_not_matched",
			text:      "Петров Иван Сергеевич принят. Утром Иван проверил почту.",
			wantFIO:   []string{"Петров Иван Сергеевич"},
			forbidFIO: []string{"Иван"},
		},
		{
			name: "same_surname_two_people_no_crosswire",
			text: "Иванов Иван Петрович и Иванов Сергей Николаевич. Проверили С.Н. Иванов и Иван Петрович.",
			wantFIO: []string{
				"Иванов Иван Петрович",
				"Иванов Сергей Николаевич",
				"С.Н. Иванов",
				"Иван Петрович",
			},
		},
		{
			name: "year_prefix_vs_city_prefix",
			text: "Собственник Пушкин Александр Сергеевич. Отправлено 12.05.2025 г. Пушкин подтвердил доставку из г. Пушкин.",
			wantFIO: []string{
				"Пушкин Александр Сергеевич",
				"Пушкин",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idx := NewPersonIndex()
			for _, v := range tc.colFIO {
				idx.AddColumnValue(EntityFIO, v)
			}
			for _, v := range tc.colLast {
				idx.AddColumnValue(EntityLastName, v)
			}
			idx.AddText(tc.text)

			got := fioValues(FindTextMatchesInContext(tc.text, nil, idx))
			if !slices.Equal(got, tc.wantFIO) {
				t.Errorf("got FIO=%v, want %v", got, tc.wantFIO)
			}
			for _, bad := range tc.forbidFIO {
				if slices.Contains(got, bad) {
					t.Errorf("forbidden FIO %q appeared in %v", bad, got)
				}
			}
		})
	}
}

func TestWRK175_PersonIndex_NilAndDisabled(t *testing.T) {
	var nilIdx *PersonIndex
	if nilIdx.Len() != 0 {
		t.Fatalf("nil index Len = %d, want 0", nilIdx.Len())
	}
	nilIdx.AddText("Петров Иван Сергеевич")
	nilIdx.AddColumnValue(EntityFIO, "Иванова Мария")

	text := "Петров Иван Сергеевич. Петров ознакомлен. ИНН 7707083893."
	gotNil := FindTextMatchesInContext(text, nil, nil)
	want := FindTextMatchesWithOptions(text, nil)
	if !slices.Equal(gotNil, want) {
		t.Fatalf("nil index mismatch: got %+v, want %+v", gotNil, want)
	}

	idx := NewPersonIndex()
	idx.AddText(text)
	disabledFIO := FindTextMatchesInContext(text, map[string]bool{"FIO": true}, idx)
	if len(fioValues(disabledFIO)) != 0 {
		t.Fatalf("expected 0 FIO matches when FIO is disabled, got %+v", disabledFIO)
	}
	if len(disabledFIO) != 1 || disabledFIO[0].EntityType != EntityINN {
		t.Fatalf("expected non-FIO matches preserved when FIO disabled, got %+v", disabledFIO)
	}
}

func TestWRK175_PersonIndex_ZeroValueAndGenderedForms(t *testing.T) {
	t.Run("zero_value_safe", func(t *testing.T) {
		var idx PersonIndex
		idx.AddColumnValue(EntityFIO, "Петров Иван Сергеевич")
		idx.AddText("Дополнительная запись для Сидорова Алексея.")
		got := fioValues(FindTextMatchesInContext("Уведомить Петрова и Сидорова.", nil, &idx))
		if !slices.Equal(got, []string{"Петрова", "Сидорова"}) {
			t.Fatalf("zero-value PersonIndex got %v, want [Петрова Сидорова]", got)
		}
	})

	t.Run("shared_name_aleksandra_female_and_male", func(t *testing.T) {
		idx := NewPersonIndex()
		idx.AddText("Представитель Смирнова Александра Ивановна. Поручитель Иванов Александр Петрович.")
		got := fioValues(FindTextMatchesInContext("Документ от Смирновой и Александры Ивановны, а также от Александра Петровича.", nil, idx))
		if !slices.Equal(got, []string{"Смирновой", "Александры Ивановны", "Александра Петровича"}) {
			t.Fatalf("gendered given name mismatch: got %v", got)
		}
	})

	t.Run("female_surname_does_not_match_male_surname", func(t *testing.T) {
		idx := NewPersonIndex()
		idx.AddText("Подписант Смирнова Анна Петровна.")
		got := fioValues(FindTextMatchesInContext("Передать Смирновой; при этом Смирнов и Смирновым не относятся к ней.", nil, idx))
		if !slices.Equal(got, []string{"Смирновой"}) {
			t.Fatalf("female surname should not match masculine Смирнов/Смирновым, got %v", got)
		}
	})
}
