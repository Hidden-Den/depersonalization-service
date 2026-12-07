package detector

import (
	"testing"
)

func hasMatchTypeAndValue(matches []TextMatch, typ EntityType, val string) bool {
	for _, m := range matches {
		if m.EntityType == typ && m.Value == val {
			return true
		}
	}
	return false
}

func hasMatchType(matches []TextMatch, typ EntityType) bool {
	for _, m := range matches {
		if m.EntityType == typ {
			return true
		}
	}
	return false
}

func TestWRK188_AdjacentExclusions(t *testing.T) {
	t.Run("spec_section_2_table", func(t *testing.T) {
		pos := []struct {
			name  string
			input string
			typ   EntityType
			val   string
		}{
			{"zayavka_ot_klienta", "Заявка от клиента 89161234567 перезвонить", EntityPhone, "89161234567"},
			{"po_zakazu_zvonit", "По заказу звонить 89161234567", EntityPhone, "89161234567"},
			{"schet_kontakt", "Счет выставлен, контакт 89161234567", EntityPhone, "89161234567"},
			{"zayavka_bare", "заявка 89161234567", EntityPhone, "89161234567"},
			{"po_zayavke_ivanova_passport", "по заявке Иванова 4510 123456", EntityPassport, "4510 123456"},
		}
		for _, tc := range pos {
			t.Run(tc.name, func(t *testing.T) {
				got := FindTextMatches(tc.input)
				if !hasMatchTypeAndValue(got, tc.typ, tc.val) {
					t.Errorf("FindTextMatches(%q) = %+v, want %s %q", tc.input, got, tc.typ, tc.val)
				}
			})
		}

		neg := []struct {
			name  string
			input string
		}{
			{"zayavka_no", "заявка № 89161234567"},
			{"artikul", "Артикул 89161234567"},
			{"zakaz_passport_like", "Заказ 1234 567890"},
		}
		for _, tc := range neg {
			t.Run(tc.name, func(t *testing.T) {
				got := FindTextMatches(tc.input)
				if len(got) != 0 {
					t.Errorf("FindTextMatches(%q) = %+v, want no matches", tc.input, got)
				}
			})
		}
	})

	t.Run("synthetic_positives_15plus", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
			typ   EntityType
			val   string
		}{
			{"zakaz_colon_phone", "Заказ: 89161234567", EntityPhone, "89161234567"},
			{"schet_colon_phone", "Счёт: 89265554433", EntityPhone, "89265554433"},
			{"tiket_bare_phone", "Тикет 89031112233 закрыт", EntityPhone, "89031112233"},
			{"zayavka_client_name_phone", "Заявка Петрова П.П., телефон 89159876543", EntityPhone, "89159876543"},
			{"zakaz_formatted_phone", "Заказ № 12: +7 (916) 123-45-67", EntityPhone, "+7 (916) 123-45-67"},
			{"schet_formatted_phone", "Счет 8 (495) 123-45-67", EntityPhone, "8 (495) 123-45-67"},
			{"tiket_with_word_between_phone", "Тикет от 12.01, позвонить 89998887766", EntityPhone, "89998887766"},
			{"artikul_not_adjacent_phone", "Артикул товара уточнить по 89162223344", EntityPhone, "89162223344"},
			{"lot_not_adjacent_phone", "Лот на торгах, звоните 89051234567", EntityPhone, "89051234567"},
			{"zakaz_not_adjacent_passport", "По заказу курьера Петрова 4512 654321", EntityPassport, "4512 654321"},
			{"schet_not_adjacent_passport", "Счет оплачен, данные 4509 987654", EntityPassport, "4509 987654"},
			{"dogovor_not_adjacent_passport", "Договор № 15 с клиентом 4515 112233", EntityPassport, "4515 112233"},
			{"artikul_not_adjacent_passport", "Артикул в накладной, серия 4518 223344", EntityPassport, "4518 223344"},
			{"zayavka_not_adjacent_inn10", "По заявке компании 7707083893", EntityINN, "7707083893"},
			{"zakaz_not_adjacent_inn10", "Заказ клиента от 01.03, плательщик 7707083893", EntityINN, "7707083893"},
			{"tiket_not_adjacent_inn10", "Тикет закрыт, контрагент 7707083893", EntityINN, "7707083893"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := FindTextMatches(tc.input)
				if !hasMatchTypeAndValue(got, tc.typ, tc.val) {
					t.Errorf("FindTextMatches(%q) = %+v, want %s %q", tc.input, got, tc.typ, tc.val)
				}
			})
		}
	})

	t.Run("synthetic_negatives_10plus", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
		}{
			{"zayavka_nomer_phone", "Заявка номер 89161234567"},
			{"zakaz_no_phone", "Заказ № 89161234567"},
			{"zakaz_nomer_phone", "Заказ номер 89161234567"},
			{"schet_no_phone", "Счёт № 89161234567"},
			{"schet_nomer_phone", "Счет номер 89161234567"},
			{"tiket_no_phone", "Тикет № 89161234567"},
			{"tiket_nomer_colon_phone", "Тикет номер: 89161234567"},
			{"lot_colon_phone", "Лот: 89161234567"},
			{"partiya_no_phone", "Партия № 89161234567"},
			{"ttn_phone", "ТТН 89161234567"},
			{"nakladnaya_no_passport", "Накладная № 4510 123456"},
			{"artikul_nomer_passport", "Артикул номер 4510 123456"},
			{"inv_dot_passport", "инв. 4510 123456"},
			{"shtrihkod_inn10", "Штрихкод: 7707083893"},
			{"dogovor_no_inn10", "Договор № 7707083893"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := FindTextMatches(tc.input)
				if len(got) != 0 {
					t.Errorf("FindTextMatches(%q) = %+v, want no matches", tc.input, got)
				}
			})
		}
	})
}

