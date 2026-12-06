package detector

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

func normalizeYo(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "ё", "е")
}

func addNameForm(form string) {
	if form == "" {
		return
	}
	firstNameForms[normalizeYo(form)] = struct{}{}
}

func emitNameFormsTo(emit func(string), forms ...string) {
	for _, f := range forms {
		if f != "" {
			emit(normalizeYo(f))
		}
	}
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
	appendMaleNameDeclensions(name, addNameForm)
}

func appendMaleNameDeclensions(name string, emit func(string)) {
	norm := normalizeYo(name)
	emitNameFormsTo(emit, norm)

	// Irregular fleeting-vowel names
	switch norm {
	case "петр":
		emitNameFormsTo(emit, "петра", "петру", "петром", "петре")
		return
	case "павел":
		emitNameFormsTo(emit, "павла", "павлу", "павлом", "павле")
		return
	case "лев":
		emitNameFormsTo(emit, "льва", "льву", "львом", "льве")
		return
	}

	if strings.HasSuffix(norm, "ий") {
		stem := strings.TrimSuffix(norm, "ий")
		emitNameFormsTo(emit, stem+"ия", stem+"ию", stem+"ием", stem+"ии")
		return
	}
	if strings.HasSuffix(norm, "й") {
		stem := strings.TrimSuffix(norm, "й")
		emitNameFormsTo(emit, stem+"я", stem+"ю", stem+"ем", stem+"е")
		return
	}
	if strings.HasSuffix(norm, "ь") {
		stem := strings.TrimSuffix(norm, "ь")
		emitNameFormsTo(emit, stem+"я", stem+"ю", stem+"ем", stem+"е")
		return
	}
	if strings.HasSuffix(norm, "а") || strings.HasSuffix(norm, "я") {
		appendAYaDeclensions(norm, emit)
		return
	}

	// Vowel-ending male names (Али, Дато, Гиорги, Торнике) are indeclinable in Russian.
	lastRune, _ := utf8.DecodeLastRuneInString(norm)
	switch lastRune {
	case 'и', 'у', 'о', 'е', 'э', 'ю', 'ы':
		return
	}
	emitNameFormsTo(emit, norm+"а", norm+"у", norm+"ом")
	if isSibilant(lastRune) {
		emitNameFormsTo(emit, norm+"ем")
	}
	emitNameFormsTo(emit, norm+"е")
}

// addFemaleNameDeclensions adds Russian case forms for female given names.
// Female names ending in a consonant (Лейсан, Гульшат, Айжан) or non-а/я vowel
// (Алсу, Нино) are indeclinable. Female names ending in -ь (Любовь, Айгуль,
// Гузель) take the third-declension "Любовь" pattern (-и, -ью) alongside the
// indeclinable base form.
func addFemaleNameDeclensions(name string) {
	appendFemaleNameDeclensions(name, addNameForm)
}

func appendFemaleNameDeclensions(name string, emit func(string)) {
	norm := normalizeYo(name)
	emitNameFormsTo(emit, norm)

	if strings.HasSuffix(norm, "ия") {
		stem := strings.TrimSuffix(norm, "ия")
		emitNameFormsTo(emit, stem+"ии", stem+"ию", stem+"ией", stem+"иею")
		return
	}
	if strings.HasSuffix(norm, "ья") {
		stem := strings.TrimSuffix(norm, "ья")
		emitNameFormsTo(emit, stem+"ьи", stem+"ье", stem+"ью", stem+"ьей", stem+"ьею")
		return
	}
	if strings.HasSuffix(norm, "ь") {
		stem := strings.TrimSuffix(norm, "ь")
		emitNameFormsTo(emit, stem+"и", stem+"ью")
		return
	}
	if strings.HasSuffix(norm, "а") || strings.HasSuffix(norm, "я") {
		appendAYaDeclensions(norm, emit)
	}
}

func appendAYaDeclensions(norm string, emit func(string)) {
	if strings.HasSuffix(norm, "ья") {
		stem := strings.TrimSuffix(norm, "ья")
		emitNameFormsTo(emit, stem+"ьи", stem+"ье", stem+"ью", stem+"ьей", stem+"ьею")
		return
	}
	if strings.HasSuffix(norm, "я") {
		stem := strings.TrimSuffix(norm, "я")
		emitNameFormsTo(emit, stem+"и", stem+"е", stem+"ю", stem+"ей", stem+"ею")
		return
	}
	if strings.HasSuffix(norm, "а") {
		stem := strings.TrimSuffix(norm, "а")
		lastRune, _ := utf8.DecodeLastRuneInString(stem)
		if isSibilantOrVelar(lastRune) {
			emitNameFormsTo(emit, stem+"и")
		} else {
			emitNameFormsTo(emit, stem+"ы")
		}
		emitNameFormsTo(emit, stem+"е", stem+"у", stem+"ой", stem+"ою")
		if isSibilant(lastRune) {
			emitNameFormsTo(emit, stem+"ей", stem+"ею")
		}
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
	ensureNamesLoaded()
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
	ensureNamesLoaded()
	norm := normalizeYo(word)
	if _, blocked := surnameStoplist[norm]; blocked {
		return false
	}
	if _, isDict := dictSurnameForms[norm]; isDict {
		return true
	}
	if _, isAmb := ambiguousSurnameForms[norm]; isAmb {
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
		return (IsFirstNameForm(parts[0]) && IsSurnameOrAmbiguousForm(parts[1])) ||
			(IsSurnameOrAmbiguousForm(parts[0]) && IsFirstNameForm(parts[1]))
	case 3:
		// Фамилия Имя Отчество or Имя Отчество Фамилия
		return (IsSurnameOrAmbiguousForm(parts[0]) && IsFirstNameForm(parts[1]) && isPatronymicForm(parts[2])) ||
			(IsFirstNameForm(parts[0]) && isPatronymicForm(parts[1]) && IsSurnameOrAmbiguousForm(parts[2]))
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
