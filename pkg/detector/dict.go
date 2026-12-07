package detector

import (
	"bufio"
	"embed"
	"strings"
	"sync"
	"unicode/utf8"
)

//go:embed dict/*.txt
var dictFS embed.FS

var (
	namesOnce               sync.Once
	firstNameForms          map[string]struct{}
	ambiguousFirstNameForms map[string]struct{}
	givenFormToBase         map[string]string
	maleGivenSet            map[string]struct{}
	femaleGivenSet          map[string]struct{}
	dictSurnameForms        map[string]struct{}
	ambiguousSurnameForms   map[string]struct{}
	maleGivenNames          []string
	femaleGivenNames        []string
)

var ambiguousFirstNameBases = []string{
	"вера", "надежда", "любовь", "роман", "лев", "роза", "лилия", "марта", "слава",
}

func ensureNamesLoaded() {
	namesOnce.Do(func() {
		firstNameForms = make(map[string]struct{}, 2800)
		ambiguousFirstNameForms = make(map[string]struct{}, 64)
		givenFormToBase = make(map[string]string, 2800)
		maleGivenSet = make(map[string]struct{}, 640)
		femaleGivenSet = make(map[string]struct{}, 512)

		maleGivenNames = loadDictLines("dict/given_names_male.txt", 640)
		for _, n := range maleGivenNames {
			maleGivenSet[n] = struct{}{}
			appendMaleNameDeclensions(n, func(f string) {
				firstNameForms[f] = struct{}{}
				if _, ok := givenFormToBase[f]; !ok {
					givenFormToBase[f] = n
				}
			})
		}
		femaleGivenNames = loadDictLines("dict/given_names_female.txt", 512)
		for _, n := range femaleGivenNames {
			femaleGivenSet[n] = struct{}{}
			appendFemaleNameDeclensions(n, func(f string) {
				firstNameForms[f] = struct{}{}
				if _, ok := givenFormToBase[f]; !ok {
					givenFormToBase[f] = n
				}
			})
		}

		for _, base := range ambiguousFirstNameBases {
			if _, ok := maleGivenSet[base]; ok {
				appendMaleNameDeclensions(base, func(f string) {
					ambiguousFirstNameForms[f] = struct{}{}
				})
			}
			if _, ok := femaleGivenSet[base]; ok {
				appendFemaleNameDeclensions(base, func(f string) {
					ambiguousFirstNameForms[f] = struct{}{}
				})
			}
		}

		dictSurnameForms = loadSurnameDict("dict/surnames.txt", 48000)
		ambiguousSurnameForms = loadSurnameDict("dict/surnames_ambiguous.txt", 2800)
	})
}

func buildGivenNameForms(word string) []string {
	return buildGivenNameFormsForGender(word, false, false)
}

func buildGivenNameFormsForGender(word string, isMaleHint, isFemaleHint bool) []string {
	ensureNamesLoaded()
	norm := normalizeYo(strings.TrimSpace(word))
	if norm == "" {
		return nil
	}
	seen := make(map[string]struct{}, 8)
	emit := func(f string) {
		seen[f] = struct{}{}
	}
	emit(norm)

	_, directMale := maleGivenSet[norm]
	_, directFem := femaleGivenSet[norm]

	switch {
	case isFemaleHint && directFem:
		appendFemaleNameDeclensions(norm, emit)
	case isMaleHint:
		if directMale {
			appendMaleNameDeclensions(norm, emit)
		} else if b, ok := givenFormToBase[norm]; ok {
			if _, okM := maleGivenSet[b]; okM {
				appendMaleNameDeclensions(b, emit)
			}
		}
	case directMale || directFem:
		if directMale {
			appendMaleNameDeclensions(norm, emit)
		}
		if directFem {
			appendFemaleNameDeclensions(norm, emit)
		}
	default:
		if b, ok := givenFormToBase[norm]; ok {
			if _, okM := maleGivenSet[b]; okM {
				appendMaleNameDeclensions(b, emit)
			}
			if _, okF := femaleGivenSet[b]; okF {
				appendFemaleNameDeclensions(b, emit)
			}
		}
	}

	if len(seen) == 1 {
		// Unlisted given name fallback
		appendMaleNameDeclensions(norm, emit)
		appendFemaleNameDeclensions(norm, emit)
	}
	out := make([]string, 0, len(seen))
	for f := range seen {
		out = append(out, f)
	}
	return out
}

