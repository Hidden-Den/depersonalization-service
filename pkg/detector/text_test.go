package detector_test

import (
	"testing"

	"dep_service/pkg/detector"
)

func TestFindTextMatches(t *testing.T) {
	text := `Паспорт 4509 123456 выдан 12.05.2015. СНИЛС: 123-456-789 01. Телефон: +7 (916) 123-45-67.
Сотрудник: Иванов Иван Иванович, проживающий по адресу: г. Москва, ул. Ленина, д. 10, кв. 5.`

	matches := detector.FindTextMatches(text)
	if len(matches) == 0 {
		t.Fatalf("expected matches, got 0")
	}

	foundTypes := make(map[detector.EntityType]bool)
	for _, m := range matches {
		foundTypes[m.EntityType] = true
	}

	expectedTypes := []detector.EntityType{
		detector.EntityPassport,
		detector.EntityDate,
		detector.EntitySNILS,
		detector.EntityPhone,
		detector.EntityFIO,
		detector.EntityAddress,
	}

	for _, et := range expectedTypes {
		if !foundTypes[et] {
			t.Errorf("expected entity type %s to be detected", et)
		}
	}
}

func TestFindTextMatches_DisabledEntities(t *testing.T) {
	text := `СНИЛС 123-456-789 01 и телефон +79161234567`
	disabled := map[string]bool{
		string(detector.EntitySNILS): true,
	}

	matches := detector.FindTextMatchesWithOptions(text, disabled)
	if len(matches) == 0 {
		t.Fatalf("expected at least one match for enabled entities, got 0")
	}

	foundPhone := false
	for _, m := range matches {
		if m.EntityType == detector.EntitySNILS {
			t.Errorf("expected SNILS to be disabled, but got match: %s", m.Value)
		}
		if m.EntityType == detector.EntityPhone {
			foundPhone = true
		}
	}
	if !foundPhone {
		t.Errorf("expected phone match to remain enabled, but it was not found")
	}

	// Test CARD alias normalization
	cardText := `Карта: 2200 1234 5678 9012, телефон: +79161234567`
	disabledCard := map[string]bool{
		"CARD": true,
	}
	cardMatches := detector.FindTextMatchesWithOptions(cardText, disabledCard)
	foundCard := false
	foundCardPhone := false
	for _, m := range cardMatches {
		if m.EntityType == detector.EntityCard {
			foundCard = true
		}
		if m.EntityType == detector.EntityPhone {
			foundCardPhone = true
		}
	}
	if foundCard {
		t.Errorf("expected CARD alias to disable card detection")
	}
	if !foundCardPhone {
		t.Errorf("expected phone to be detected when CARD is disabled")
	}
}

func TestFindTextMatches_TieBreakingPriority(t *testing.T) {
	// A valid SNILS that is 11 digits starting with 8:
	// For instance, 800-000-000 72 (checksum: 8*11 = 88 != 72), let's construct a valid 11-digit string or test
	// deterministic ordering on same span
	text := `80000000072`
	matches := detector.FindTextMatches(text)
	// Must return a deterministic single match (or empty if neither is valid) without crashing or unstable ordering
	if len(matches) > 1 {
		t.Errorf("expected deduplication to at most 1 match, got %d", len(matches))
	}
}

