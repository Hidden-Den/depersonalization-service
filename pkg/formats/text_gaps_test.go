package formats

import (
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
)

// M18: gaps found on the open PII benchmarks (redmadrobot pii_benchmark, hivetrace pii-bench).

// processM18 masks in and checks that the masked text restores byte for byte.
func processM18(t *testing.T, in string) string {
	t.Helper()
	ts := anonymizer.NewTokenSession("s")
	got, pairs := ProcessFreeTextCell(ts, in)
	restored := got
	for _, p := range pairs {
		restored = strings.ReplaceAll(restored, p.Token, p.Original)
	}
	if restored != in {
		t.Errorf("restore %q -> %q", in, restored)
	}
	return got
}

func TestFreeText_M18_LeaksClosed(t *testing.T) {
	// text -> fragments that must not survive
	cases := []struct {
		in     string
		leaked []string
	}{
		// Labeled numbers with failing check digits.
		{"Для маткапитала потребуется СНИЛС 123|456|78901.", []string{"78901"}},
		{"Номер моего страхового счёта: 789 - 123 - 456 07.", []string{"456 07"}},
		{"Оператор просит назвать полис ОМС 1234,5678,90123456.", []string{"90123456"}},
		{"Пополнил банковскую карту 4111+1111+1111+1112 наличными.", []string{"1112"}},
		// Passport with series and number apart.
		{"В анкете указал серию 43 21, а номер паспорта 987654.", []string{"43 21", "987654"}},
		{"Ваш ИНН 7707083893, а серия паспорта 4514 и номер 123456.", []string{"4514", "123456"}},
		{"Паспорт: Серия - 0022, номер - 778899.", []string{"0022", "778899"}},
		{"В договоре мой паспорт 45=12=123456 указан верно.", []string{"123456"}},
		// Military ID, birth certificate, driver's license.
		{"Мам, ты не видела мой военник? Там вроде серия МЗ, номер 0045678.", []string{"МЗ", "0045678"}},
		{"Отдел кадров просит ваенный билет АГ 7654321 для постановки на учет.", []string{"7654321"}},
		{"Нашла свидетельство о рождении. Серия III - КЛ, номер 987654.", []string{"III - КЛ", "987654"}},
		{"Подскажите, как поменять свидетельство о рождении II,АВ,123456.", []string{"123456"}},
		{"Штраф выписан на водительское удостоверение 99--АА--123456.", []string{"123456"}},
		{"Права серии 77 15, а номер удостоверения 543210.", []string{"77 15", "543210"}},
		// Lowercase first name and surname.
		{"насчёт кандидата сергея иванова — проверьте", []string{"сергея", "иванова"}},
		{"меня зовут анна смирнова, я пыталась подтвердить личность", []string{"анна", "смирнова"}},
		// Addresses without a street marker, city before, building parts after.
		{"в заказе указан адрес Речная 63", []string{"Речная 63"}},
		{"у нас в офисе на тверской 25 сегодня собеседование", []string{"тверской 25"}},
		{"доставьте на казань, чернышевского 78, кв 45, спс", []string{"казань", "чернышевского", "кв 45"}},
		{"Ирина Лебедева на Гагарина 33 корпус 2", []string{"Гагарина", "корпус 2"}},
		{"Объект Тюмень, ул. Республики, д. 78, кв. 12, подъезд 1.", []string{"Тюмень", "подъезд 1"}},
		{"адрес офиса Воронеж, Плехановская 34", []string{"Воронеж", "Плехановская"}},
		// A personal bank account gets the account token.
		{"Счёт 40817810500000067890, получатель Данилов Егор", []string{"40817810500000067890"}},
	}
	for _, c := range cases {
		got := processM18(t, c.in)
		for _, l := range c.leaked {
			if strings.Contains(got, l) {
				t.Errorf("%q -> %q: %q left", c.in, got, l)
			}
		}
	}
	if got := processM18(t, "Счёт 40817810500000067890"); !strings.Contains(got, "[Счёт_") {
		t.Errorf("personal account token: %q", got)
	}
}

func TestFreeText_M18_NotPersonalDataKept(t *testing.T) {
	keep := []string{
		// Organizations' numbers are not personal data.
		"Поставщик ООО «Ромашка», ИНН 7707083893, р/с 40702810900000012345, к/с 30101810400000000225.",
		// Other policies and certificates, other numbers next to a document's name.
		"Полис ОСАГО 1234567890123456 продлён.",
		"Свидетельство на товарный знак № 123456 выдано в марте.",
		"Подали заявление на водительское удостоверение. Номер вашего заявления: № 887766.",
		// Prepositions and amounts are not addresses.
		"Ошибка на строке 137 при сборке.",
		"Оценка находится в диапазоне от 0 до 10.",
		"Приеду завтра 5 числа.",
		"Тренировки на неделе 2 раза.",
		"Доставка заказа 1234 займёт два дня.",
		"Скидка на основной 15 процентов.",
		// Lowercase common words are not names.
		"вера в успех и роман с продуктом",
	}
	for _, in := range keep {
		if got := processM18(t, in); got != in {
			t.Errorf("%q changed: %q", in, got)
		}
	}
}

// Text documents (.txt, .docx, .odt, .pdf) get the same rules as «Текст» cells, without
// the categories switched off.
func TestDocumentText_M18(t *testing.T) {
	text := "меня зовут анна смирнова, адрес Речная 63, работодатель ИНН 7707083893"
	types := func(disabled map[string]bool) map[string]string {
		got := map[string]string{}
		for _, m := range FindDocumentTextMatches(text, disabled, nil) {
			got[string(m.EntityType)] = m.Value
		}
		return got
	}
	got := types(nil)
	if got["FIO"] != "анна смирнова" || got["ADDRESS"] != "Речная 63" || got["INN"] != "" {
		t.Errorf("document matches: %v", got)
	}
	if got := types(map[string]bool{"ADDRESS": true}); got["ADDRESS"] != "" || got["FIO"] == "" {
		t.Errorf("ADDRESS switched off: %v", got)
	}
	if tt := TokenTypeForMatch("BANK_CARD", "40817810500000067890"); tt != anonymizer.TokenBankAcct {
		t.Errorf("personal account token type: %v", tt)
	}
}