func loadDictLines(path string, capHint int) []string {
	f, err := dictFS.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	out := make([]string, 0, capHint)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := normalizeYo(strings.TrimSpace(sc.Text()))
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func loadSurnameDict(path string, capHint int) map[string]struct{} {
	m := make(map[string]struct{}, capHint)
	f, err := dictFS.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		base := normalizeYo(strings.TrimSpace(sc.Text()))
		if base == "" {
			continue
		}
		for _, form := range BuildSurnameForms(base) {
			m[form] = struct{}{}
		}
	}
	return m
}

var indeclinableSurnames = map[string]bool{
	"ким": true, "цой": true, "шоу": true,
	"пак": true, "кан": true, "хан": true, "тен": true, "юн": true,
	"шин": true, "син": true, "чан": true, "чен": true, "ван": true,
	"хван": true, "квон": true, "мун": true, "сон": true, "чон": true,
	"мэн": true, "ли": true, "ни": true, "но": true, "хо": true, "чо": true,
	"тян": true, "цхай": true, "югай": true, "хегай": true, "огай": true,
	"чжоу": true, "цао": true, "лао": true, "гао": true, "яо": true, "бау": true,
	"дюма": true, "гюго": true, "золя": true, "моро": true, "ландо": true,
	"ландау": true,
}

var mobileVowelSurnameStems = map[string]string{
	"орел":    "орл",
	"заяц":    "зайц",
	"козел":   "козл",
	"соловей": "соловь",
	"воробей": "воробь",
	"камень":  "камн",
	"ветер":   "ветр",
	"огонь":   "огн",
	"кравец":  "кравц",
	"стрелец": "стрельц",
}

func hasCyrillicVowel(s string) bool {
	for _, r := range s {
		switch r {
		case 'а', 'е', 'и', 'о', 'у', 'ы', 'э', 'ю', 'я', 'ё':
			return true
		}
	}
	return false
}

func appendUniqueForms(dst []string, forms ...string) []string {
	for _, f := range forms {
		if f == "" {
			continue
		}
		exists := false
		for _, cur := range dst {
			if cur == f {
				exists = true
				break
			}
		}
		if !exists {
			dst = append(dst, f)
		}
	}
	return dst
}

