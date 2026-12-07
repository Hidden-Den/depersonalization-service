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
