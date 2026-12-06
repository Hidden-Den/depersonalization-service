package detector

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var firstNameForms map[string]struct{}

func normalizeYo(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "ё", "е")
}

func addNameForm(form string) {
	if form == "" {
		return
	}
	firstNameForms[normalizeYo(form)] = struct{}{}
}

func isSibilantOrVelar(r rune) bool {
	switch r {
	case 'г', 'к', 'х', 'ж', 'ш', 'ч', 'щ':
		return true
	}
	return false
}

func isSibilant(r rune) bool {
	switch r {
	case 'ж', 'ш', 'ч', 'щ', 'ц':
		return true
	}
	return false
}

func addMaleNameDeclensions(name string) {
	norm := normalizeYo(name)
	addNameForm(norm)

	// Irregular fleeting-vowel names
	switch norm {
	case "петр":
		for _, f := range []string{"петра", "петру", "петром", "петре"} {
			addNameForm(f)
		}
		return
	case "павел":
		for _, f := range []string{"павла", "павлу", "павлом", "павле"} {
			addNameForm(f)
		}
		return
	case "лев":
		for _, f := range []string{"льва", "льву", "львом", "льве"} {
			addNameForm(f)
		}
		return
	}

	if strings.HasSuffix(norm, "ий") {
		stem := strings.TrimSuffix(norm, "ий")
		for _, suf := range []string{"ия", "ию", "ием", "ии"} {
			addNameForm(stem + suf)
		}
		return
	}
	if strings.HasSuffix(norm, "й") {
		stem := strings.TrimSuffix(norm, "й")
		for _, suf := range []string{"я", "ю", "ем", "е"} {
			addNameForm(stem + suf)
		}
		return
	}
	if strings.HasSuffix(norm, "ь") {
		stem := strings.TrimSuffix(norm, "ь")
		for _, suf := range []string{"я", "ю", "ем", "е"} {
			addNameForm(stem + suf)
		}
		return
	}
	if strings.HasSuffix(norm, "а") || strings.HasSuffix(norm, "я") {
		addAYaDeclensions(norm)
		return
	}

	// Vowel-ending male names (Али, Дато, Гиорги, Торнике) are indeclinable in Russian.
	lastRune, _ := utf8.DecodeLastRuneInString(norm)
	switch lastRune {
	case 'и', 'у', 'о', 'е', 'э', 'ю', 'ы':
		return
	}
	addNameForm(norm + "а")
	addNameForm(norm + "у")
	addNameForm(norm + "ом")
	if isSibilant(lastRune) {
		addNameForm(norm + "ем")
	}
	addNameForm(norm + "е")
}

// addFemaleNameDeclensions adds Russian case forms for female given names.
// Female names ending in a consonant (Лейсан, Гульшат, Айжан) or non-а/я vowel
// (Алсу, Нино) are indeclinable. Female names ending in -ь (Любовь, Айгуль,
// Гузель) take the third-declension "Любовь" pattern (-и, -ью) alongside the
// indeclinable base form.
func addFemaleNameDeclensions(name string) {
	norm := normalizeYo(name)
	addNameForm(norm)

	if strings.HasSuffix(norm, "ия") {
		stem := strings.TrimSuffix(norm, "ия")
		for _, suf := range []string{"ии", "ию", "ией", "иею"} {
			addNameForm(stem + suf)
		}
		return
	}
	if strings.HasSuffix(norm, "ья") {
		stem := strings.TrimSuffix(norm, "ья")
		for _, suf := range []string{"ьи", "ье", "ью", "ьей", "ьею"} {
			addNameForm(stem + suf)
		}
		return
	}
	if strings.HasSuffix(norm, "ь") {
		stem := strings.TrimSuffix(norm, "ь")
		addNameForm(stem + "и")
		addNameForm(stem + "ью")
		return
	}
	if strings.HasSuffix(norm, "а") || strings.HasSuffix(norm, "я") {
		addAYaDeclensions(norm)
	}
}

