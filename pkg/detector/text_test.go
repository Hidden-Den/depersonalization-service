package detector_test

import (
	"strings"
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

func TestWRK165_OGRNIPAndVehicle(t *testing.T) {
	positives := []struct {
		name string
		text string
		typ  detector.EntityType
		want string
	}{
		{"ogrnip_prefixed", "ОГРНИП 319774600123453", detector.EntityOGRNIP, "319774600123453"},
		{"ogrnip_prefixed_colon", "ИП зарегистрирован, ОГРНИП: 321784700543216", detector.EntityOGRNIP, "321784700543216"},
		{"ogrnip_prefixed_unvalidated", "ОГРНИП № 319774600123450", detector.EntityOGRNIP, "319774600123450"},
		{"ogrnip_bare_valid", "рег. номер 320508100987653 в реестре", detector.EntityOGRNIP, "320508100987653"},
		{"plate_cyr_space_777", "госномер А123ВС 777", detector.EntityVehicle, "А123ВС 777"},
		{"plate_lat_lower", "машина a123bc77 у подъезда", detector.EntityVehicle, "a123bc77"},
		{"plate_cyr_lower", "автомобиль с номером а123вс77 припаркован", detector.EntityVehicle, "а123вс77"},
		{"plate_cyr_space_77", "гос. знак Е456КХ 77", detector.EntityVehicle, "Е456КХ 77"},
		{"vin_prefixed", "VIN XTA210990Y2765432", detector.EntityVehicle, "XTA210990Y2765432"},
		{"vin_kod_colon", "VIN-код: XTA210990Y2765432", detector.EntityVehicle, "XTA210990Y2765432"},
		{"vin_id_ts", "идентификационный номер ТС: Z94CB41BAGR123456", detector.EntityVehicle, "Z94CB41BAGR123456"},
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

	negatives := []struct {
		name string
		text string
	}{
		{"ogrn_13_digits", "ОГРН 1027700132195"},
		{"ogrnip_bare_bad_checksum", "номер заявки 319774600123450"},
		{"ogrnip_16_digits", "номер 3197746001234530"},
		{"hash_32_hex", "хэш 9F86D081884C7D659A2FEAA0C55AD015"},
		{"model_a100", "модель А100 серии"},
		{"bare_17_chars_no_cue", "идентификатор XTA210990Y2765432 в системе"},
		{"inn_phrase_not_vin", "идентификационный номер налогоплательщика XTA210990Y2765432"},
		{"vin_forbidden_letters", "VIN XTA210990I2765432"},
		{"vin_all_digits", "VIN 12345678901234567"},
		{"preposition_unit_trap", "проехать к 250 км 10 раз"},
		{"plate_4_region_digits", "код А123ВС7777"},
	}
	for _, tc := range negatives {
		t.Run("neg_"+tc.name, func(t *testing.T) {
			if got := detector.FindTextMatches(tc.text); len(got) != 0 {
				t.Errorf("%q: expected no matches, got %+v", tc.text, got)
			}
		})
	}

	disText := "ОГРНИП 319774600123453, госномер А123ВС 777"
	noOGRNIP := detector.FindTextMatchesWithOptions(disText, map[string]bool{"OGRNIP": true})
	if len(noOGRNIP) != 1 || noOGRNIP[0].EntityType != detector.EntityVehicle {
		t.Errorf("expected only VEHICLE when OGRNIP disabled, got %+v", noOGRNIP)
	}
	noVehicle := detector.FindTextMatchesWithOptions(disText, map[string]bool{"VEHICLE": true})
	if len(noVehicle) != 1 || noVehicle[0].EntityType != detector.EntityOGRNIP {
		t.Errorf("expected only OGRNIP when VEHICLE disabled, got %+v", noVehicle)
	}
}

func TestWRK166_NetIDAndAccount(t *testing.T) {
	multi := detector.FindTextMatches("IP 192.168.10.25 и MAC 00:1A:2B:3C:4D:5E")
	if len(multi) != 2 ||
		multi[0].EntityType != detector.EntityNetID || multi[0].Value != "192.168.10.25" ||
		multi[1].EntityType != detector.EntityNetID || multi[1].Value != "00:1A:2B:3C:4D:5E" {
		t.Fatalf("expected two NET_ID matches, got %+v", multi)
	}

	splitClause := detector.FindTextMatches("IP-адрес 192.168.1.1, версия 1.2.3.4")
	if len(splitClause) != 1 || splitClause[0].EntityType != detector.EntityNetID || splitClause[0].Value != "192.168.1.1" {
		t.Fatalf("expected only 192.168.1.1 and rejected version 1.2.3.4, got %+v", splitClause)
	}

	ipSlashIP := detector.FindTextMatches("шлюз 192.168.1.1/10.0.0.1")
	if len(ipSlashIP) != 2 || ipSlashIP[0].Value != "192.168.1.1" || ipSlashIP[1].Value != "10.0.0.1" {
		t.Fatalf("expected two IPs around '/', got %+v", ipSlashIP)
	}

	positives := []struct {
		name string
		text string
		typ  detector.EntityType
		want string
	}{
		{"ipv4_plain", "сервер 192.168.10.25 недоступен", detector.EntityNetID, "192.168.10.25"},
		{"ipv4_cidr", "подсеть 10.20.30.0/24 разрешена", detector.EntityNetID, "10.20.30.0/24"},
		{"ipv4_zero_octet", "маршрут 0.0.0.0/0 по умолчанию", detector.EntityNetID, "0.0.0.0/0"},
		{"ipv4_sentence_end", "Адрес узла 172.16.5.4.", detector.EntityNetID, "172.16.5.4"},
		{"ipv6_compressed", "хост 2001:db8::1 подключен", detector.EntityNetID, "2001:db8::1"},
		{"ipv6_zone", "линк fe80::1%eth0 активен", detector.EntityNetID, "fe80::1%eth0"},
		{"ipv6_full", "адрес 2001:0db8:85a3:0000:0000:8a2e:0370:7334", detector.EntityNetID, "2001:0db8:85a3:0000:0000:8a2e:0370:7334"},
		{"mac_colon", "MAC 00:1A:2B:3C:4D:5E зарегистрирован", detector.EntityNetID, "00:1A:2B:3C:4D:5E"},
		{"mac_hyphen", "порт 00-1A-2B-3C-4D-5E.", detector.EntityNetID, "00-1A-2B-3C-4D-5E"},
		{"mac_cisco", "cisco 001A.2B3C.4D5E активен", detector.EntityNetID, "001A.2B3C.4D5E"},
		{"acc_telegram", "telegram @ivan_petrov88", detector.EntityAccount, "@ivan_petrov88"},
		{"acc_tg_cyr", "мой тг: @anna_k99", detector.EntityAccount, "@anna_k99"},
		{"acc_nick", "ник: @sergey_v01", detector.EntityAccount, "@sergey_v01"},
		{"acc_login_cue", "логин @elena_r_dev", detector.EntityAccount, "@elena_r_dev"},
		{"acc_inst_cue", "инстаграм: @marina_photo", detector.EntityAccount, "@marina_photo"},
		{"acc_vk_cue", "вк @alex_spb88", detector.EntityAccount, "@alex_spb88"},
		{"acc_tme", "пишите t.me/ivan_petrov88", detector.EntityAccount, "t.me/ivan_petrov88"},
		{"acc_https_tgme", "канал https://telegram.me/ivan_petrov88.", detector.EntityAccount, "https://telegram.me/ivan_petrov88"},
		{"acc_vk_url", "страница https://vk.com/id1234567 открыта", detector.EntityAccount, "https://vk.com/id1234567"},
		{"acc_ok_url_digits", "профиль ok.ru/profile/79001234567", detector.EntityAccount, "ok.ru/profile/79001234567"},
		{"acc_inst_url", "блог instagram.com/ivan.petrov_88,", detector.EntityAccount, "instagram.com/ivan.petrov_88"},
		{"email_beats_account", "ivan@mail.ru", detector.EntityEmail, "ivan@mail.ru"},
		{"email_with_telegram_cue", "telegram: ivan_petrov88@mail.ru", detector.EntityEmail, "ivan_petrov88@mail.ru"},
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

	negatives := []struct {
		name string
		text string
	}{
		{"version_ru", "версия 1.2.3.4"},
		{"version_vdot", "v. 1.2.3.4"},
		{"version_v_attached", "обновление v1.2.3.4"},
		{"version_ver", "ver 1.2.3.4"},
		{"version_build", "build 1.2.3.4"},
		{"leading_zero_octet", "код 192.168.01.25"},
		{"octet_over_255", "число 192.168.256.1"},
		{"five_dot_oid", "идентификатор 1.2.3.4.5"},
		{"time_hms", "в 12:30:45 начали"},
		{"four_colons", "таймер 12:30:45:00"},
		{"short_mention_no_cue", "@all посмотрите"},
		{"long_mention_no_cue", "сообщение для @ivan_petrov88 без подсказки"},
		{"mention_cue_too_far", "телеграм канал новостей нашей компании сегодня @ivan_petrov88"},
		{"mention_short_with_cue", "ник: @ivan"},
		{"substring_word_uchastnik", "участник @ivan_petrov88"},
	}
	for _, tc := range negatives {
		t.Run("neg_"+tc.name, func(t *testing.T) {
			if got := detector.FindTextMatches(tc.text); len(got) != 0 {
				t.Errorf("%q: expected no matches, got %+v", tc.text, got)
			}
		})
	}

	disText := "IP 192.168.10.25, telegram @ivan_petrov88"
	noNet := detector.FindTextMatchesWithOptions(disText, map[string]bool{"NET_ID": true})
	if len(noNet) != 1 || noNet[0].EntityType != detector.EntityAccount {
		t.Errorf("expected only ACCOUNT when NET_ID disabled, got %+v", noNet)
	}
	noAcc := detector.FindTextMatchesWithOptions(disText, map[string]bool{"ACCOUNT": true})
	if len(noAcc) != 1 || noAcc[0].EntityType != detector.EntityNetID {
		t.Errorf("expected only NET_ID when ACCOUNT disabled, got %+v", noAcc)
	}
}

func TestWRK167_SpecialCategories(t *testing.T) {
	positives := []struct {
		name string
		text string
		want string
	}{
		{"diag_colon_astma", "диагноз: бронхиальная астма, средней тяжести.", "бронхиальная астма, средней тяжести"},
		{"diag_colon_abbr_st", "Диагноз: гипертоническая болезнь II ст.", "гипертоническая болезнь II ст"},
		{"diag_dash", "диагноз — острый бронхит; пациент выписан", "острый бронхит"},
		{"diag_ds", "DS: хронический гастрит. Рекомендации: диета.", "хронический гастрит"},
		{"diag_icd_and_text_contiguous", "диагноз J45.0 бронхиальная астма", "J45.0 бронхиальная астма"},
		{"icd_after_mkb", "код по МКБ-10 F32 подтвержден", "F32"},
		{"icd_after_dz", "д-з: I10, контроль АД", "I10, контроль АД"},
		{"icd_after_ds_no_colon", "Ds J45.0 без осложнений", "J45.0"},
		{"icd_40_rune_window", "установлен предварительный диагноз по классификации МКБ I10", "I10"},
	}

	for _, tc := range positives {
		t.Run(tc.name, func(t *testing.T) {
			matches := detector.FindTextMatches(tc.text)
			if len(matches) != 1 {
				t.Fatalf("%q: expected 1 match, got %+v", tc.text, matches)
			}
			m := matches[0]
			if m.EntityType != detector.EntitySpecial || m.Value != tc.want {
				t.Errorf("%q: got (%s, %q), want (SPECIAL, %q)", tc.text, m.EntityType, m.Value, tc.want)
			}
			if tc.text[m.Start:m.End] != m.Value {
				t.Fatalf("%q: offsets %d..%d -> %q != %q", tc.text, m.Start, m.End, tc.text[m.Start:m.End], m.Value)
			}
		})
	}

	// Sentence break after "II ст." + Capitalized next sentence stops diagnosis cleanly.
	withNextSentence := detector.FindTextMatches("Диагноз: гипертоническая болезнь II ст. Назначено лечение.")
	if len(withNextSentence) != 1 || withNextSentence[0].Value != "гипертоническая болезнь II ст" {
		t.Errorf("sentence break failed: got %+v", withNextSentence)
	}

	// Multiple ICD-10 codes joined with "и" produce two separate matches.
	twoCodes := detector.FindTextMatches("диагноз J45.0 и F32")
	if len(twoCodes) != 2 || twoCodes[0].Value != "J45.0" || twoCodes[1].Value != "F32" {
		t.Errorf("expected two ICD-10 matches [J45.0, F32], got %+v", twoCodes)
	}

	// Diagnosis > 120 chars caps cleanly at <= 120 runes on a word boundary.
	longText := "Диагноз: " + strings.Repeat("хроническое заболевание дыхательных путей ", 5)
	longMatches := detector.FindTextMatches(longText)
	if len(longMatches) != 1 || longMatches[0].EntityType != detector.EntitySpecial {
		t.Fatalf("expected 1 capped diagnosis match, got %+v", longMatches)
	}
	if runeLen := len([]rune(longMatches[0].Value)); runeLen > 120 {
		t.Errorf("diagnosis length %d exceeds 120 runes: %q", runeLen, longMatches[0].Value)
	}

	negatives := []struct {
		name string
		text string
	}{
		{"flight_j45", "рейс J45 вылетел"},
		{"model_f32", "модель F32 в наличии"},
		{"u_code_excluded", "код МКБ U07.1 не учитывается правилом без U"},
		{"icd_cue_too_far", "диагноз был описан в выписке ранее в амбулаторной карте пациента, затем указан код I10"},
		{"complaints_no_colon_cue", "жалобы клиента на головную боль"},
		{"hyphenated_word_diagnoz", "диагноз-исключение в справочнике"},
		{"empty_dash_diag", "Диагноз: —"},
	}
	for _, tc := range negatives {
		t.Run("neg_"+tc.name, func(t *testing.T) {
			if got := detector.FindTextMatches(tc.text); len(got) != 0 {
				t.Errorf("%q: expected no matches, got %+v", tc.text, got)
			}
		})
	}

	dis := detector.FindTextMatchesWithOptions("диагноз: бронхиальная астма", map[string]bool{"SPECIAL": true})
	if len(dis) != 0 {
		t.Errorf("expected empty matches when SPECIAL disabled, got %+v", dis)
	}
}

func TestCubicReviewFixes_M8(t *testing.T) {
	// 1. Birth certificate case-insensitivity and strict Roman numeral validation.
	lowerBirth := detector.FindTextMatches("свидетельство о рождении iv-мю № 123456")
	if len(lowerBirth) != 1 || lowerBirth[0].EntityType != detector.EntityIDDoc || lowerBirth[0].Value != "iv-мю № 123456" {
		t.Errorf("lowercase birth cert failed: %+v", lowerBirth)
	}
	if badRoman := detector.FindTextMatches("серия XXXXXX-АБ 123456"); len(badRoman) != 0 {
		t.Errorf("expected invalid Roman series XXXXXX rejected, got %+v", badRoman)
	}

	// 2. IPv4-embedded IPv6 addresses.
	v4inV6 := detector.FindTextMatches("подключение с ::ffff:192.0.2.1")
	if len(v4inV6) != 1 || v4inV6[0].EntityType != detector.EntityNetID || v4inV6[0].Value != "::ffff:192.0.2.1" {
		t.Errorf("IPv4-embedded IPv6 failed: %+v", v4inV6)
	}

	// 3. Inflected version word after IPv4 candidate.
	if verAfter := detector.FindTextMatches("1.2.3.4 версии ПО"); len(verAfter) != 0 {
		t.Errorf("expected '1.2.3.4 версии ПО' rejected as IPv4, got %+v", verAfter)
	}

	// 4. Hyphenated/derived words are not ICD-10 cues, and mixed-case ", Инн" cuts SPECIAL diagnosis cleanly.
	for _, neg := range []string{"диагноз-исключение I10", "диагнозирование I10"} {
		if got := detector.FindTextMatches(neg); len(got) != 0 {
			t.Errorf("%q: expected no matches, got %+v", neg, got)
		}
	}
	diagNoINN := detector.FindTextMatchesWithOptions("Диагноз: астма, Инн 500100732259", map[string]bool{"INN": true})
	if len(diagNoINN) != 1 || diagNoINN[0].EntityType != detector.EntitySpecial || diagNoINN[0].Value != "астма" {
		t.Errorf("expected SPECIAL 'астма' trimmed at mixed-case ', Инн', got %+v", diagNoINN)
	}
}

func TestWRK169_PassportSeriesAndExclusionWords(t *testing.T) {
	// Negative cases: invalid series or exclusion word within 40 chars on same line.
	negCases := []string{
		"Заказ 1234 567890 оплачен",
		"Артикул 2023-123456 на складе",
		"инв. № 4501 123456",
		"код 0099 123456",
		"накладная 4510 123456",
		"ТТН 4510 123456",
		"счёт 4510 123456",
		"счет-фактура 4510 123456",
		"инвентарный 4510 123456",
		"договор № 4510 123456",
		"заявка 4510 123456",
		"тикет 4510 123456",
		"партия 4510 123456",
		"лот 4510 123456",
		"штрихкод 4510 123456",
		"серийный номер 4510 123456",
		"S/N 4510 123456",
		"ОКПО 4510 123456",
		"КПП 4510 123456",
		"БИК 4510 123456",
		// Bare INN-10 must also be suppressed by exclusion words.
		"договор № 7707083893",
		"счёт 7707083893",
		"КПП 7707083893",
		"БИК 7707083893",
		"ОКПО 7707083893",
	}
	for _, input := range negCases {
		if got := detector.FindTextMatches(input); len(got) != 0 {
			t.Errorf("%q: expected no matches, got %+v", input, got)
		}
	}

	// Positive cases: valid bare passport, cued passport (even with bad year or exclusion word),
	// "Заказчик" (not "заказ"), and newline boundary resetting the 40-char exclusion window.
	posCases := []struct {
		input string
		want  string
	}{
		{"4510 123456", "4510 123456"},
		{"паспорт 1234 567890", "1234 567890"},
		{"Паспорт представителя 45 10 654321", "45 10 654321"},
		{"серия 4014 номер 382910", "4014 номер 382910"},
		{"Заказчик 4510 123456", "4510 123456"},
		{"Заказ 12\n4510 123456", "4510 123456"},
	}
	for _, tc := range posCases {
		got := detector.FindTextMatches(tc.input)
		if len(got) != 1 || got[0].EntityType != detector.EntityPassport || got[0].Value != tc.want {
			t.Errorf("%q: expected PASSPORT %q, got %+v", tc.input, tc.want, got)
		}
	}

	// Exclusion word > 40 chars before number does not suppress bare passport.
	far := "Заказ оформлен для нового офиса компании, документы: 4510 123456"
	if got := detector.FindTextMatches(far); len(got) != 1 || got[0].EntityType != detector.EntityPassport {
		t.Errorf("expected PASSPORT when exclusion word > 40 chars before, got %+v", got)
	}

	// Every word in exported NonPIINumberExclusionWords must suppress bare passport.
	for _, w := range detector.NonPIINumberExclusionWords {
		input := w + " 4510 123456"
		if got := detector.FindTextMatches(input); len(got) != 0 {
			t.Errorf("NonPIINumberExclusionWords[%q]: expected no matches for %q, got %+v", w, input, got)
		}
	}

	// Explicit INN cue overrides nearby exclusion word (e.g. "ИНН/КПП 7707083893").
	innKpp := detector.FindTextMatches("ИНН/КПП 7707083893/770701001")
	if len(innKpp) != 1 || innKpp[0].EntityType != detector.EntityINN || innKpp[0].Value != "7707083893" {
		t.Errorf("expected INN 7707083893 for ИНН/КПП, got %+v", innKpp)
	}
}

func TestWRK170_FIORoleOrgPriorityAndSalutations(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{"role_org_initials", "Генеральный директор Сбербанка Краснов Г.О.", []string{"Краснов Г.О."}},
		{"role_ooo_initials", "директор ООО «Ромашка» Петров П.П.", []string{"Петров П.П."}},
		{"role_direct_fio", "клиент Иванов Иван", []string{"Иванов Иван"}},
		{"role_org_only_no_match", "руководитель Отдела Продаж", nil},
		{"role_org_then_name", "директор Сбербанка Иванов Иван", []string{"Иванов Иван"}},
		{"overlap_prefer_initials", "Директор Виктории Смирнов А.В.", []string{"Смирнов А.В."}},
		{"overlap_prefer_patronymic", "Директор Виктории Смирнова Анна Сергеевна", []string{"Смирнова Анна Сергеевна"}},
		{"salutation_name_patr", "Уважаемый Иван Петрович, сообщаем", []string{"Иван Петрович"}},
		{"salutation_full_fio", "Уважаемая Анна Сергеевна Петрова!", []string{"Анна Сергеевна Петрова"}},
		{"salutation_gospodin_initials", "Господину Сидорову П.П.", []string{"Сидорову П.П."}},
		{"salutation_mnogouvazh", "Многоуважаемая Елена Ивановна, просим", []string{"Елена Ивановна"}},
		{"salutation_dorogoy", "Дорогой Алексей Смирнов!", []string{"Алексей Смирнов"}},
		{"salutation_gospozha", "Госпожа Соколова Мария подтвердила", []string{"Соколова Мария"}},
		{"salutation_g_n", "Г-н Петров И.С. подписал", []string{"Петров И.С."}},
		{"salutation_g_zha", "Г-жа Иванова Е.А. согласовала", []string{"Иванова Е.А."}},
		{"salutation_chain", "Уважаемый Г-н Иван Петрович,", []string{"Иван Петрович"}},
		{"salutation_alone_no_match", "Господин П.П.", nil},
		{"role_first_name_in_keywords_kim", "Ответственный Владимир Ким", []string{"Владимир Ким"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detector.FindTextMatches(tc.input)
			if len(got) != len(tc.want) {
				t.Fatalf("%q: got %d matches %+v, want %d %v", tc.input, len(got), got, len(tc.want), tc.want)
			}
			for i, w := range tc.want {
				if got[i].EntityType != detector.EntityFIO || got[i].Value != w {
					t.Errorf("%q[%d]: got (%s, %q), want (FIO, %q)", tc.input, i, got[i].EntityType, got[i].Value, w)
				}
			}
		})
	}
}