func TestFindTextMatches_AddressDoesNotSwallowSpaceSeparatedPhone(t *testing.T) {
	text := "Адрес регистрации: 141070, Московская обл., г. Королев, пр-кт Космонавтов, д. 15, кв. 72 Контактный телефон: +7 (903) 555-12-34, email: kovalev.a@vector-it.ru"
	matches := detector.FindTextMatches(text)

	var gotAddr, gotPhone, gotEmail string
	for _, m := range matches {
		switch m.EntityType {
		case detector.EntityAddress:
			gotAddr = m.Value
		case detector.EntityPhone:
			gotPhone = m.Value
		case detector.EntityEmail:
			gotEmail = m.Value
		}
	}

	wantAddr := "141070, Московская обл., г. Королев, пр-кт Космонавтов, д. 15, кв. 72"
	if gotAddr != wantAddr {
		t.Fatalf("expected address %q, got %q", wantAddr, gotAddr)
	}
	if gotPhone != "+7 (903) 555-12-34" {
		t.Fatalf("expected phone %q, got %q", "+7 (903) 555-12-34", gotPhone)
	}
	if gotEmail != "kovalev.a@vector-it.ru" {
		t.Fatalf("expected email %q, got %q", "kovalev.a@vector-it.ru", gotEmail)
	}

	// Genitive/compound label: "Номер телефона:"
	text2 := "Адрес: 141070, Московская обл., г. Королев, пр-кт Космонавтов, д. 15, кв. 72 Номер телефона: +7 (903) 555-12-34"
	var gotAddr2, gotPhone2 string
	for _, m := range detector.FindTextMatches(text2) {
		if m.EntityType == detector.EntityAddress {
			gotAddr2 = m.Value
		} else if m.EntityType == detector.EntityPhone {
			gotPhone2 = m.Value
		}
	}
	if gotAddr2 != wantAddr {
		t.Fatalf("expected address %q before 'Номер телефона:', got %q", wantAddr, gotAddr2)
	}
	if gotPhone2 != "+7 (903) 555-12-34" {
		t.Fatalf("expected phone after 'Номер телефона:', got %q", gotPhone2)
	}
}

func TestWRK160_AddressesAndOffsets(t *testing.T) {
	positives := []struct {
		name string
		text string
		want string
	}{
		{"nodots_full", "г Москва, ул Ленина, д 5, кв 12", "г Москва, ул Ленина, д 5, кв 12"},
		{"nodots_region", "обл Московская, г Химки, ул Мира, д 4, стр 1", "обл Московская, г Химки, ул Мира, д 4, стр 1"},
		{"selo", "с. Ивановка, ул. Центральная, д. 1", "с. Ивановка, ул. Центральная, д. 1"},
		{"derevnya_full", "деревня Луговая, ул. Новая, д. 4", "деревня Луговая, ул. Новая, д. 4"},
		{"pos_short", "п. Октябрьский, ул. Школьная, д. 9", "п. Октябрьский, ул. Школьная, д. 9"},
		{"rp", "рп Свердловский, ул. Советская, д. 2", "рп Свердловский, ул. Советская, д. 2"},
		{"snt", "снт Берёзка, д. 24", "снт Берёзка, д. 24"},
		{"region_obl", "Московская обл., г. Химки, ул. Ленина 5-12", "Московская обл., г. Химки, ул. Ленина 5-12"},
		{"region_resp", "Респ. Татарстан, г. Казань, ул. Баумана, 17", "Респ. Татарстан, г. Казань, ул. Баумана, 17"},
		{"pr_street", "пр. Мира, д. 12, кв. 5", "пр. Мира, д. 12, кв. 5"},
		{"proezd_multiword", "г. Москва, пр-д Соломенной Сторожки, д. 4", "г. Москва, пр-д Соломенной Сторожки, д. 4"},
		{"tupik", "г. Москва, тупик Сиреневый, д. 2", "г. Москва, тупик Сиреневый, д. 2"},
		{"kv_l", "г. Ангарск, кв-л Северный, д. 3", "г. Ангарск, кв-л Северный, д. 3"},
		{"linia", "г. Санкт-Петербург, 6-я линия В.О., д. 21", "г. Санкт-Петербург, 6-я линия В.О., д. 21"},
		{"street_after_russia", "Россия, Москва, Тверская улица, 7", "Россия, Москва, Тверская улица, 7"},
		{"street_after_prosp", "Ленинский проспект, д. 5", "Ленинский проспект, д. 5"},
		{"no_house_prefix_pair", "ул. Ленина, 5, 12", "ул. Ленина, 5, 12"},
		{"postal_with_obl_no_label", "141070, Московская обл., г. Королев, пр-кт Космонавтов, д. 15, кв. 72", "141070, Московская обл., г. Королев, пр-кт Космонавтов, д. 15, кв. 72"},
		{"prefixed_with_phone", "Адрес: г. Казань, ул. Баумана, 17 Контактный телефон: +7 (900) 000-00-01", "г. Казань, ул. Баумана, 17"},
	}

	for _, tc := range positives {
		t.Run(tc.name, func(t *testing.T) {
			matches := detector.FindTextMatches(tc.text)
			var got string
			for _, m := range matches {
				if m.EntityType == detector.EntityAddress {
					if tc.text[m.Start:m.End] != m.Value {
						t.Fatalf("%q: offsets %d..%d -> %q != %q", tc.text, m.Start, m.End, tc.text[m.Start:m.End], m.Value)
					}
					got = m.Value
					break
				}
			}
			if got != tc.want {
				t.Errorf("%q: got ADDRESS %q, want %q (all=%+v)", tc.text, got, tc.want, matches)
			}
		})
	}

	negatives := []struct {
		name string
		text string
	}{
		{"city_nodots", "Встреча в г Москва завтра"},
		{"nodots_no_house", "г Москва, ул Ленина"},
		{"pr_number", "пр. 3 к договору"},
		{"punkt_dom", "пункт д. 5 договора"},
		{"region_alone", "отчёт по Московская обл."},
		{"city_alone", "проживает в г. Казань постоянно"},
		{"date_not_house_dot", "г. Москва, ул. Ленина, 12.05.2024"},
		{"date_not_house_month", "г. Москва, ул. Ленина, 12 марта 2024"},
	}

	for _, tc := range negatives {
		t.Run("neg_"+tc.name, func(t *testing.T) {
			for _, m := range detector.FindTextMatches(tc.text) {
				if m.EntityType == detector.EntityAddress {
					t.Errorf("%q: unexpected ADDRESS %q", tc.text, m.Value)
				}
			}
		})
	}
}

