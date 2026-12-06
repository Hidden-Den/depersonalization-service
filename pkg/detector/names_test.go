package detector

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func fioValues(matches []TextMatch) []string {
	var out []string
	for _, m := range matches {
		if m.EntityType == EntityFIO {
			out = append(out, m.Value)
		}
	}
	return out
}

func TestNameSurname_Declensions(t *testing.T) {
	cases := map[string]string{
		"Перезвоните Иванову Петру по номеру":     "Иванову Петру",
		"передать Анне Смирновой срочно":          "Анне Смирновой",
		"со слов Петрова Сергея, клиент жалуется": "Петрова Сергея",
		"встреча с Ивановым Петром завтра":        "Ивановым Петром",
		"Мария Кузнецова звонила":                 "Мария Кузнецова",
		"Ольге Белых передали":                    "Ольге Белых",
		"Сергей Петровский-Ковалёв подписал":      "Сергей Петровский-Ковалёв",
		"Клиент Бойко Анна":                       "Бойко Анна",
		"Гречко Сергей звонил":                    "Гречко Сергей",
	}
	for text, want := range cases {
		got := fioValues(FindTextMatches(text))
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%q: want exactly FIO [%q], got %v", text, want, got)
		}
	}
}

func TestNameSurname_FalsePositives(t *testing.T) {
	for _, text := range []string{
		"Ростелеком Москва не отвечает",
		"Пётр Первый основал город",
		"Оператор Сидорова не ответила",
		"Петру позвонили вчера",
		"Анна сказала что всё хорошо",
		"Новый Год Санкт Петербург",
		"Договор Иван подписал",
		"Стороны Анна согласовали",
		"Только Анна пришла на встречу",
		"Далеко Елена не уехала",
		"Магазин Ольги закрыт",
		"Бензин Петра",
		"Ленинградская Ольга",
		"Московская Анна",
	} {
		if got := fioValues(FindTextMatches(text)); len(got) != 0 {
			t.Errorf("%q: unexpected FIO %v", text, got)
		}
	}
}

func TestIsFirstNameForm(t *testing.T) {
	for _, w := range []string{
		"Пётр", "Петр", "Петра", "Петру", "Петром", "Петре",
		"Анна", "Анны", "Анне", "Анну", "Анной",
		"Сергей", "Сергею",
		"Мария", "Марии", "Марию",
		"Ильи", "Никите", "Любови",
	} {
		if !IsFirstNameForm(w) {
			t.Errorf("%q should be a first-name form", w)
		}
	}
	for _, w := range []string{"Москва", "Первый", "Иванов", "Клиент"} {
		if IsFirstNameForm(w) {
			t.Errorf("%q must not be a first-name form", w)
		}
	}
}

func TestIsSurnameForm(t *testing.T) {
	for _, w := range []string{
		"Иванову", "Ивановой", "Ивановым", "Смирновой",
		"Петровская", "Петровскому", "Белых", "Шевченко", "Ковальчук",
	} {
		if !IsSurnameForm(w) {
			t.Errorf("%q should be a surname form", w)
		}
	}
	for _, w := range []string{"Москва", "Первый", "Анна", "Клиент"} {
		if IsSurnameForm(w) {
			t.Errorf("%q must not be a surname form", w)
		}
	}
}

