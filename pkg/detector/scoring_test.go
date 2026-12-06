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
		cands := FindTextCandidates("счёт 77070838931", nil)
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
		if got := FindTextMatches("счёт 77070838931"); len(got) != 0 {
			t.Errorf("expected 0 matches, got %+v", got)
		}
	})

	t.Run("phone_outranks_inn10", func(t *testing.T) {
		// 11-digit phone where a 10-digit slice is a valid INN-10 must remain PHONE.
		matches := FindTextMatches("звонить 87707083893")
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
		for _, c := range cands {
			if c.Score < 0 || c.Score > 1 {
				t.Errorf("candidate score out of [0,1]: %+v", c)
			}
			if c.Type == EntityPhone {
				t.Errorf("disabled PHONE should not emit candidates: %+v", c)
			}
		}
	})
}