func TestWRK161_DatesPhonesEmails(t *testing.T) {
	positives := []struct {
		name string
		text string
		typ  detector.EntityType
		want string
	}{
		{"date_short_single", "дата рождения 3.5.1985", detector.EntityDate, "3.5.1985"},
		{"date_short_padded_month", "оформлен 3.05.1985 по акту", detector.EntityDate, "3.05.1985"},
		{"date_short_padded_day", "принят 03.5.1985 на работу", detector.EntityDate, "03.5.1985"},
		{"date_2digit_1", "родился 03.05.85", detector.EntityDate, "03.05.85"},
		{"date_2digit_2", "подписано 15.11.98 сторонами", detector.EntityDate, "15.11.98"},
		{"date_birthyear_compact", "Иванов, 1985 г.р., прибыл", detector.EntityDate, "1985 г.р."},
		{"date_birthyear_spaced", "Петрова, 1990 г. р., зачислена", detector.EntityDate, "1990 г. р."},
		{"date_birthyear_full", "Сидоров 1978 года рождения", detector.EntityDate, "1978 года рождения"},
		{"date_birthyear_prefixed", "Смирнов, г.р. 1982, пропуск", detector.EntityDate, "г.р. 1982"},
		{"date_birthyear_rod", "Козлов, род. 1975, отметка", detector.EntityDate, "род. 1975"},
		{"phone_intl_by", "тел. +375 29 123-45-67 (Минск)", detector.EntityPhone, "+375 29 123-45-67"},
		{"phone_intl_uz", "контакт +998 90 123 45 67", detector.EntityPhone, "+998 90 123 45 67"},
		{"phone_intl_us", "офис +1 202 555 0100", detector.EntityPhone, "+1 202 555 0100"},
		{"phone_intl_de", "номер +49 (30) 1234567", detector.EntityPhone, "+49 (30) 1234567"},
		{"phone_city_msk", "городской (495) 123-45-67", detector.EntityPhone, "(495) 123-45-67"},
		{"phone_city_5digit", "справка (8352) 12-34-56", detector.EntityPhone, "(8352) 12-34-56"},
		{"phone_short_1", "тел. 12-34-56", detector.EntityPhone, "12-34-56"},
		{"phone_short_2", "телефон 123-45-67 добавлен", detector.EntityPhone, "123-45-67"},
		{"phone_short_3", "т. 45-67-89 дежурный", detector.EntityPhone, "45-67-89"},
		{"phone_ext_1", "+7 495 123-45-67 доб. 123", detector.EntityPhone, "+7 495 123-45-67 доб. 123"},
		{"phone_ext_2", "+7 (495) 123-45-67 доб.123", detector.EntityPhone, "+7 (495) 123-45-67 доб.123"},
		{"phone_ext_3", "+7 812 123-45-67 ext. 12", detector.EntityPhone, "+7 812 123-45-67 ext. 12"},
		{"email_cyr_rf", "почта иван@почта.рф", detector.EntityEmail, "иван@почта.рф"},
		{"email_cyr_rf_upper", "почта ИВАН@ПОЧТА.РФ", detector.EntityEmail, "ИВАН@ПОЧТА.РФ"},
		{"email_cyr_rus", "связь анна.петрова@пример.рус", detector.EntityEmail, "анна.петрова@пример.рус"},
		{"email_cyr_moscow", "контакт info@город.москва", detector.EntityEmail, "info@город.москва"},
		{"email_cyr_deti", "школа mail@дети.дети", detector.EntityEmail, "mail@дети.дети"},
		{"email_cyr_online", "портал user@сайт.онлайн", detector.EntityEmail, "user@сайт.онлайн"},
		{"email_cyr_site", "клуб admin@тест.сайт", detector.EntityEmail, "admin@тест.сайт"},
		{"email_cyr_org", "фонд help@добро.орг", detector.EntityEmail, "help@добро.орг"},
		{"email_obf_bracket", "ivan [at] mail.ru", detector.EntityEmail, "ivan [at] mail.ru"},
		{"email_obf_paren", "ivan(at)mail.ru", detector.EntityEmail, "ivan(at)mail.ru"},
		{"email_obf_sobaka", "ivan собака mail.ru", detector.EntityEmail, "ivan собака mail.ru"},
		{"email_obf_spaces", "ivan @ mail . ru", detector.EntityEmail, "ivan @ mail . ru"},
		{"email_obf_dot", "ivan.petrov [at] sub [dot] mail.ru", detector.EntityEmail, "ivan.petrov [at] sub [dot] mail.ru"},
	}

	for _, tc := range positives {
		t.Run(tc.name, func(t *testing.T) {
			matches := detector.FindTextMatches(tc.text)
			var got string
			for _, m := range matches {
				if m.EntityType == tc.typ {
					if tc.text[m.Start:m.End] != m.Value {
						t.Fatalf("%q: offsets %d..%d -> %q != %q", tc.text, m.Start, m.End, tc.text[m.Start:m.End], m.Value)
					}
					got = m.Value
					break
				}
			}
			if got != tc.want {
				t.Errorf("%q: got %s %q, want %q (all=%+v)", tc.text, tc.typ, got, tc.want, matches)
			}
		})
	}

	negatives := []struct {
		name string
		text string
		typ  detector.EntityType
	}{
		{"date_version_4seg", "версия 1.12.10.20", detector.EntityDate},
		{"date_version_v", "обновление v2.10.20.1 установлено", detector.EntityDate},
		{"date_section_4seg", "пункт 12.05.24.1 регламента", detector.EntityDate},
		{"date_invalid_cal", "ошибка 31.02.85 в таблице", detector.EntityDate},
		{"date_ordinary_year", "отчёт за 2025 год", detector.EntityDate},
		{"phone_neg_sum", "сумма 12-34-56 руб.", detector.EntityPhone},
		{"phone_neg_sku", "артикул 123-45-67 на складе", detector.EntityPhone},
		{"phone_neg_art_t", "арт. 12-34-56 на складе", detector.EntityPhone},
		{"phone_neg_short_plus7", "значение +7 12 3456", detector.EntityPhone},
		{"email_neg_sobaka", "наша собака лает во дворе", detector.EntityEmail},
		{"email_neg_mention", "пиши @ivan. Хорошо", detector.EntityEmail},
		{"email_neg_unknown_cyr_tld", "тест@пример.слово", detector.EntityEmail},
	}

	for _, tc := range negatives {
		t.Run("neg_"+tc.name, func(t *testing.T) {
			for _, m := range detector.FindTextMatches(tc.text) {
				if m.EntityType == tc.typ {
					t.Errorf("%q: unexpected %s %q", tc.text, tc.typ, m.Value)
				}
			}
		})
	}
}

