package detector

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// A prefilter may only skip a regex that has no match in the text.
func TestPrefilterNeverHidesMatch(t *testing.T) {
	texts := []string{
		"Подписал Иванов Иван", "ИП Петров П.П.", "ГРАЖДАНИН РФ Сидоров Иван Петрович",
		"контактное лицо: Ким А.", "физ. лицо Волков Иван", "Владельцу Зайцеву Ивану",
		"Мамедов Али Гасан оглы", "ИВАНОВ И.И.", "И.И. ПЕТРОВ", "И.И. Петров",
		"ул. Ленина, лит. А", "Адрес регистрации: Москва, улица Ленина, дом пять",
		"место жительства: Тверь, проспект Мира, дом", "123456, г. Москва, ул. Мира, д. 5",
		"ПРОЖИВАЮЩИЙ: г. Тверь, ул. Мира, д. 5",
	}
	for _, stem := range PersonRoleStems {
		for _, end := range []string{"", "а", "у", "ь", "я", "ий", "ый", "ец"} {
			texts = append(texts, strings.ToUpper(stem)+end+": Иванов Иван", stem+end+" Иванов И.И.")
		}
	}
	rules := map[*regexp.Regexp]EntityType{
		ReFIOPrefixed: EntityFIO, ReFIOPrefixedInitials: EntityFIO, ReFIOTurkic: EntityFIO,
		ReFIOInitials1: EntityFIO, ReFIOInitials2: EntityFIO,
		ReFIOInitialsCaps1: EntityFIO, ReFIOInitialsCaps2: EntityFIO,
		ReAddressPrefixed: EntityAddress, ReAddressPostal: EntityAddress, ReAddressStreet: EntityAddress,
	}
	matched := make(map[*regexp.Regexp]bool)
	for _, text := range texts {
		pre := newTextPrefilter(text)
		for re, et := range rules {
			if re.MatchString(text) {
				matched[re] = true
				if !pre.mayMatch(re, et) {
					t.Errorf("prefilter hides a match of %.60s in %q", re, text)
				}
			}
		}
	}
	for re := range rules {
		if !matched[re] {
			t.Errorf("no sample text exercises %.60s", re)
		}
	}
}

func TestPersonIndexQueueBatchesAndConcurrentReads(t *testing.T) {
	idx := NewPersonIndex()
	const n = personIndexBatchTexts + 100
	for i := range n {
		idx.AddText(fmt.Sprintf("Заявка %d от Бондарчук Сергей Петрович", i))
	}
	idx.AddText("Согласовано: Кузнецов Иван Андреевич")

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := idx.Len(); got != 2 {
				t.Errorf("Len() = %d, want 2", got)
			}
			if got := FindTextMatchesInContext("Передать Кузнецову документы", nil, idx); len(got) != 1 {
				t.Errorf("mention of a queued person not found: %v", got)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkPersonIndexAddText(b *testing.B) {
	for i := 0; b.Loop(); i++ {
		idx := NewPersonIndex()
		for j := range 1000 {
			idx.AddText(fmt.Sprintf("Звонил Волков И.И., просил перенести встречу %d. Настройка на объекте", j))
		}
		idx.Len()
	}
}
