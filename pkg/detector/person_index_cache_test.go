package detector

import (
	"fmt"
	"testing"
)

// Persons beyond the old 20 000 cap used to be added again and again.
func TestPersonIndexDeduplicatesLargeSheets(t *testing.T) {
	idx := NewPersonIndex()
	const people = 25000
	name := func(i int) string {
		return fmt.Sprintf("Тестов%c%c%c Иван Петрович", 'а'+rune(i%30), 'а'+rune(i/30%30), 'а'+rune(i/900))
	}
	for range 2 {
		for i := range people {
			idx.AddColumnValue(EntityFIO, name(i))
		}
	}
	if idx.Len() != people {
		t.Errorf("Len() = %d, want %d", idx.Len(), people)
	}
}

func TestFindTextMatchesInContextCache(t *testing.T) {
	idx := NewPersonIndex()
	const text = "Передать Бондарчуку документы"
	if got := FindTextMatchesInContext(text, nil, idx); len(got) != 0 {
		t.Fatalf("unexpected %v", got)
	}
	idx.AddColumnValue(EntityFIO, "Бондарчук Сергей Петрович")
	first := FindTextMatchesInContext(text, nil, idx)
	if len(first) != 1 {
		t.Fatalf("a new person must invalidate the cache: %v", first)
	}
	first[0].Value = "spoiled"
	again := FindTextMatchesInContext(text, nil, idx)
	if len(again) != 1 || again[0].Value == "spoiled" {
		t.Errorf("caller changed the cache: %v", again)
	}
	if got := FindTextMatchesInContext(text, map[string]bool{"FIO": true}, idx); len(got) != 0 {
		t.Errorf("disabled types must bypass the cache: %v", got)
	}
}