func TestCubicReviewFixes_TextAndRoles(t *testing.T) {
	// 1. Address must stop before ", с согласия" (bare "с" is a preposition, not "село").
	const addrConsent = "г. Москва, ул. Ленина, д. 5, с согласия субъекта"
	var gotAddr string
	for _, m := range detector.FindTextMatches(addrConsent) {
		if m.EntityType == detector.EntityAddress {
			gotAddr = m.Value
		}
	}
	if gotAddr != "г. Москва, ул. Ленина, д. 5" {
		t.Errorf("got ADDRESS %q, want %q", gotAddr, "г. Москва, ул. Ленина, д. 5")
	}

	// 2. Dotted and slash dates / money after explicit or bare house numbers must not become addresses.
	addrDateCases := []struct {
		name string
		text string
		want string
	}{
		{"explicit_dom_dotted_date", "ул. Ленина, д. 12.05.2024", "12.05.2024"},
		{"bare_slash_date", "ул. Ленина, 12/05/2024", "12/05/2024"},
		{"explicit_dom_slash_date", "ул. Ленина, д. 12/05/2024", "12/05/2024"},
		{"explicit_dom_money", "ул. Ленина, д. 15 руб.", ""},
	}
	for _, tc := range addrDateCases {
		t.Run(tc.name, func(t *testing.T) {
			matches := detector.FindTextMatches(tc.text)
			var gotDate string
			for _, m := range matches {
				if m.EntityType == detector.EntityAddress {
					t.Errorf("%q: unexpected ADDRESS %q", tc.text, m.Value)
				}
				if m.EntityType == detector.EntityDate {
					gotDate = m.Value
				}
			}
			if gotDate != tc.want {
				t.Errorf("%q: got DATE %q, want %q", tc.text, gotDate, tc.want)
			}
		})
	}

	// 3. Surnames sharing prefixes with role stems must not be treated as roles and stripped.
	roleSurnameCases := []struct {
		name string
		text string
		want string
	}{
		{"vrachev", "Врачёв Пётр Иванович", "Врачёв Пётр Иванович"},
		{"avtorkhanov", "Авторханов Руслан Алиевич", "Авторханов Руслан Алиевич"},
		{"studentov", "Студентов Иван Петрович", "Студентов Иван Петрович"},
		{"role_plus_vrachev", "врач Врачёв П. И.", "Врачёв П. И."},
	}
	for _, tc := range roleSurnameCases {
		t.Run(tc.name, func(t *testing.T) {
			matches := detector.FindTextMatches(tc.text)
			var gotFIO string
			for _, m := range matches {
				if m.EntityType == detector.EntityFIO {
					gotFIO = m.Value
				}
			}
			if gotFIO != tc.want {
				t.Errorf("%q: got FIO %q, want %q (all=%+v)", tc.text, gotFIO, tc.want, matches)
			}
		})
	}
}