func addAYaDeclensions(norm string) {
	if strings.HasSuffix(norm, "ья") {
		stem := strings.TrimSuffix(norm, "ья")
		for _, suf := range []string{"ьи", "ье", "ью", "ьей", "ьею"} {
			addNameForm(stem + suf)
		}
		return
	}
	if strings.HasSuffix(norm, "я") {
		stem := strings.TrimSuffix(norm, "я")
		for _, suf := range []string{"и", "е", "ю", "ей", "ею"} {
			addNameForm(stem + suf)
		}
		return
	}
	if strings.HasSuffix(norm, "а") {
		stem := strings.TrimSuffix(norm, "а")
		lastRune, _ := utf8.DecodeLastRuneInString(stem)
		if isSibilantOrVelar(lastRune) {
			addNameForm(stem + "и")
		} else {
			addNameForm(stem + "ы")
		}
		addNameForm(stem + "е")
		addNameForm(stem + "у")
		addNameForm(stem + "ой")
		addNameForm(stem + "ою")
		if isSibilant(lastRune) {
			addNameForm(stem + "ей")
			addNameForm(stem + "ею")
		}
	}
}

func init() {
	firstNameForms = make(map[string]struct{}, 2500)
	for _, n := range maleGivenNames {
		addMaleNameDeclensions(n)
	}
	for _, n := range femaleGivenNames {
		addFemaleNameDeclensions(n)
	}
}

func isCapitalizedPart(s string) bool {
	runes := []rune(s)
	if len(runes) < 2 {
		return false
	}
	if !unicode.IsUpper(runes[0]) {
		return false
	}
	for _, r := range runes[1:] {
		if !unicode.IsLower(r) {
			return false
		}
	}
	return true
}

// IsFirstNameForm reports whether word is a capitalized case form of a known Russian given name.
func IsFirstNameForm(word string) bool {
	if !isCapitalizedPart(word) {
		return false
	}
	_, ok := firstNameForms[normalizeYo(word)]
	return ok
}

// surnameStoplist lists capitalized non-surname words (toponyms, organizations, ordinals, adjectives)
// that must not be treated as surnames. Keep lowercase with ё normalized to е.
var surnameStoplist = map[string]struct{}{
	"москва": {}, "россия": {}, "ростелеком": {}, "сбербанк": {},
	"петербург": {}, "санкт": {}, "первый": {}, "второй": {},
	"третий": {}, "новый": {}, "великий": {}, "мтс": {},
	"билайн": {}, "мегафон": {}, "газпром": {}, "яндекс": {},
	"ленин": {}, "сибирь": {},
}

var (
	// Adjectival surname stems (ск, цк) take adjectival case endings.
	adjSurnameEndings = []string{
		"ого", "ому", "ою", "ую", "ая", "ое", "ее", "ий", "ой", "им", "ым", "ом", "их", "ых", "ие", "ые",
	}
	// Possessive surname stems (ов, ев, ин, ын) take noun/possessive endings.
	possSurnameEndings = []string{
		"", "а", "у", "ым", "ом", "е", "ой", "ою", "ы",
	}
	// Consonant-ending stems (ук, юк, ман) take standard masculine noun endings.
	nounSurnameEndings = []string{
		"", "а", "у", "ом", "е", "ы",
	}

	// Common nouns ending in -ин/-ов/-ев that must not be treated as possessive surnames (including case forms).
	possessiveCommonNouns = map[string]struct{}{
		"магазин": {}, "бензин": {}, "карантин": {}, "витамин": {}, "логин": {},
		"керосин": {}, "пингвин": {}, "апельсин": {}, "мандарин": {}, "графин": {},
		"камин": {}, "кувшин": {}, "господин": {}, "гражданин": {}, "один": {},
		"блин": {}, "клин": {}, "кофеин": {}, "протеин": {}, "аспирин": {},
		"готов": {}, "здоров": {}, "остров": {}, "покров": {}, "улов": {},
		"плов": {}, "гнев": {}, "посев": {}, "напев": {},
	}

	// Toponym and common adjective stems (before adjectival ending) that must not be treated as surnames.
	blockedAdjStems = []string{
		"московск", "ленинградск", "петербургск", "новосибирск", "свердловск",
		"нижегородск", "краснодарск", "самарск", "тверск", "тульск", "курск",
		"омск", "томск", "российск", "советск", "городск", "русск",
		"английск", "французск", "немецк", "итальянск", "китайск", "японск",
		"американск", "европейск", "областн", "районн", "федеральн",
		"детск", "женск", "мужск", "человеческ",
	}
)