func TestWRK159_FIOVariantsAndOffsets(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"caps_full", "ФИО заглавными: ИВАНОВ ИВАН ИВАНОВИЧ, подпись", []string{"ИВАНОВ ИВАН ИВАНОВИЧ"}},
		{"caps_only", "ПЕТРОВА АННА СЕРГЕЕВНА", []string{"ПЕТРОВА АННА СЕРГЕЕВНА"}},
		{"caps_non_fio", "ДОГОВОР ПОСТАВКИ № 5", nil},
		{"mixed_case", "ИВАНОВ Иван Иванович подписал", []string{"ИВАНОВ Иван Иванович"}},
		{"caps_with_initials", "Подписано ИВАНОВ И.И. и от ИВАНОВОЙ Е.", []string{"ИВАНОВ И.И.", "ИВАНОВОЙ Е."}},
		{"initials_no_space_2", "подписал И.И.Иванов вчера", []string{"И.И.Иванов"}},
		{"initials_no_space_1", "отвечает И.Иванов по заявке", []string{"И.Иванов"}},
		{"initials_case", "от Ивановой Е. и Петрову А.А. и Сидоровым П.П.", []string{"Ивановой Е.", "Петрову А.А.", "Сидоровым П.П."}},
		{"turkic_ogly", "Мамедов Эльчин Гусейн оглы", []string{"Мамедов Эльчин Гусейн оглы"}},
		{"turkic_kyzy", "Алиева Лейла Рашид кызы", []string{"Алиева Лейла Рашид кызы"}},
		{"turkic_uulu", "Осмонов Нурлан Бакыт уулу", []string{"Осмонов Нурлан Бакыт уулу"}},
		{"turkic_uly_gyzy", "Исмаилов Тимур Асан улы и Ахмедова Дильноза Рахим гызы", []string{"Исмаилов Тимур Асан улы", "Ахмедова Дильноза Рахим гызы"}},
		{"name_patronymic", "Добрый день, Анна Сергеевна! Передать Ивану Петровичу.", []string{"Анна Сергеевна", "Ивану Петровичу"}},
		{"role_kim", "Менеджер Ким Алексей передал", []string{"Ким Алексей"}},
		{"role_exec", "Исполнитель Гарипова Лейсан Ильдаровна", []string{"Гарипова Лейсан Ильдаровна"}},
		{"role_init_1", "Заявитель Ким Е. подал заявление", []string{"Ким Е."}},
		{"cis_female_declension", "Для Айгули Сафиной и с Айгулью, от Лейсан Валиевой и Алсу Каримовой", []string{"Айгули Сафиной", "Лейсан Валиевой", "Алсу Каримовой"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			matches := FindTextMatches(tc.text)
			got := fioValues(matches)
			if !slices.Equal(got, tc.want) {
				t.Errorf("%q: got FIO %v, want %v (all=%+v)", tc.text, got, tc.want, matches)
			}
			for _, m := range matches {
				if tc.text[m.Start:m.End] != m.Value {
					t.Fatalf("%q: byte slice %q != %q (%d..%d)", tc.text, tc.text[m.Start:m.End], m.Value, m.Start, m.End)
				}
			}
		})
	}
}

func TestWRK159_RegionalNamesMinimum(t *testing.T) {
	ensureNamesLoaded()
	total := len(maleGivenNames) + len(femaleGivenNames)
	// Baseline had 655 entries (359 male + 296 female); WRK-159 requires >= 300 added.
	if total < 955 {
		t.Errorf("expected at least 955 total given names (+300 new), got %d", total)
	}
	for _, name := range []string{
		"Лейсан", "Ильнура", "Ильдусу", "Фаридом", "Эльмире", "Гульшат",
		"Азата", "Рустема", "Алсу", "Динару", "Эльчин", "Нурлана",
		"Айжан", "Дильнозе", "Тимерлана", "Айгуль", "Айгули", "Айгулью",
	} {
		if !IsFirstNameForm(name) {
			t.Errorf("expected IsFirstNameForm(%q) = true", name)
		}
	}
}