func TestWRK164_OMSAndIDDoc(t *testing.T) {
	positives := []struct {
		name string
		text string
		typ  detector.EntityType
		want string
	}{
		{"oms_plain", "полис ОМС 7754310891000465", detector.EntityOMS, "7754310891000465"},
		{"oms_grouped", "единый номер полиса: 7754 3108 9100 0465", detector.EntityOMS, "7754 3108 9100 0465"},
		{"oms_enp", "ЕНП № 7754-3108-9100-0465 оформлен", detector.EntityOMS, "7754-3108-9100-0465"},
		{"oms_beats_card_luhn", "полис ОМС 4532015112830366 выдан", detector.EntityOMS, "4532015112830366"},
		{"oms_beats_card_grouped", "ОМС 4276 3800 1234 5678", detector.EntityOMS, "4276 3800 1234 5678"},
		{"card_without_oms_cue", "карта 4276 3800 1234 5678", detector.EntityCard, "4276 3800 1234 5678"},
		{"foreign_passport", "загранпаспорт 75 1234567", detector.EntityIDDoc, "75 1234567"},
		{"foreign_passport_full", "заграничный паспорт № 75 1234567", detector.EntityIDDoc, "75 1234567"},
		{"foreign_passport_short", "загран 75 1234567 выдан", detector.EntityIDDoc, "75 1234567"},
		{"birth_cert_prefixed", "свидетельство о рождении IV-МЮ № 123456", detector.EntityIDDoc, "IV-МЮ № 123456"},
		{"birth_cert_bare", "предъявил II-АБ 654321 в кассе", detector.EntityIDDoc, "II-АБ 654321"},
		{"birth_cert_cyr_lookalike", "выдано ІХ-СМ № 112233", detector.EntityIDDoc, "ІХ-СМ № 112233"},
		{"birth_cert_cyr_l", "выдано Л-АБ 445566", detector.EntityIDDoc, "Л-АБ 445566"},
		{"driver_license_digits", "ВУ 77 12 345678", detector.EntityIDDoc, "77 12 345678"},
		{"driver_license_full", "водительское удостоверение 77 АБ 123456", detector.EntityIDDoc, "77 АБ 123456"},
		{"driver_license_abbr", "вод. уд. 77 12 345678", detector.EntityIDDoc, "77 12 345678"},
		{"driver_license_slash", "в/у 77 12 345678", detector.EntityIDDoc, "77 12 345678"},
		{"military_id", "военный билет АБ 1234567", detector.EntityIDDoc, "АБ 1234567"},
		{"residence_permit_full", "вид на жительство 82 1234567", detector.EntityIDDoc, "82 1234567"},
		{"residence_permit_vnzh", "ВНЖ 821234567", detector.EntityIDDoc, "821234567"},
		{"residence_permit_rvp", "РВП 77 1234567", detector.EntityIDDoc, "77 1234567"},
		{"passport_unchanged", "паспорт 4510 123456", detector.EntityPassport, "4510 123456"},
	}

	for _, tc := range positives {
		t.Run(tc.name, func(t *testing.T) {
			matches := detector.FindTextMatches(tc.text)
			if len(matches) != 1 {
				t.Fatalf("%q: expected 1 match, got %+v", tc.text, matches)
			}
			m := matches[0]
			if m.EntityType != tc.typ || m.Value != tc.want {
				t.Errorf("%q: got (%s, %q), want (%s, %q)", tc.text, m.EntityType, m.Value, tc.typ, tc.want)
			}
			if tc.text[m.Start:m.End] != m.Value {
				t.Fatalf("%q: offsets %d..%d -> %q != %q", tc.text, m.Start, m.End, tc.text[m.Start:m.End], m.Value)
			}
		})
	}

	// OSAGO 16 digits must not trigger OMS, and 17-digit policy numbers must be rejected.
	negatives := []struct {
		name string
		text string
		typ  detector.EntityType
	}{
		{"osago_not_oms", "полис ОСАГО 1234567890123456", detector.EntityOMS},
		{"oms_too_long", "полис ОМС 77543108910004651", detector.EntityOMS},
		{"military_too_short", "военный билет АБ 123456", detector.EntityIDDoc},
		{"vuz_not_vu", "вуз 77 12 345678", detector.EntityIDDoc},
	}
	for _, tc := range negatives {
		t.Run("neg_"+tc.name, func(t *testing.T) {
			for _, m := range detector.FindTextMatches(tc.text) {
				if m.EntityType == tc.typ {
					t.Errorf("%q: unexpected %s %q", tc.text, tc.typ, m.Value)
				}
			}
		})
	}

	// Disabling OMS or ID_DOC via options skips them cleanly.
	disText := "полис ОМС 7754310891000465, загранпаспорт 75 1234567"
	noOMS := detector.FindTextMatchesWithOptions(disText, map[string]bool{"OMS": true})
	if len(noOMS) != 1 || noOMS[0].EntityType != detector.EntityIDDoc {
		t.Errorf("expected only ID_DOC when OMS disabled, got %+v", noOMS)
	}
	noID := detector.FindTextMatchesWithOptions(disText, map[string]bool{"ID_DOC": true})
	if len(noID) != 1 || noID[0].EntityType != detector.EntityOMS {
		t.Errorf("expected only OMS when ID_DOC disabled, got %+v", noID)
	}
}