func TestWRK189_AddressAndDateLeaks(t *testing.T) {
	t.Run("spec_section_3_addresses", func(t *testing.T) {
		got1 := FindTextMatches("живёт ул. Ленина, д. 5 г. Москва")
		if !hasMatchType(got1, EntityAddress) {
			t.Errorf("expected ADDRESS for 'живёт ул. Ленина, д. 5 г. Москва', got %+v", got1)
		} else {
			for _, m := range got1 {
				if m.EntityType == EntityAddress && len(m.Value) < len("ул. Ленина, д. 5") {
					t.Errorf("expected ADDRESS at least 'ул. Ленина, д. 5', got %q", m.Value)
				}
			}
		}

		for _, tc := range []struct {
			input string
			want  string
		}{
			{"ул. Ленина, д. 5 Штольц открыл", "ул. Ленина, д. 5"},
			{"ул. Ленина, д. 5 Майя звонила", "ул. Ленина, д. 5"},
		} {
			got := FindTextMatches(tc.input)
			if !hasMatchTypeAndValue(got, EntityAddress, tc.want) {
				t.Errorf("FindTextMatches(%q) = %+v, want ADDRESS %q", tc.input, got, tc.want)
			}
		}

		if got := FindTextMatches("ул. Ленина, 12 марта"); hasMatchType(got, EntityAddress) {
			t.Errorf("expected no ADDRESS for 'ул. Ленина, 12 марта', got %+v", got)
		}
	})

	t.Run("spec_section_4_dates", func(t *testing.T) {
		pos := []struct {
			input string
			want  string
		}{
			{"Дата 05.05.1987г. указана в анкете", "05.05.1987"},
			{"Иванов И.И., 05.05.1987г.р., принят", "05.05.1987"},
			{"Подписано 5 мая 1987г. в Москве", "5 мая 1987"},
			{"Дата выдачи 05-05-1987", "05-05-1987"},
			{"Клиент родился 5.5.87 в Туле", "5.5.87"},
			{"дата рождения 5.5.87", "5.5.87"},
			{"д.р. 5.5.87", "5.5.87"},
		}
		for _, tc := range pos {
			got := FindTextMatches(tc.input)
			if !hasMatchTypeAndValue(got, EntityDate, tc.want) {
				t.Errorf("FindTextMatches(%q) = %+v, want DATE %q", tc.input, got, tc.want)
			}
		}

		neg := []string{
			"версия 1.12.10.20",
			"пункт 5.5.87 регламента",
			"несуществующая дата 31.02.1987г.",
			"несуществующая 32-05-1987",
		}
		for _, input := range neg {
			got := FindTextMatches(input)
			if hasMatchType(got, EntityDate) {
				t.Errorf("FindTextMatches(%q) = %+v, want no DATE", input, got)
			}
		}
	})

	t.Run("synthetic_positives_15plus", func(t *testing.T) {
		addrPos := []struct {
			input string
			want  string
		}{
			{"ул. Мира, дом 5 Штольц проверил", "ул. Мира, дом 5"},
			{"пр. Победы, д. 10 Майя проживает", "пр. Победы, д. 10"},
			{"ул. Садовая, д. 7, кв. 12 Человек зашёл", "ул. Садовая, д. 7, кв. 12"},
			{"пер. Тихий, д. 3 Экземпляр передан", "пер. Тихий, д. 3"},
			{"ул. Новая, д. 12 рубрика закрыта", "ул. Новая, д. 12"},
			{"ул. Лесная, д. 8 копейка к копейке", "ул. Лесная, д. 8"},
			{"ул. Кирова, д. 2005 года постройки", "ул. Кирова, д. 2005"},
			{"ул. Гоголя, 15 Штольц заметил", "ул. Гоголя, 15"},
			{"ул. Чехова, 24 Майя зашла", "ул. Чехова, 24"},
			{"ул. Пушкина, 9 г. Тверь", "ул. Пушкина, 9"},
		}
		for _, tc := range addrPos {
			got := FindTextMatches(tc.input)
			if !hasMatchTypeAndValue(got, EntityAddress, tc.want) {
				t.Errorf("FindTextMatches(%q) = %+v, want ADDRESS %q", tc.input, got, tc.want)
			}
		}

		datePos := []struct {
			input string
			want  string
		}{
			{"рождён 12.11.1992г.", "12.11.1992"},
			{"15.08.1980г.р. паспорт", "15.08.1980"},
			{"1 января 2001г. вступил", "1 января 2001"},
			{"29-02-2024 высокосный год", "29-02-2024"},
			{"1-5-1999 короткий день и месяц", "1-5-1999"},
			{"родилась 1.9.91 в Казани", "1.9.91"},
			{"г.р. 9.12.88", "9.12.88"},
		}
		for _, tc := range datePos {
			got := FindTextMatches(tc.input)
			if !hasMatchTypeAndValue(got, EntityDate, tc.want) {
				t.Errorf("FindTextMatches(%q) = %+v, want DATE %q", tc.input, got, tc.want)
			}
		}
	})

	t.Run("synthetic_negatives_10plus", func(t *testing.T) {
		addrNeg := []string{
			"ул. Ленина, 12 мая",
			"ул. Мира, 5 шт",
			"ул. Мира, 5 чел",
			"ул. Садовая, 100 руб",
			"ул. Новая, 2024 г.",
			"ул. Новая, 2024 года",
		}
		for _, input := range addrNeg {
			if got := FindTextMatches(input); hasMatchType(got, EntityAddress) {
				t.Errorf("FindTextMatches(%q) = %+v, want no ADDRESS", input, got)
			}
		}

		dateNeg := []string{
			"релиз 2.4.18",
			"раздел 3.1.12 инструкции",
			"код 12-05-2024-01",
			"30-02-2024 не бывает",
			"родился 30.2.87",
			"05.05.1987года без точки",
		}
		for _, input := range dateNeg {
			if got := FindTextMatches(input); hasMatchType(got, EntityDate) {
				t.Errorf("FindTextMatches(%q) = %+v, want no DATE", input, got)
			}
		}
	})
}

