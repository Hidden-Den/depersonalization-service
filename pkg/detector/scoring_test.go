package detector

import (
	"slices"
	"testing"
)

func TestWRK174_FindTextCandidates_OrderRejectionAndSignals(t *testing.T) {
	cands := FindTextCandidates("Заказ 1234 567890", nil)
	var found *Candidate
	for i := range cands {
		if cands[i].Type == EntityPassport && cands[i].Value == "1234 567890" {
			found = &cands[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected PASSPORT candidate for 'Заказ 1234 567890', got %+v", cands)
	}
	if !slices.Contains(found.Signals, "ctx-:заказ") {
		t.Errorf("expected signal 'ctx-:заказ' in %v", found.Signals)
	}
	if found.Score >= DefaultThreshold {
		t.Errorf("expected score < %.2f for excluded order number, got %.3f", DefaultThreshold, found.Score)
	}
	if got := FindTextMatches("Заказ 1234 567890"); len(got) != 0 {
		t.Errorf("expected no matches for 'Заказ 1234 567890', got %+v", got)
	}
}

func TestWRK174_ScoringSignalsAndPriorities(t *testing.T) {
	t.Run("passport_series_and_sku_exclusion", func(t *testing.T) {
		cands := FindTextCandidates("Артикул 2023-123456", nil)
		var found *Candidate
		for i := range cands {
			if cands[i].Type == EntityPassport {
				found = &cands[i]
				break
			}
		}
		if found == nil {
			t.Fatalf("expected PASSPORT candidate, got %+v", cands)
		}
		if !slices.Contains(found.Signals, "checksum:ok") || !slices.Contains(found.Signals, "ctx-:артикул") {
			t.Errorf("unexpected signals: %v", found.Signals)
		}
		if found.Score >= DefaultThreshold {
			t.Errorf("expected score < %.2f, got %.3f", DefaultThreshold, found.Score)
		}
	})

	t.Run("long_inn_account_not_phone", func(t *testing.T) {
		if got := FindTextMatches("счёт 77070838931"); len(got) != 1 || got[0].EntityType != EntityPhone {
			t.Errorf("expected PHONE for bare 'счёт 77070838931' per M10.1 spec, got %+v", got)
		}
		cands := FindTextCandidates("счёт № 77070838931", nil)
		var phoneCand *Candidate
		for i := range cands {
			if cands[i].Type == EntityPhone {
				phoneCand = &cands[i]
				break
			}
		}
		if phoneCand == nil {
			t.Fatalf("expected suppressed PHONE candidate, got %+v", cands)
		}
		if !slices.Contains(phoneCand.Signals, "ctx-:счет") {
			t.Errorf("expected 'ctx-:счет' signal, got %v", phoneCand.Signals)
		}
		if phoneCand.Score >= DefaultThreshold {
			t.Errorf("expected suppressed score < %.2f, got %.3f", DefaultThreshold, phoneCand.Score)
		}
		if got := FindTextMatches("счёт № 77070838931"); len(got) != 0 {
			t.Errorf("expected 0 matches, got %+v", got)
		}
	})

	t.Run("phone_outranks_inn10", func(t *testing.T) {
		// Phone "+7 7707083893" contains a 10-digit valid INN-10 ("7707083893"), so both PHONE
		// and INN candidates are emitted and overlap resolution must pick PHONE.
		const sample = "звонить +7 7707083893"
		cands := FindTextCandidates(sample, nil)
		var sawPhone, sawINN bool
		for _, c := range cands {
			if c.Type == EntityPhone {
				sawPhone = true
			}
			if c.Type == EntityINN {
				sawINN = true
			}
		}
		if !sawPhone || !sawINN {
			t.Fatalf("expected both PHONE and INN candidates in %q, got %+v", sample, cands)
		}
		matches := FindTextMatches(sample)
		if len(matches) != 1 || matches[0].EntityType != EntityPhone {
			t.Fatalf("expected single PHONE match, got %+v", matches)
		}
	})

	t.Run("dict_fio_reaches_anchor_threshold", func(t *testing.T) {
		for _, text := range []string{"Ким Алексей подготовил", "Цой Виктор выступил"} {
			cands := FindTextCandidates(text, nil)
			var fioCand *Candidate
			for i := range cands {
				if cands[i].Type == EntityFIO {
					fioCand = &cands[i]
					break
				}
			}
			if fioCand == nil {
				t.Fatalf("%q: expected FIO candidate, got %+v", text, cands)
			}
			if !slices.Contains(fioCand.Signals, "dict:name") || !slices.Contains(fioCand.Signals, "dict:surname") {
				t.Errorf("%q: expected dict:name and dict:surname in %v", text, fioCand.Signals)
			}
			if fioCand.Score < 0.8 {
				t.Errorf("%q: expected anchor score >= 0.8, got %.3f", text, fioCand.Score)
			}
		}
	})

	t.Run("name_patronymic_below_anchor_threshold", func(t *testing.T) {
		cands := FindTextCandidates("Уважаемый Иван Сергеевич, добрый день", nil)
		var fioCand *Candidate
		for i := range cands {
			if cands[i].Type == EntityFIO {
				fioCand = &cands[i]
				break
			}
		}
		if fioCand == nil {
			t.Fatalf("expected FIO candidate, got %+v", cands)
		}
		if fioCand.Score < DefaultThreshold || fioCand.Score >= 0.8 {
			t.Errorf("expected score in [0.5, 0.8) for Name+Patronymic alone, got %.3f", fioCand.Score)
		}
	})

	t.Run("score_bounds_and_disabled", func(t *testing.T) {
		cands := FindTextCandidates("ИНН 7707083893, тел. +7 (916) 123-45-67", map[string]bool{"PHONE": true})
		sawINN := false
		for _, c := range cands {
			if c.Score < 0 || c.Score > 1 {
				t.Errorf("candidate score out of [0,1]: %+v", c)
			}
			if c.Type == EntityINN {
				sawINN = true
			}
			if c.Type == EntityPhone {
				t.Errorf("disabled PHONE should not emit candidates: %+v", c)
			}
		}
		if !sawINN {
			t.Fatalf("expected at least one INN candidate when only PHONE is disabled, got %+v", cands)
		}
	})

	t.Run("resolve_overlaps_large_cluster", func(t *testing.T) {
		// 2000 overlapping candidates inside a single cluster (all overlap with span [0, 4000)).
		cands := make([]scoredCandidate, 0, 2001)
		for i := 0; i < 2000; i++ {
			cands = append(cands, scoredCandidate{
				Start: i * 2,
				End:   i*2 + 3,
				Type:  EntityFIO,
				Score: 0.70,
			})
		}
		cands = append(cands, scoredCandidate{
			Start: 0,
			End:   4000,
			Type:  EntityAddress,
			Score: 0.90,
		})
		resolved := resolveCandidateOverlaps(cands)
		if len(resolved) != 1 || resolved[0].Start != 0 || resolved[0].End != 4000 {
			t.Fatalf("expected single winning span [0, 4000), got %+v", resolved)
		}
	})
}

func TestWRK177_DetectorDocFixes(t *testing.T) {
	t.Run("address_prefix_stops_at_colon", func(t *testing.T) {
		matches := FindTextMatches("адрес для ответа: г. Казань, ул. Озерная, д. 9, кв. 44")
		if len(matches) != 1 || matches[0].EntityType != EntityAddress ||
			matches[0].Value != "г. Казань, ул. Озерная, д. 9, кв. 44" {
			t.Fatalf("unexpected address matches: %+v", matches)
		}
	})

	t.Run("adverbs_not_swallowed_into_fio", func(t *testing.T) {
		idx := NewPersonIndex()
		idx.AddText("Бондарь Наталия Сергеевна и Ткачёв Роман Александрович подписали акт.")
		matches := FindTextMatchesInContext("Также Наталия Сергеевна и Дополнительно Роман Александрович проверят отчёт.", nil, idx)
		var fios []string
		for _, m := range matches {
			if m.EntityType == EntityFIO {
				fios = append(fios, m.Value)
			}
		}
		if len(fios) != 2 || fios[0] != "Наталия Сергеевна" || fios[1] != "Роман Александрович" {
			t.Fatalf("expected clean Name+Patronymic FIOs without adverbs, got %v", fios)
		}
	})

	t.Run("messenger_cue_detects_at_handle", func(t *testing.T) {
		matches := FindTextMatches("канал связи: мессенджер @elena_sokolova_test")
		if len(matches) != 1 || matches[0].EntityType != EntityAccount || matches[0].Value != "@elena_sokolova_test" {
			t.Fatalf("unexpected account matches: %+v", matches)
		}
	})
}