func isBlockedAdjStem(stem string) bool {
	for _, prefix := range blockedAdjStems {
		if strings.HasPrefix(stem, prefix) {
			return true
		}
	}
	return false
}

func isCyrillicConsonant(r rune) bool {
	switch r {
	case 'а', 'е', 'ё', 'и', 'о', 'у', 'ы', 'э', 'ю', 'я', 'ь', 'ъ':
		return false
	}
	return r >= 'а' && r <= 'я'
}

func hasMinRunes(s string, min int) bool {
	return utf8.RuneCountInString(s) >= min
}

func isSingleSurnameForm(word string) bool {
	if !isCapitalizedPart(word) || !hasMinRunes(word, 3) {
		return false
	}
	norm := normalizeYo(word)
	if _, blocked := surnameStoplist[norm]; blocked {
		return false
	}
	if _, isName := firstNameForms[norm]; isName {
		return false
	}

	// Adjectival: -ский/-цкий/-ской and their case forms (-ская, -скому, ...)
	for _, end := range adjSurnameEndings {
		if strings.HasSuffix(norm, end) {
			stem := strings.TrimSuffix(norm, end)
			if isBlockedAdjStem(stem) {
				continue
			}
			for _, suf := range []string{"ск", "цк"} {
				if strings.HasSuffix(stem, suf) && hasMinRunes(strings.TrimSuffix(stem, suf), 2) {
					return true
				}
			}
		}
	}

	// Possessive: -ов/-ев/-ёв/-ин/-ын
	if _, blocked := possessiveCommonNouns[norm]; blocked {
		return false
	}
	for _, end := range possSurnameEndings {
		if strings.HasSuffix(norm, end) {
			stem := strings.TrimSuffix(norm, end)
			if _, blocked := possessiveCommonNouns[stem]; blocked {
				continue
			}
			for _, suf := range []string{"ов", "ев", "ин", "ын"} {
				if strings.HasSuffix(stem, suf) && hasMinRunes(strings.TrimSuffix(stem, suf), 2) {
					return true
				}
			}
		}
	}

	// Indeclinable -ых/-их
	for _, suf := range []string{"ых", "их"} {
		if strings.HasSuffix(norm, suf) && hasMinRunes(strings.TrimSuffix(norm, suf), 2) {
			return true
		}
	}

	// -енко / -ко (after a consonant only, so adverbs like Только/Далеко are excluded)
	if strings.HasSuffix(norm, "енко") && hasMinRunes(strings.TrimSuffix(norm, "енко"), 2) {
		return true
	}
	if strings.HasSuffix(norm, "ко") {
		stem := strings.TrimSuffix(norm, "ко")
		if hasMinRunes(stem, 2) {
			lastRune, _ := utf8.DecodeLastRuneInString(stem)
			if isCyrillicConsonant(lastRune) {
				return true
			}
		}
	}

	// -ук / -юк / -ман
	for _, end := range nounSurnameEndings {
		if strings.HasSuffix(norm, end) {
			stem := strings.TrimSuffix(norm, end)
			for _, suf := range []string{"ук", "юк", "ман"} {
				if strings.HasSuffix(stem, suf) && hasMinRunes(strings.TrimSuffix(stem, suf), 2) {
					return true
				}
			}
		}
	}

	return false
}

// IsSurnameForm reports whether word (including hyphenated double surnames) looks like a Russian surname in any case.
func IsSurnameForm(word string) bool {
	if !hasMinRunes(word, 3) {
		return false
	}
	parts := strings.Split(word, "-")
	for _, part := range parts {
		if !isSingleSurnameForm(part) {
			return false
		}
	}
	return true
}

var patronymicSuffixes = []string{
	"овича", "евича", "ича",
	"овны", "евны", "ичны", "иничны",
	"овичу", "евичу", "ичу",
	"овне", "евне", "ичне", "иничне",
	"овичем", "евичем", "ичем",
	"овной", "евной", "ичной", "иничной",
	"овиче", "евиче", "иче",
	"ович", "евич", "ич",
	"овна", "евна", "ична", "инична",
	"овну", "евну", "ичну", "иничну",
	"овною", "евною", "ичною", "иничною",
	"оглы", "кызы", "уулу", "улы", "гызы",
}

