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