func TestWRK173_EmbeddedDicts(t *testing.T) {
	ensureNamesLoaded()

	// 1. Dictionary size constraints (WRK-173: 5-10k surnames).
	rawSurnames := loadDictLines("dict/surnames.txt", 7500)
	if len(rawSurnames) < 5000 || len(rawSurnames) > 10000 {
		t.Fatalf("expected 5000..10000 surnames in surnames.txt, got %d", len(rawSurnames))
	}
	for _, w := range rawSurnames {
		if _, blocked := surnameStoplist[w]; blocked {
			t.Errorf("surnames.txt must not contain stoplist word %q", w)
		}
		if _, isName := firstNameForms[w]; isName && w != "ким" {
			t.Errorf("surnames.txt contains given-name form %q", w)
		}
	}

	// 2. Surname declension rules (WRK-173).
	for _, w := range []string{
		"Ким", "Цой", "Шоу",
		"Греф", "Грефа", "Грефу", "Грефом",
		"Бондарь", "Бондаря", "Бондарю", "Бондарем",
		"Мельник", "Мельника", "Мельнику", "Мельником",
		"Шмидт", "Шмидта", "Шмидту",
	} {
		if !IsSurnameForm(w) {
			t.Errorf("IsSurnameForm(%q) = false, want true", w)
		}
	}

	// Hyphenated surnames with different component form counts must emit mixed inflections.
	hyphForms := BuildSurnameForms("Петровский-Ковалёв")
	if !slices.Contains(hyphForms, "петровскому-ковалеву") {
		t.Errorf("expected petrovskomu-kovalevu in BuildSurnameForms, got %v", hyphForms)
	}

	// Indeclinables must not generate inflected forms.
	for _, base := range []string{"Ким", "Цой", "Шоу", "Шевченко", "Зима"} {
		forms := BuildSurnameForms(base)
		if len(forms) != 1 || forms[0] != normalizeYo(base) {
			t.Errorf("BuildSurnameForms(%q) = %v, want single indeclinable form", base, forms)
		}
	}

	// 3. Ambiguous surnames: rejected standalone, allowed adjacent to name/initials/patronymic.
	for _, w := range []string{
		"Волк", "Мороз", "Орёл", "Орел", "Кузнец", "Лебедь",
		"Соловей", "Жук", "Гусь", "Коваль", "Круглый", "Медведь", "Заяц",
	} {
		if IsSurnameForm(w) {
			t.Errorf("ambiguous surname %q must return IsSurnameForm=false standalone", w)
		}
		if !IsAmbiguousSurnameForm(w) {
			t.Errorf("expected IsAmbiguousSurnameForm(%q) = true", w)
		}
		if !IsSurnameOrAmbiguousForm(w) {
			t.Errorf("expected IsSurnameOrAmbiguousForm(%q) = true", w)
		}
	}

	// 4. End-to-end FIO detection examples from WRK-173.
	cases := []struct {
		name string
		text string
		want []string
	}{
		{"tsoi", "Цой Виктор", []string{"Цой Виктор"}},
		{"kim", "Ким Алексей", []string{"Ким Алексей"}},
		{"gref", "Греф Герман", []string{"Греф Герман"}},
		{"bondar_dative", "передал Бондарю Ивану", []string{"Бондарю Ивану"}},
		{"shmidt", "Шмидт Андрей", []string{"Шмидт Андрей"}},
		{"melnik_female", "Мельник Ирина", []string{"Мельник Ирина"}},
		{"moroz_full", "Мороз Анна Петровна", []string{"Мороз Анна Петровна"}},
		{"moroz_weather", "Мороз усилился", nil},
		{"wolf_fairytale", "Волк и семеро козлят", nil},
		{"wolf_initials", "Волк И. А. подписал", []string{"Волк И. А."}},
		{"winter_non_name", "Зимой Анна пришла", nil},
		{"round_table", "Круглый стол", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fioValues(FindTextMatches(tc.text))
			if !slices.Equal(got, tc.want) {
				t.Errorf("FindTextMatches(%q) FIO = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestWRK173_DictMemoryBudgetHelper(t *testing.T) {
	if os.Getenv("DEP_TEST_DICT_MEM_SUBPROC") != "1" {
		return
	}
	runtime.GC()
	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)

	ensureNamesLoaded()

	runtime.GC()
	runtime.ReadMemStats(&mAfter)

	var retained uint64
	if mAfter.HeapAlloc > mBefore.HeapAlloc {
		retained = mAfter.HeapAlloc - mBefore.HeapAlloc
	}
	t.Logf("RETAINED_BYTES=%d surnames=%d ambiguous=%d firstNames=%d",
		retained, len(dictSurnameForms), len(ambiguousSurnameForms), len(firstNameForms))
}

func TestWRK173_DictMemoryBudget(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.v", "-test.run=^TestWRK173_DictMemoryBudgetHelper$")
	cmd.Env = append(os.Environ(), "DEP_TEST_DICT_MEM_SUBPROC=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("subprocess failed: %v\n%s", err, string(out))
	}
	var retained uint64
	found := false
	for _, line := range strings.Split(string(out), "\n") {
		if idx := strings.Index(line, "RETAINED_BYTES="); idx >= 0 {
			rest := line[idx+len("RETAINED_BYTES="):]
			fields := strings.Fields(rest)
			if len(fields) > 0 {
				v, convErr := strconv.ParseUint(fields[0], 10, 64)
				if convErr == nil {
					retained = v
					found = true
					break
				}
			}
		}
	}
	if !found {
		t.Fatalf("could not parse RETAINED_BYTES from subprocess output:\n%s", string(out))
	}
	const limit = 10 * 1024 * 1024 // 10 MB
	t.Logf("production ensureNamesLoaded() retained heap: %.2f MB (%d bytes)",
		float64(retained)/(1024*1024), retained)
	if retained > limit {
		t.Errorf("dictionary heap %d bytes exceeds 10 MB limit (%d)", retained, limit)
	}
}