// IsPatronymicForm reports whether word is a capitalized Russian or Turkic patronymic in any case.
func IsPatronymicForm(word string) bool {
	if !isCapitalizedPart(word) || !hasMinRunes(word, 5) {
		return false
	}
	norm := normalizeYo(word)
	for _, suf := range patronymicSuffixes {
		if strings.HasSuffix(norm, suf) && hasMinRunes(strings.TrimSuffix(norm, suf), 2) {
			return true
		}
	}
	return false
}

func isPatronymicForm(word string) bool {
	return IsPatronymicForm(word)
}

// IsNamePatronymicValid checks whether a 2-word capitalized string is "FirstName Patronymic" in any case.
func IsNamePatronymicValid(s string) bool {
	parts := strings.Fields(s)
	if len(parts) != 2 {
		return false
	}
	for _, p := range parts {
		for _, sp := range strings.Split(p, "-") {
			if fioStopWords[strings.ToLower(sp)] {
				return false
			}
		}
		if isPersonRoleWord(p) || isSalutationWord(p) {
			return false
		}
	}
	if nonFIOKeywords[strings.ToUpper(parts[1])] {
		return false
	}
	return IsFirstNameForm(parts[0]) && IsPatronymicForm(parts[1])
}

// IsNameSurnameValid checks whether a 2-word or 3-word window is a valid Name+Surname (or FIO) in any case.
func IsNameSurnameValid(s string) bool {
	parts := strings.Fields(s)
	// Share the document stop words of the full-FIO rule (Договор, Стороны, Работник, ...).
	for _, p := range parts {
		for _, sp := range strings.Split(p, "-") {
			if fioStopWords[strings.ToLower(sp)] {
				return false
			}
		}
		if isPersonRoleWord(p) || isSalutationWord(p) {
			return false
		}
	}
	switch len(parts) {
	case 2:
		return (IsFirstNameForm(parts[0]) && IsSurnameForm(parts[1])) ||
			(IsSurnameForm(parts[0]) && IsFirstNameForm(parts[1]))
	case 3:
		// Фамилия Имя Отчество or Имя Отчество Фамилия
		return (IsSurnameForm(parts[0]) && IsFirstNameForm(parts[1]) && isPatronymicForm(parts[2])) ||
			(IsFirstNameForm(parts[0]) && isPatronymicForm(parts[1]) && IsSurnameForm(parts[2]))
	default:
		return false
	}
}

var reCapitalizedWord = regexp.MustCompile(`[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?`)

func isBoundaryBefore(text string, start int) bool {
	if start <= 0 {
		return true
	}
	rPrev, _ := utf8.DecodeLastRuneInString(text[:start])
	return !unicode.IsLetter(rPrev) && !unicode.IsDigit(rPrev) && rPrev != '_'
}