// BuildSurnameForms returns all Russian grammatical case and gender forms derived
// from an initial normalized surname form. Used at dictionary load time and by PersonIndex.
func BuildSurnameForms(base string) []string {
	norm := normalizeYo(strings.TrimSpace(base))
	if !hasMinRunes(norm, 2) {
		return nil
	}

	if strings.Contains(norm, "-") {
		parts := strings.Split(norm, "-")
		out := []string{norm}
		if len(parts) == 2 && hasMinRunes(parts[0], 2) && hasMinRunes(parts[1], 2) {
			f1 := BuildSurnameForms(parts[0])
			f2 := BuildSurnameForms(parts[1])
			for _, y := range f1 {
				for _, x := range f2 {
					out = appendUniqueForms(out, y+"-"+x)
				}
			}
		}
		return out
	}

	if indeclinableSurnames[norm] {
		return []string{norm}
	}

	lastRune, _ := utf8.DecodeLastRuneInString(norm)
	switch lastRune {
	case 'а', 'я', 'е', 'и', 'о', 'у', 'ы', 'э', 'ю':
		return []string{norm}
	}

	for _, suf := range []string{"ых", "их", "оу", "ау", "еу", "иу", "юу", "эй"} {
		if strings.HasSuffix(norm, suf) {
			return []string{norm}
		}
	}

	var out []string
	// 1. Adjectival -ский/-цкий/-ской/-цкой
	for _, suf := range []string{"ский", "цкий", "ской", "цкой"} {
		if strings.HasSuffix(norm, suf) && hasMinRunes(strings.TrimSuffix(norm, suf), 2) {
			stem := strings.TrimSuffix(norm, "ий")
			if strings.HasSuffix(norm, "ой") {
				stem = strings.TrimSuffix(norm, "ой")
			}
			out = append(out,
				norm, stem+"ого", stem+"ому", stem+"им", stem+"ом",
				stem+"ая", stem+"ой", stem+"ую", stem+"ою",
				stem+"ие", stem+"их", stem+"ими",
			)
			return out
		}
	}

	// 2. General adjectival -ый/-ой/-ий (require >=3 rune stem with vowel, excluding short foreign like Цой)
	for _, end := range []string{"ый", "ой", "ий"} {
		if strings.HasSuffix(norm, end) {
			stem := strings.TrimSuffix(norm, end)
			if hasMinRunes(stem, 3) && hasCyrillicVowel(stem) {
				if end == "ий" {
					sr, _ := utf8.DecodeLastRuneInString(stem)
					if sr == 'г' || sr == 'к' || sr == 'х' {
						return []string{
							norm, stem + "ого", stem + "ому", stem + "им", stem + "ом",
							stem + "ая", stem + "ой", stem + "ую", stem + "ою",
							stem + "ие", stem + "их", stem + "ими",
						}
					}
					if isSibilant(sr) {
						return []string{
							norm, stem + "его", stem + "ему", stem + "им", stem + "ем",
							stem + "ая", stem + "ей", stem + "ую", stem + "ею",
							stem + "ие", stem + "их", stem + "ими",
						}
					}
					return []string{
						norm, stem + "его", stem + "ему", stem + "им", stem + "ем",
						stem + "яя", stem + "ей", stem + "юю", stem + "ею",
						stem + "ие", stem + "их", stem + "ими",
					}
				}
				return []string{
					norm, stem + "ого", stem + "ому", stem + "ым", stem + "ом",
					stem + "ая", stem + "ой", stem + "ую", stem + "ою",
					stem + "ые", stem + "ых", stem + "ыми",
				}
			}
		}
	}

	// 3. Possessive -ов/-ев/-ин/-ын
	for _, suf := range []string{"ов", "ев", "ин", "ын"} {
		if strings.HasSuffix(norm, suf) {
			stem := strings.TrimSuffix(norm, suf)
			if hasMinRunes(stem, 2) && hasCyrillicVowel(stem) {
				return []string{
					norm, norm + "а", norm + "у", norm + "ым", norm + "е",
					norm + "ой", norm + "ою",
					norm + "ы", norm + "ых", norm + "ыми",
				}
			}
		}
	}

	// 4. Soft sign (-ь) masculine type (female form equals base)
	if lastRune == 'ь' {
		stem := strings.TrimSuffix(norm, "ь")
		if hasMinRunes(stem, 2) {
			out = []string{norm, stem + "я", stem + "ю", stem + "ем", stem + "е"}
		} else {
			out = []string{norm}
		}
	} else if lastRune == 'й' {
		stem := strings.TrimSuffix(norm, "й")
		if utf8.RuneCountInString(norm) >= 5 {
			out = []string{norm, stem + "я", stem + "ю", stem + "ем", stem + "е"}
		} else {
			out = []string{norm}
		}
	} else if isSibilant(lastRune) || lastRune == 'ц' {
		out = []string{norm, norm + "а", norm + "у", norm + "ом", norm + "ем", norm + "е"}
	} else {
		// 5. Hard consonant masculine type (Греф, Шмидт, Мельник)
		out = []string{norm, norm + "а", norm + "у", norm + "ом", norm + "е"}
	}

	if mobileStem, ok := mobileVowelSurnameStems[norm]; ok {
		if strings.HasSuffix(mobileStem, "ь") {
			out = appendUniqueForms(out, mobileStem+"я", mobileStem+"ю", mobileStem+"ем", mobileStem+"е")
		} else {
			out = appendUniqueForms(out, mobileStem+"а", mobileStem+"у", mobileStem+"ом", mobileStem+"е")
		}
	}

	return out
}

// IsDictSurnameForm reports whether word is a capitalized form of an embedded unambiguous surname.
func IsDictSurnameForm(word string) bool {
	if !isCapitalizedPart(word) || !hasMinRunes(word, 3) {
		return false
	}
	ensureNamesLoaded()
	norm := normalizeYo(word)
	if _, blocked := surnameStoplist[norm]; blocked {
		return false
	}
	_, ok := dictSurnameForms[norm]
	return ok
}

// IsAmbiguousSurnameForm reports whether word is a capitalized form of an ambiguous dictionary surname.
func IsAmbiguousSurnameForm(word string) bool {
	if !isCapitalizedPart(word) || !hasMinRunes(word, 3) {
		return false
	}
	ensureNamesLoaded()
	norm := normalizeYo(word)
	if _, blocked := surnameStoplist[norm]; blocked {
		return false
	}
	if _, ok := dictSurnameForms[norm]; ok {
		return false
	}
	_, amb := ambiguousSurnameForms[norm]
	return amb
}

// IsSurnameOrAmbiguousForm reports whether word looks like a surname, including ambiguous
// dictionary surnames that are only allowed adjacent to a first name, initials, or patronymic.
func IsSurnameOrAmbiguousForm(word string) bool {
	if !hasMinRunes(word, 3) {
		return false
	}
	for _, part := range strings.Split(word, "-") {
		if !isSingleSurnameForm(part) && !IsAmbiguousSurnameForm(part) {
			return false
		}
	}
	return true
}