func TestPreM7Comparison_Plus7PhoneNotSNILS(t *testing.T) {
	got := FindTextMatches("+79998887766")
	if !hasMatchTypeAndValue(got, EntityPhone, "+79998887766") {
		t.Fatalf("FindTextMatches(\"+79998887766\") = %+v, want PHONE \"+79998887766\"", got)
	}
}

func TestCubicFixes_M10_1_Detector(t *testing.T) {
	if got := FindTextMatches("+791-612-345 11"); !hasMatchTypeAndValue(got, EntityPhone, "+791-612-345 11") {
		t.Errorf("expected formatted +7 phone not overridden by SNILS, got %+v", got)
	}
	if got := FindTextMatches("город. 5.5.87"); hasMatchType(got, EntityDate) {
		t.Errorf("expected 'город.' not to trigger birth-date context for 5.5.87, got %+v", got)
	}
	if got := FindTextMatches("код 12-05-2024.1"); hasMatchType(got, EntityDate) {
		t.Errorf("expected '12-05-2024.1' not to match DATE, got %+v", got)
	}
	if got := FindTextMatches("ул. Ленина, д. 15 руб."); !hasMatchTypeAndValue(got, EntityAddress, "ул. Ленина, д. 15") {
		t.Errorf("expected ADDRESS for explicit house + руб., got %+v", got)
	}
}