func isOnlyWhitespace(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// findNameSurnameWindows returns byte spans of every window of n consecutive capitalized words
// separated only by whitespace (sliding window, so overlapping windows are included).
func findNameSurnameWindows(text string, n int) [][2]int {
	if n <= 0 {
		return nil
	}
	rawLocs := reCapitalizedWord.FindAllStringIndex(text, -1)
	if len(rawLocs) < n {
		return nil
	}

	words := make([][2]int, 0, len(rawLocs))
	for _, loc := range rawLocs {
		if isBoundaryBefore(text, loc[0]) && IsBoundaryAfter(text, loc[1]) {
			words = append(words, [2]int{loc[0], loc[1]})
		}
	}
	if len(words) < n {
		return nil
	}

	var windows [][2]int
	for i := 0; i <= len(words)-n; i++ {
		consecutive := true
		for j := i; j < i+n-1; j++ {
			if !isOnlyWhitespace(text[words[j][1]:words[j+1][0]]) {
				consecutive = false
				break
			}
		}
		if consecutive {
			windows = append(windows, [2]int{words[i][0], words[i+n-1][1]})
		}
	}
	return windows
}

var maleGivenNames = []string{
	"Абрам", "Август", "Авраам", "Агап", "Агафон", "Адам", "Адриан", "Азамат", "Азарий", "Айдар",
	"Аким", "Александр", "Алексей", "Али", "Алик", "Алим", "Альберт", "Альфред", "Амир", "Амос",
	"Ананий", "Анатолий", "Анвар", "Андрей", "Андрон", "Андроник", "Аникей", "Анисим", "Антип", "Антон",
	"Антонин", "Анфим", "Аполлон", "Аристарх", "Аркадий", "Арман", "Армен", "Арсений", "Арсен", "Артём",
	"Артемий", "Артур", "Архип", "Аскольд", "Афанасий", "Ахмед", "Ашот",
	"Баграт", "Бахтияр", "Богдан", "Борис", "Борислав", "Бронислав", "Булат",
	"Вадим", "Валентин", "Валериан", "Валерий", "Варлаам", "Варфоломей", "Василий", "Венедикт", "Вениамин", "Викентий",
	"Виктор", "Вилен", "Виль", "Виталий", "Владимир", "Владислав", "Владлен", "Влас", "Всеволод", "Вячеслав",
	"Гавриил", "Гаврила", "Гамлет", "Гарри", "Геннадий", "Генрих", "Георгий", "Герасим", "Герман", "Глеб",
	"Гордей", "Григорий", "Гурий",
	"Давид", "Дамир", "Даниил", "Данил", "Данила", "Даниэль", "Демид", "Демьян", "Денис", "Джамал",
	"Дмитрий", "Добрыня", "Донат", "Дорофей",
	"Евгений", "Евграф", "Евдоким", "Евсей", "Евстафий", "Егор", "Елизар", "Елисей", "Емельян", "Епифан",
	"Еремей", "Ермолай", "Ерофей", "Ефим", "Ефрем",
	"Ждан", "Жора",
	"Захар", "Зиновий", "Зураб",
	"Ибрагим", "Иван", "Игнатий", "Игнат", "Игорь", "Изяслав", "Иларион", "Илларион", "Илья", "Ильдар",
	"Ильяс", "Иннокентий", "Иосиф", "Ипполит", "Ираклий", "Исаак", "Исаакий", "Искандер", "Исмаил",
	"Казимир", "Камиль", "Капитон", "Карен", "Карл", "Карп", "Касьян", "Ким", "Кир", "Кирилл",
	"Клавдий", "Климент", "Клим", "Кондратий", "Кондрат", "Константин", "Корней", "Корнилий", "Кузьма",
	"Лавр", "Лаврентий", "Лазарь", "Лев", "Леонард", "Леонид", "Леонтий", "Леон", "Леопольд", "Линар",
	"Лука", "Лукьян", "Любим", "Любомир",
	"Макар", "Макарий", "Максим", "Максимилиан", "Марат", "Марк", "Маркел", "Марсель", "Мартин", "Мартын",
	"Матвей", "Мефодий", "Мечислав", "Милан", "Милен", "Мирон", "Мирослав", "Митрофан", "Михаил", "Модест",
	"Моисей", "Мстислав", "Мурат", "Муса",
	"Назар", "Назарий", "Наиль", "Натан", "Наум", "Нестор", "Никандр", "Никанор", "Никита", "Никифор",
	"Никодим", "Николай", "Никон", "Нил",
	"Олег", "Онисим", "Орест", "Осип", "Оскар", "Остап",
	"Павел", "Паисий", "Палладий", "Панкрат", "Пантелей", "Пантелеймон", "Парамон", "Парфён", "Патрикей", "Пафнутий",
	"Пётр", "Пимен", "Платон", "Поликарп", "Порфирий", "Потап", "Прокоп", "Прокопий", "Прокофий", "Прохор",
	"Равиль", "Радик", "Радим", "Радмир", "Радомир", "Рамиль", "Ратмир", "Рафаэль", "Рашид", "Ренат",
	"Ринат", "Роберт", "Родион", "Ролан", "Роман", "Ростислав", "Рубен", "Рудольф", "Руслан", "Рустам",
	"Савва", "Савелий", "Савватий", "Саид", "Салман", "Самуил", "Святослав", "Севастьян", "Селиван", "Семён",
	"Серафим", "Сергей", "Сидор", "Сила", "Сильвестр", "Симон", "Соломон", "Софрон", "Спартак", "Станислав",
	"Степан",
	"Тарас", "Терентий", "Тигран", "Тимофей", "Тимур", "Тит", "Тихон", "Томас", "Томаш", "Трифон",
	"Трофим",
	"Ульян", "Устин",
	"Фаддей", "Федосий", "Федот", "Феликс", "Феодор", "Феодосий", "Феоктист", "Феофан", "Ферапонт", "Филарет",
	"Филимон", "Филипп", "Флор", "Фока", "Фома", "Франц", "Фрол",
	"Харитон", "Хасан", "Христофор",
	"Эдуард", "Эльдар", "Эмиль", "Эммануил", "Эраст", "Эрнест",
	"Юлиан", "Юлий", "Юрий",
	"Яков", "Якуб", "Ян", "Ярослав",
	// Common male diminutives
	"Алёша", "Боря", "Вадик", "Ваня", "Вася", "Витя", "Вова", "Володя", "Гена", "Гоша",
	"Гриша", "Даня", "Дима", "Женя", "Коля", "Костя", "Лёня", "Лёша", "Макс", "Митя",
	"Миша", "Паша", "Петя", "Рома", "Саня", "Саша", "Серёжа", "Славик", "Стёпа", "Тима",
	"Толя", "Федя", "Шура", "Юра", "Яша",
	// Tatar, Bashkir, Caucasian, Central Asian, and Kazakh male names
	"Абай", "Абакар", "Абдул", "Абдулла", "Аброр", "Азат", "Азиз", "Айбек", "Айнур", "Айрат",
	"Акбар", "Акрам", "Алан", "Алибек", "Алихан", "Алишер", "Алмаз", "Алмас", "Алтынбек", "Альмир",
	"Аман", "Амирхан", "Артём", "Арслан", "Асан", "Аскар", "Аслан", "Асланбек", "Астемир", "Асхат",
	"Атабек", "Ахат", "Ахмад", "Аяз", "Батыр", "Бахтиёр", "Бахыт", "Бекболат", "Бекзат", "Берик",
	"Беслан", "Болат", "Вагиз", "Вагиф", "Вазген", "Вазих", "Вахтанг", "Видади", "Габдулла", "Гаджи",
	"Газиз", "Гали", "Галим", "Гамзат", "Гаяз", "Геворг", "Гиорги", "Гоча", "Гурам", "Давлет",
	"Данис", "Данияр", "Дато", "Даулет", "Даурен", "Джабраил", "Джалиль", "Дилшод", "Динар", "Дониёр",
	"Ербол", "Ержан", "Ерлан", "Ермек", "Есен", "Жандос", "Жасур", "Жумабек", "Заур", "Зафар",
	"Зелимхан", "Зиннур", "Зуфар", "Ибрай", "Идрис", "Икром", "Илез", "Ильгам", "Ильгар", "Ильдус",
	"Ильназ", "Ильнур", "Ильсур", "Ильфат", "Ильхам", "Ильхом", "Ильшат", "Инал", "Ирек", "Ислам",
	"Ислом", "Исмоил", "Исраил", "Исхак", "Кадим", "Кадыр", "Казбек", "Кайрат", "Камол", "Канат",
	"Карим", "Касым", "Керим", "Куаныш", "Курбан", "Лаша", "Леван", "Ленар", "Магомед", "Магзум",
	"Максат", "Малик", "Мамед", "Мамука", "Мансур", "Махмуд", "Мераб", "Микаил", "Минтимер", "Мирлан",
	"Мунир", "Мурад", "Мурод", "Муслим", "Мустафа", "Мухаммад", "Мухтар", "Наби", "Назим", "Назир",
	"Наил", "Намик", "Нариман", "Николоз", "Нияз", "Нодар", "Нурбек", "Нурислам", "Нурлан", "Нурсултан",
	"Ойбек", "Олжас", "Орхан", "Осман", "Отабек", "Пулат", "Равшан", "Разиль", "Раим", "Раис",
	"Рамазан", "Рамиз", "Рамис", "Раниль", "Расим", "Расул", "Рауф", "Рафик", "Рафис", "Рахим",
	"Рахмат", "Реваз", "Рифат", "Ришат", "Рузаль", "Рустамбек", "Рустем", "Сабир", "Сагит", "Салават",
	"Салим", "Самат", "Самир", "Сардор", "Саркис", "Серик", "Сослан", "Сулейман", "Султан", "Сухроб",
	"Тагир", "Таймураз", "Талгат", "Тамерлан", "Тарлан", "Темир", "Темур", "Тимерлан", "Торнике", "Тофик",
	"Турар", "Улугбек", "Умар", "Умид", "Усман", "Фаиль", "Фанис", "Фарид", "Фарит", "Фаррух",
	"Фархад", "Фархат", "Фарход", "Фидаиль", "Фирдус", "Фуад", "Хабир", "Хаким", "Халиль", "Хамид",
	"Хамит", "Хамзат", "Харис", "Хуршид", "Хусейн", "Шавкат", "Шамиль", "Шахзод", "Шерзод", "Шухрат",
	"Эльбек", "Эльбрус", "Эльвир", "Эльмир", "Эльчин", "Эльшан", "Эмин", "Эркин", "Юлдаш", "Юнус",
	"Юсуп", "Юсуф", "Ядкар", "Яшар",
}

var femaleGivenNames = []string{
	"Августа", "Авдотья", "Аврора", "Агапия", "Агата", "Агафья", "Аглая", "Агнесса", "Агния", "Ада",
	"Аделаида", "Аделина", "Адель", "Аза", "Аида", "Аксинья", "Акулина", "Алевтина", "Александра", "Александрина",
	"Алёна", "Алина", "Алиса", "Алла", "Альбина", "Альвина", "Амалия", "Амина", "Анастасия", "Ангелина",
	"Анжела", "Анжелика", "Анисия", "Анисья", "Анна", "Антонина", "Анфиса", "Аполлинария", "Ариадна", "Арина",
	"Арсения", "Ася",
	"Белла", "Берта", "Богдана", "Борислава", "Бронислава",
	"Валентина", "Валерия", "Ванда", "Варвара", "Василиса", "Василина", "Венера", "Вера", "Вероника", "Веста",
	"Викторина", "Виктория", "Вилена", "Виола", "Виолетта", "Виталина", "Виталия", "Влада", "Владислава", "Владлена",
	"Галина", "Гаяна", "Гелена", "Генриетта", "Георгина", "Гертруда", "Глафира", "Гликерия", "Гульнара", "Гузель",
	"Дана", "Дарина", "Дарья", "Джульетта", "Диана", "Дина", "Динара", "Доминика", "Дора",
	"Ева", "Евгения", "Евдокия", "Евлалия", "Евпраксия", "Евфросиния", "Екатерина", "Елена", "Елизавета", "Ефросинья",
	"Жанна", "Жасмин",
	"Зара", "Зарина", "Земфира", "Зинаида", "Злата", "Зоя",
	"Иванна", "Иветта", "Ида", "Изабелла", "Изольда", "Илона", "Инга", "Инесса", "Инна", "Иоанна",
	"Ираида", "Ирина", "Ирма", "Ия",
	"Калерия", "Камилла", "Капитолина", "Карина", "Каролина", "Катерина", "Кира", "Клавдия", "Клара", "Клеопатра",
	"Констанция", "Кристина", "Ксения",
	"Лада", "Лариса", "Лейла", "Леокадия", "Леонида", "Леонора", "Леся", "Лиана", "Лидия", "Лилия",
	"Лина", "Лия", "Лолита", "Луиза", "Лукерья", "Любава", "Любовь", "Людмила",
	"Магдалина", "Мадина", "Майя", "Маланья", "Мальвина", "Маргарита", "Марианна", "Марина", "Мария", "Марта",
	"Марфа", "Марья", "Марьяна", "Матрёна", "Матрона", "Мелания", "Меланья", "Мила", "Милана", "Милена",
	"Милица", "Милослава", "Мирослава", "Мирра", "Мишель", "Моника", "Мстислава", "Муза",
	"Надежда", "Наина", "Настасья", "Наталия", "Наталья", "Нелли", "Ника", "Николь", "Нина", "Нинель",
	"Нонна", "Нора",
	"Оксана", "Октябрина", "Олеся", "Олимпиада", "Ольга",
	"Павла", "Павлина", "Пелагея", "Полина", "Прасковья", "Пульхерия",
	"Рада", "Радмила", "Раиса", "Рахиль", "Регина", "Рената", "Римма", "Роза", "Розалия", "Роксана",
	"Ростислава", "Руслана", "Руфина", "Руфь",
	"Сабина", "Саида", "Саломея", "Сарра", "Светлана", "Святослава", "Серафима", "Сильвия", "Снежана", "Софья",
	"София", "Станислава", "Степанида", "Стефания", "Сусанна",
	"Таисия", "Таисья", "Тамара", "Татьяна", "Тереза", "Тина",
	"Ульяна", "Устинья",
	"Фаина", "Фатима", "Фёкла", "Феодора", "Феодосия", "Флора", "Флорентина", "Фрида",
	"Христина",
	"Цецилия",
	"Эвелина", "Эдита", "Элеонора", "Элина", "Элла", "Эльвира", "Эльза", "Эмилия", "Эмма", "Эрика",
	"Эрнеста", "Эсфирь",
	"Юдифь", "Юлиана", "Юлия", "Юнона", "Юстина",
	"Ядвига", "Яна", "Янина", "Ярослава",
	// Common female diminutives
	"Аля", "Валя", "Варя", "Вика", "Галя", "Даша", "Дуня", "Катя", "Ксюша", "Лена",
	"Лера", "Люба", "Люда", "Маня", "Маруся", "Маша", "Надя", "Настя", "Наташа", "Оля",
	"Поля", "Рая", "Света", "Соня", "Таня", "Тома", "Тоня", "Юля",
	// Tatar, Bashkir, Caucasian, Central Asian, and Kazakh female names
	"Агунда", "Айгерим", "Айгуль", "Айдана", "Айжан", "Айзиля", "Айнур", "Айнура", "Айсылу", "Алана",
	"Алия", "Алсу", "Алтынай", "Альфия", "Амиля", "Анель", "Ания", "Армине", "Аружан", "Асель",
	"Асем", "Асия", "Асмик", "Афаг", "Бану", "Гаухар", "Гаянэ", "Гоар", "Гульгена", "Гульдана",
	"Гульдания", "Гульжан", "Гульмира", "Гульназ", "Гульнур", "Гульсия", "Гульфина", "Гульфия", "Гульчачак", "Гульшат",
	"Гюзель", "Гюльнара", "Дамира", "Дания", "Дарига", "Дзерасса", "Дилара", "Дильбар", "Дильназ", "Дильноза",
	"Диля", "Диляра", "Дурдона", "Жамиля", "Жанар", "Жулдыз", "Зайтуна", "Закира", "Залина", "Залия",
	"Замира", "Зарема", "Зулайхо", "Зульфия", "Зухра", "Ильвира", "Ильмира", "Ильнара", "Ильсия", "Индира",
	"Инзиля", "Ирада", "Иркэ", "Кадрия", "Камила", "Камиля", "Кетеван", "Кетино", "Лали", "Ландыш",
	"Лаура", "Лейсан", "Лика", "Лобар", "Лусинэ", "Люция", "Маиса", "Мака", "Макпал", "Малика",
	"Манана", "Манижа", "Мариам", "Марине", "Марьям", "Мафтуна", "Меруерт", "Мехрибан", "Миляуша", "Мохина",
	"Мунира", "Надира", "Назгуль", "Назиля", "Наиля", "Нана", "Наргиз", "Наргиза", "Насиба", "Нафиса",
	"Нигора", "Нилуфар", "Нилюфар", "Нино", "Нуне", "Нургуль", "Нурия", "Парвина", "Рабига", "Разиля",
	"Раиля", "Рамиля", "Рания", "Рано", "Раушания", "Рахиля", "Рахима", "Резеда", "Рузалия", "Рузанна",
	"Рузиля", "Румия", "Русалина", "Русудан", "Рушания", "Сагида", "Сайда", "Сайера", "Салима", "Саломе",
	"Салтанат", "Самира", "Сания", "Сария", "Сарвиноз", "Сафия", "Севиль", "Сирануш", "Ситора", "Софико",
	"Сурайё", "Суфия", "Танзиля", "Тансылу", "Таслима", "Татев", "Тахмина", "Тинатин", "Умида", "Фарида",
	"Феруза", "Фирдаус", "Фируза", "Хава", "Хадиджа", "Хадижат", "Хадича", "Халида", "Халима", "Ханифа",
	"Хеда", "Хилола", "Чулпан", "Шахноза", "Шолпан", "Шорена", "Эльвина", "Эльнара", "Энже", "Этери",
	"Юлдуз", "Ясмин", "Ясмина", "Яха",
}
