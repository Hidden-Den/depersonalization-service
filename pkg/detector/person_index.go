package detector

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The set of column values that need not be parsed again starts over when it reaches
// maxSeenColumnValues, so repeats are still skipped later in the table. Longer values than
// maxSeenColumnValueLen are not remembered.
const (
	maxSeenColumnValues   = 200000
	maxSeenColumnValueLen = 512
)

type personRecord struct {
	patForms []string // shared between records with the same patronymic
	init1    rune
	init2    rune
}

// PersonIndex stores high-confidence FIO identities found within a single file
// so subsequent short mentions (case-inflected surname, Name+Patronymic, initials+surname)
// can be detected on a second pass via FindTextMatchesInContext.
type PersonIndex struct {
	records      []*personRecord
	bySurname    map[string][]*personRecord
	byGiven      map[string][]*personRecord
	byPatronymic map[string][]*personRecord
	seenCols     map[string]struct{}
	seenPersons  map[string]struct{}
	seenTexts    map[string]struct{}
	patForms     map[string][]string
	queue        personTextQueue
	matches      matchCache
}

// NewPersonIndex creates an empty single-document person index.
func NewPersonIndex() *PersonIndex {
	return &PersonIndex{
		bySurname:    make(map[string][]*personRecord),
		byGiven:      make(map[string][]*personRecord),
		byPatronymic: make(map[string][]*personRecord),
		seenCols:     make(map[string]struct{}),
		seenPersons:  make(map[string]struct{}),
		seenTexts:    make(map[string]struct{}),
		patForms:     make(map[string][]string),
	}
}

func (idx *PersonIndex) ensureInit() {
	if idx.bySurname == nil {
		idx.bySurname = make(map[string][]*personRecord)
	}
	if idx.byGiven == nil {
		idx.byGiven = make(map[string][]*personRecord)
	}
	if idx.byPatronymic == nil {
		idx.byPatronymic = make(map[string][]*personRecord)
	}
	if idx.seenCols == nil {
		idx.seenCols = make(map[string]struct{})
	}
	if idx.seenPersons == nil {
		idx.seenPersons = make(map[string]struct{})
	}
	if idx.seenTexts == nil {
		idx.seenTexts = make(map[string]struct{})
	}
	if idx.patForms == nil {
		idx.patForms = make(map[string][]string)
	}
}

// Len returns the number of indexed person records. Safe on nil receiver.
func (idx *PersonIndex) Len() int {
	if idx == nil {
		return 0
	}
	idx.flush()
	return len(idx.records)
}

var fioIndexDisabledMap = map[string]bool{
	string(EntitySNILS):    true,
	string(EntityINN):      true,
	string(EntityPassport): true,
	string(EntityPhone):    true,
	string(EntityEmail):    true,
	string(EntityCard):     true,
	"CARD":                 true,
	string(EntityDate):     true,
	string(EntityOMS):      true,
	string(EntityIDDoc):    true,
	string(EntityOGRNIP):   true,
	string(EntityVehicle):  true,
	string(EntityNetID):    true,
	string(EntityAccount):  true,
	string(EntitySpecial):  true,
	string(EntityAddress):  true,
}

func hasCyrillic(s string) bool {
	for _, r := range s {
		if (r >= 'А' && r <= 'Я') || (r >= 'а' && r <= 'я') || r == 'Ё' || r == 'ё' {
			return true
		}
	}
	return false
}

func hasAtLeastTwoUpperCyrillic(s string) bool {
	count := 0
	for _, r := range s {
		if (r >= 'А' && r <= 'Я') || r == 'Ё' {
			count++
			if count >= 2 {
				return true
			}
		}
	}
	return false
}

// AddText queues text for the first pass, which indexes FIO matches with confidence Score >= 0.8.
// Safe on nil receiver.
func (idx *PersonIndex) AddText(text string) {
	if idx == nil || (!hasAtLeastTwoUpperCyrillic(text) && !hasLowercasePatronymicHint(text)) {
		return
	}
	idx.ensureInit()
	if len(text) <= 512 {
		if idx.seenTexts != nil {
			if _, seen := idx.seenTexts[text]; seen {
				return
			}
			if len(idx.seenTexts) < 20000 {
				idx.seenTexts[text] = struct{}{}
			}
		}
	}
	idx.enqueueText(text)
}

// AddColumnValue indexes a value from a FIO or LAST_NAME column cell.
// Safe on nil receiver.
func (idx *PersonIndex) AddColumnValue(entityType EntityType, value string) {
	if idx == nil {
		return
	}
	idx.ensureInit()
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return
	}
	key := string(entityType) + "\x00" + trimmed
	if _, seen := idx.seenCols[key]; seen {
		return
	}
	if len(key) <= maxSeenColumnValueLen {
		if len(idx.seenCols) >= maxSeenColumnValues {
			clear(idx.seenCols)
		}
		idx.seenCols[key] = struct{}{}
	}
	switch entityType {
	case EntityLastName:
		for _, tok := range strings.Fields(trimmed) {
			clean := strings.Trim(tok, ".,:;!?\"'()[]{}")
			if hasMinRunes(clean, 2) {
				idx.addRecord(clean, "", "", 0, 0)
			}
		}
	case EntityFIO:
		fields := strings.Fields(trimmed)
		if len(fields) == 1 && hasMinRunes(fields[0], 2) {
			clean := strings.Trim(fields[0], ".,:;!?\"'()[]{}")
			if clean != "" {
				idx.addRecord(clean, "", "", 0, 0)
			}
			return
		}
		idx.addFIOString(trimmed)
	}
}

func (idx *PersonIndex) addFIOString(raw string) {
	surname, given, pat, i1, i2 := parseFIOToPerson(raw)
	if surname == "" && (given == "" || pat == "") {
		return
	}
	idx.addRecord(surname, given, pat, i1, i2)
}

func (idx *PersonIndex) addRecord(surname, given, pat string, i1, i2 rune) {
	idx.ensureInit()
	pKey := normalizeYo(surname) + "|" + normalizeYo(given) + "|" + normalizeYo(pat) + "|" + string(i1) + string(i2)
	if _, seen := idx.seenPersons[pKey]; seen {
		return
	}
	// Not capped: a duplicate record costs far more memory than its key.
	idx.seenPersons[pKey] = struct{}{}
	idx.matches.reset()
	ensureNamesLoaded()
	gender := detectPersonGender(given, pat)
	rec := &personRecord{
		init1: i1,
		init2: i2,
	}

	hasSurname := false
	if surname != "" {
		forms := expandIndexedSurnameFormsForGender(surname, gender)
		hasSurname = len(forms) > 0
		for _, f := range forms {
			idx.bySurname[f] = appendUniqueRecord(idx.bySurname[f], rec)
		}
	}
	if given != "" {
		gForms := buildGivenNameFormsForGender(given, gender == genderMale, gender == genderFemale)
		if len(gForms) > 0 {
			for _, f := range gForms {
				idx.byGiven[f] = appendUniqueRecord(idx.byGiven[f], rec)
			}
			if rec.init1 == 0 {
				r, _ := utf8.DecodeRuneInString(normalizeYo(given))
				rec.init1 = r
			}
		}
	}
	if pat != "" {
		pForms, known := idx.patForms[pat]
		if !known {
			pForms = buildPatronymicForms(pat)
			idx.patForms[pat] = pForms
		}
		if len(pForms) > 0 {
			rec.patForms = pForms
			for _, f := range pForms {
				idx.byPatronymic[f] = appendUniqueRecord(idx.byPatronymic[f], rec)
			}
			if rec.init2 == 0 {
				r, _ := utf8.DecodeRuneInString(normalizeYo(pat))
				rec.init2 = r
			}
		}
	}

	if !hasSurname && len(rec.patForms) == 0 {
		return
	}
	idx.records = append(idx.records, rec)
}

func appendUniqueRecord(list []*personRecord, rec *personRecord) []*personRecord {
	// Records are appended one person at a time, so a duplicate can only be the last entry.
	if n := len(list); n > 0 && list[n-1] == rec {
		return list
	}
	return append(list, rec)
}

func normalizeFIOAnchorWord(w string) string {
	clean := strings.Trim(w, ".,:;!?\"'()[]{}")
	if clean == "" {
		return ""
	}
	if hasAllCapsCyrillicWord(clean) || isLowercaseCyrillicWord(clean) {
		clean = titleCaseCyrillicText(clean)
	}
	return clean
}

func parseFIOToPerson(raw string) (surname, given, pat string, i1, i2 rune) {
	trimmed, _ := stripLeadingSalutations(strings.TrimSpace(raw))
	if trimmed == "" {
		trimmed = strings.TrimSpace(raw)
	}

	// 1. Check initials patterns (Петров И.С., И.С. Петров, Волк И.)
	if sPart, initLetters, dotCount, _, ok := splitInitialsMatch(trimmed); ok && dotCount > 0 {
		sNorm := normalizeFIOAnchorWord(sPart)
		inits := []rune(normalizeYo(initLetters))
		var r1, r2 rune
		if len(inits) >= 1 {
			r1 = inits[0]
		}
		if len(inits) >= 2 {
			r2 = inits[1]
		}
		return sNorm, "", "", r1, r2
	}

	fields := strings.Fields(trimmed)
	if len(fields) >= 2 {
		lastNorm := normalizeYo(strings.Trim(fields[len(fields)-1], ".,:;!?\"'()[]{}"))
		switch lastNorm {
		case "оглы", "кызы", "уулу", "улы", "гызы":
			switch len(fields) {
			case 3:
				return "", normalizeFIOAnchorWord(fields[0]), normalizeFIOAnchorWord(fields[1]) + " " + lastNorm, 0, 0
			case 4:
				return normalizeFIOAnchorWord(fields[0]), normalizeFIOAnchorWord(fields[1]), normalizeFIOAnchorWord(fields[2]) + " " + lastNorm, 0, 0
			}
		}
	}

	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		if nf := normalizeFIOAnchorWord(f); nf != "" {
			parts = append(parts, nf)
		}
	}

	switch len(parts) {
	case 3:
		if IsPatronymicForm(parts[2]) {
			return parts[0], parts[1], parts[2], 0, 0
		}
		if IsPatronymicForm(parts[1]) {
			return parts[2], parts[0], parts[1], 0, 0
		}
		if IsFirstNameForm(parts[0]) {
			return parts[2], parts[0], parts[1], 0, 0
		}
		return parts[0], parts[1], parts[2], 0, 0
	case 2:
		if IsPatronymicForm(parts[1]) {
			return "", parts[0], parts[1], 0, 0
		}
		fn0 := IsFirstNameForm(parts[0])
		fn1 := IsFirstNameForm(parts[1])
		ds0 := IsDictSurnameForm(parts[0])
		ds1 := IsDictSurnameForm(parts[1])
		switch {
		case fn0 && !fn1:
			return parts[1], parts[0], "", 0, 0
		case fn1 && !fn0:
			return parts[0], parts[1], "", 0, 0
		case ds0 && !ds1:
			return parts[0], parts[1], "", 0, 0
		case ds1 && !ds0:
			return parts[1], parts[0], "", 0, 0
		default:
			return parts[0], parts[1], "", 0, 0
		}
	}
	return "", "", "", 0, 0
}

func recoverCanonicalSurnameBase(w string) (string, bool) {
	if indeclinableSurnames[w] || strings.HasSuffix(w, "ых") || strings.HasSuffix(w, "их") {
		return w, false
	}

	// Adjectival -ский/-цкий/-ской/-цкой case endings
	for _, end := range []string{"ского", "скому", "ским", "ском", "ская", "ской", "скую", "скою", "ские", "ских", "скими"} {
		if strings.HasSuffix(w, end) {
			stem := strings.TrimSuffix(w, strings.TrimPrefix(end, "ск"))
			if hasMinRunes(strings.TrimSuffix(stem, "ск"), 2) {
				if strings.HasSuffix(w, "ской") {
					if _, ok := dictSurnameForms[w]; ok {
						return w, false
					}
				}
				return stem + "ий", true
			}
		}
	}
	for _, end := range []string{"цкого", "цкому", "цким", "цком", "цкая", "цкой", "цкую", "цкою", "цкие", "цких", "цкими"} {
		if strings.HasSuffix(w, end) {
			stem := strings.TrimSuffix(w, strings.TrimPrefix(end, "цк"))
			if hasMinRunes(strings.TrimSuffix(stem, "цк"), 2) {
				return stem + "ий", true
			}
		}
	}

	// Possessive -ов/-ев/-ин/-ын case endings
	for _, end := range []string{"ова", "ову", "овым", "ове", "овой", "овою", "овы", "овых", "овыми",
		"ева", "еву", "евым", "еве", "евой", "евою", "евы", "евых", "евыми",
		"ина", "ину", "иным", "ине", "иной", "иною", "ины", "иных", "иными",
		"ына", "ыну", "ыным", "ыне", "ыной", "ыною", "ыны", "ыных", "ыными"} {
		if strings.HasSuffix(w, end) {
			sufLen := len(end) - len("ов")
			// end starts with 4-byte two-Cyrillic-letter stem suffix ("ов", "ев", "ин", "ын")
			base := w[:len(w)-sufLen]
			stemBefore := w[:len(w)-len(end)]
			if hasMinRunes(stemBefore, 2) && hasCyrillicVowel(stemBefore) {
				return base, true
			}
		}
	}

	// General adjectival -ого/-ому/-ым/-ая/-ой/... on known/lengthy stems
	for _, end := range []string{"ого", "ому", "ою", "ую", "ая", "ым", "ом", "ой", "ые", "ых", "ыми"} {
		if strings.HasSuffix(w, end) {
			stem := strings.TrimSuffix(w, end)
			if hasMinRunes(stem, 3) && hasCyrillicVowel(stem) {
				if _, ok := dictSurnameForms[stem+"ый"]; ok {
					return stem + "ый", true
				}
				if _, ok := dictSurnameForms[stem+"ой"]; ok {
					return stem + "ой", true
				}
				if _, ok := ambiguousSurnameForms[stem+"ый"]; ok {
					return stem + "ый", true
				}
			}
		}
	}

	// Soft-sign masculine cases (Бондарю -> Бондарь)
	for _, end := range []string{"я", "ю", "ем", "е"} {
		if strings.HasSuffix(w, end) {
			cand := strings.TrimSuffix(w, end) + "ь"
			if _, ok := dictSurnameForms[cand]; ok {
				return cand, true
			}
			if _, ok := ambiguousSurnameForms[cand]; ok {
				return cand, true
			}
		}
	}

	// Hard consonant masculine cases (Грефу -> Греф, Шмидта -> Шмидт, Абрамовича -> Абрамович)
	for _, end := range []string{"а", "у", "ом", "ем", "е"} {
		if strings.HasSuffix(w, end) {
			cand := strings.TrimSuffix(w, end)
			if _, ok := dictSurnameForms[cand]; ok {
				return cand, true
			}
			if _, ok := ambiguousSurnameForms[cand]; ok {
				return cand, true
			}
		}
	}

	return w, false
}

type personGender uint8

const (
	genderUnknown personGender = iota
	genderMale
	genderFemale
)

func detectPersonGender(given, pat string) personGender {
	p := normalizeYo(strings.TrimSpace(pat))
	if p != "" {
		for _, suf := range []string{
			"овна", "овны", "овне", "овну", "овной", "овною",
			"евна", "евны", "евне", "евну", "евной", "евною",
			"ична", "ичны", "ичне", "ичну", "ичной", "ичною",
			"кызы", "гызы",
		} {
			if strings.HasSuffix(p, suf) {
				return genderFemale
			}
		}
		for _, suf := range []string{
			"ович", "овича", "овичу", "овичем", "овиче",
			"евич", "евича", "евичу", "евичем", "евиче",
			"ич", "ича", "ичу", "ичем", "иче",
			"оглы", "уулу", "улы",
		} {
			if strings.HasSuffix(p, suf) {
				return genderMale
			}
		}
	}
	g := normalizeYo(strings.TrimSpace(given))
	if g != "" {
		_, isMaleBase := maleGivenSet[g]
		_, isFemBase := femaleGivenSet[g]
		if isMaleBase && !isFemBase {
			return genderMale
		}
		if isFemBase && !isMaleBase {
			return genderFemale
		}
		if base, ok := givenFormToBase[g]; ok {
			_, m := maleGivenSet[base]
			_, f := femaleGivenSet[base]
			if m && !f {
				return genderMale
			}
			if f && !m {
				return genderFemale
			}
		}
	}
	return genderUnknown
}

func filterGenderedSurnameForms(forms []string, g personGender) []string {
	if g == genderUnknown || len(forms) <= 1 {
		return forms
	}
	isFemPossessive := func(w string) bool {
		for _, suf := range []string{
			"ова", "овой", "ову", "овою",
			"ева", "евой", "еву", "евою",
			"ина", "иной", "ину", "иною",
			"ына", "ыной", "ыну", "ыною",
		} {
			if strings.HasSuffix(w, suf) {
				return true
			}
		}
		return false
	}
	isMascPossessive := func(w string) bool {
		for _, suf := range []string{
			"ов", "овым", "ове",
			"ев", "евым", "еве",
			"ин", "иным", "ине",
			"ын", "ыным", "ыне",
		} {
			if strings.HasSuffix(w, suf) {
				return true
			}
		}
		return false
	}
	isFemAdj := func(w string) bool {
		for _, suf := range []string{"ская", "цкая", "скую", "цкую", "скою", "цкою", "ая", "яя", "ую", "юю"} {
			if strings.HasSuffix(w, suf) {
				return true
			}
		}
		return false
	}
	isMascAdj := func(w string) bool {
		for _, suf := range []string{"ский", "цкий", "ского", "цкого", "скому", "цкому", "ским", "цким", "ском", "цком", "ый", "ий", "ого", "ому", "ым", "ом", "его", "ему", "им", "ем"} {
			if strings.HasSuffix(w, suf) {
				return true
			}
		}
		return false
	}

	var hasFemPoss, hasMascPoss, hasFemAdj, hasMascAdj bool
	for _, f := range forms {
		if isFemPossessive(f) {
			hasFemPoss = true
		}
		if isMascPossessive(f) {
			hasMascPoss = true
		}
		if isFemAdj(f) {
			hasFemAdj = true
		}
		if isMascAdj(f) {
			hasMascAdj = true
		}
	}
	if !(hasFemPoss && hasMascPoss) && !(hasFemAdj && hasMascAdj) {
		return forms
	}

	out := make([]string, 0, len(forms))
	for _, f := range forms {
		if hasFemPoss && hasMascPoss {
			if g == genderFemale && (isMascPossessive(f) || strings.HasSuffix(f, "ы") || strings.HasSuffix(f, "ых") || strings.HasSuffix(f, "ыми")) {
				continue
			}
			if g == genderMale && (isFemPossessive(f) && !strings.HasSuffix(f, "ова") && !strings.HasSuffix(f, "ева") && !strings.HasSuffix(f, "ина") && !strings.HasSuffix(f, "ына") && !strings.HasSuffix(f, "ову") && !strings.HasSuffix(f, "еву") && !strings.HasSuffix(f, "ину") && !strings.HasSuffix(f, "ыну")) {
				continue
			}
		}
		if hasFemAdj && hasMascAdj {
			if g == genderFemale && (isMascAdj(f) || strings.HasSuffix(f, "ие") || strings.HasSuffix(f, "их") || strings.HasSuffix(f, "ими") || strings.HasSuffix(f, "ые") || strings.HasSuffix(f, "ых") || strings.HasSuffix(f, "ыми")) {
				continue
			}
			if g == genderMale && (isFemAdj(f) || strings.HasSuffix(f, "ской") || strings.HasSuffix(f, "цкой") || strings.HasSuffix(f, "ой") || strings.HasSuffix(f, "ей") || strings.HasSuffix(f, "ою") || strings.HasSuffix(f, "ею")) {
				if !strings.HasSuffix(f, "ой") || strings.HasSuffix(f, "ской") || strings.HasSuffix(f, "цкой") {
					continue
				}
			}
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return forms
	}
	return out
}

func expandIndexedSurnameFormsForGender(raw string, g personGender) []string {
	forms := expandIndexedSurnameForms(raw)
	return filterGenderedSurnameForms(forms, g)
}

func expandIndexedSurnameForms(raw string) []string {
	norm := normalizeYo(strings.TrimSpace(raw))
	if !hasMinRunes(norm, 2) {
		return nil
	}
	if strings.Contains(norm, "-") {
		parts := strings.Split(norm, "-")
		if len(parts) == 2 {
			b0, _ := recoverCanonicalSurnameBase(parts[0])
			b1, _ := recoverCanonicalSurnameBase(parts[1])
			forms := BuildSurnameForms(b0 + "-" + b1)
			return appendUniqueForms(forms, norm)
		}
		return BuildSurnameForms(norm)
	}
	base, recovered := recoverCanonicalSurnameBase(norm)
	if recovered {
		forms := BuildSurnameForms(base)
		return appendUniqueForms(forms, norm)
	}
	return BuildSurnameForms(norm)
}

func buildPatronymicForms(raw string) []string {
	norm := normalizeYo(strings.TrimSpace(raw))
	if !hasMinRunes(norm, 4) {
		return nil
	}
	if strings.Contains(norm, " ") {
		return []string{norm}
	}
	// Female patronymic endings
	for _, end := range []string{
		"овна", "овны", "овне", "овну", "овной", "овною",
		"евна", "евны", "евне", "евну", "евной", "евною",
		"ична", "ичны", "ичне", "ичну", "ичной", "ичною",
	} {
		if strings.HasSuffix(norm, end) {
			stem := strings.TrimSuffix(norm, end)
			if !hasMinRunes(stem, 2) {
				continue
			}
			switch {
			case strings.HasPrefix(end, "ов"):
				stem += "овн"
			case strings.HasPrefix(end, "ев"):
				stem += "евн"
			default:
				stem += "ичн"
			}
			return []string{stem + "а", stem + "ы", stem + "е", stem + "у", stem + "ой", stem + "ою"}
		}
	}
	// Male patronymic endings
	for _, suf := range []string{"овича", "овичу", "овичем", "овиче", "ович",
		"евича", "евичу", "евичем", "евиче", "евич",
		"ича", "ичу", "ичем", "иче", "ич"} {
		if strings.HasSuffix(norm, suf) {
			stem := strings.TrimSuffix(norm, suf)
			if hasMinRunes(stem, 2) {
				var base string
				switch {
				case strings.HasPrefix(suf, "ов"):
					base = stem + "ович"
				case strings.HasPrefix(suf, "ев"):
					base = stem + "евич"
				default:
					base = stem + "ич"
				}
				return []string{base, base + "а", base + "у", base + "ем", base + "е"}
			}
		}
	}
	return []string{norm}
}

var (
	rePersonWord = regexp.MustCompile(`(?:[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?|[А-ЯЁ]{2,}(?:-[А-ЯЁ]{2,})?|[а-яё]{2,}(?:-[а-яё]{2,})?)`)
	postGeoNouns = map[string]bool{
		"улица": true, "улицы": true, "улице": true, "улицу": true, "улицей": true, "ул": true,
		"проспект": true, "проспекта": true, "проспекту": true, "пр": true,
		"переулок": true, "переулка": true, "переулку": true, "пер": true,
		"площадь": true, "площади": true, "площадью": true, "пл": true,
		"бульвар": true, "бульвара": true, "бульвару": true,
		"шоссе": true, "набережная": true, "набережной": true, "набережную": true,
		"проезд": true, "тупик": true, "аллея": true, "аллеи": true,
		"область": true, "области": true, "край": true, "края": true,
		"район": true, "района": true, "округ": true, "станция": true, "станции": true,
	}
	preAddressPrefixes = []string{
		"ул.", "пр.", "пер.", "пл.", "д.", "с.", "обл.", "р-н", "бул.", "наб.", "ш.",
		"улица", "улицы", "улице", "улицу", "проспект", "проспекта", "проспекту",
		"переулок", "переулка", "переулку", "площадь", "площади", "бульвар", "бульвара",
		"шоссе", "набережная", "набережной", "проезд", "проезда", "тупик", "аллея", "аллеи",
		"город", "города", "село", "деревня", "поселок", "посёлок",
	}
)

func isFollowedByGeographicNoun(text string, end int) bool {
	pos := end
	for pos < len(text) {
		r, sz := utf8.DecodeRuneInString(text[pos:])
		if r == ' ' || r == '\t' || r == '\u00a0' {
			pos += sz
			continue
		}
		break
	}
	wordStart := pos
	for pos < len(text) {
		r, sz := utf8.DecodeRuneInString(text[pos:])
		if unicode.Is(unicode.Cyrillic, r) {
			pos += sz
			continue
		}
		break
	}
	if pos == wordStart {
		return false
	}
	return postGeoNouns[normalizeYo(text[wordStart:pos])]
}

func isPrecededByAddressPrefix(text string, start int) bool {
	win := strings.TrimSpace(sameLineWindowBefore(text, start, 14))
	if win == "" {
		return false
	}
	for _, pref := range preAddressPrefixes {
		if strings.HasSuffix(win, pref) {
			beforeIdx := len(win) - len(pref)
			if beforeIdx == 0 {
				return true
			}
			r, _ := utf8.DecodeLastRuneInString(win[:beforeIdx])
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				return true
			}
		}
	}
	if strings.HasSuffix(win, "г.") {
		before := strings.TrimSpace(strings.TrimSuffix(win, "г."))
		if before == "" {
			return true
		}
		r, _ := utf8.DecodeLastRuneInString(before)
		// "2025 г. Петров" has a trailing year digit before "г.", whereas "г. Петров" / "в г. Петров" is a city prefix.
		if !unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func (idx *PersonIndex) isBlockedStandaloneSurname(word string) bool {
	if utf8.RuneCountInString(word) <= 3 {
		return true
	}
	for _, part := range strings.Split(word, "-") {
		norm := normalizeYo(part)
		if _, blocked := surnameStoplist[norm]; blocked {
			return true
		}
		if fioStopWords[norm] || nonFIOKeywords[strings.ToUpper(part)] {
			return true
		}
		if isPersonRoleWord(part) || isSalutationWord(part) {
			return true
		}
		if _, isName := firstNameForms[norm]; isName {
			return true
		}
		if _, isDict := dictSurnameForms[norm]; !isDict {
			if _, isAmb := ambiguousSurnameForms[norm]; isAmb {
				return true
			}
		}
	}
	return false
}

func (idx *PersonIndex) sharesGivenAndPatronymic(n1, n2 string) bool {
	if len(idx.byPatronymic[n2]) == 0 {
		return false
	}
	for _, rec := range idx.byGiven[n1] {
		if slices.Contains(rec.patForms, n2) {
			return true
		}
	}
	return false
}

func (idx *PersonIndex) matchesInitials(val string) bool {
	surnamePart, initLetters, dotCount, initialsFirst, ok := splitInitialsMatch(val)
	if !ok || dotCount == 0 || dotCount > 2 {
		return false
	}
	sNorm := normalizeYo(surnamePart)
	if _, blocked := surnameStoplist[sNorm]; blocked {
		return false
	}
	if nonFIOKeywords[strings.ToUpper(surnamePart)] || addressAbbreviations[strings.ToUpper(surnamePart)] {
		return false
	}
	if dotCount == 1 && initialsFirst && addressAbbreviations[initLetters] {
		return false
	}
	records := idx.bySurname[sNorm]
	if len(records) == 0 {
		return false
	}
	inits := []rune(normalizeYo(initLetters))
	if len(inits) == 0 {
		return false
	}
	for _, rec := range records {
		if rec.init1 != 0 && rec.init1 != inits[0] {
			continue
		}
		if dotCount >= 2 && len(inits) >= 2 && rec.init2 != 0 && rec.init2 != inits[1] {
			continue
		}
		return true
	}
	return false
}

func (idx *PersonIndex) findVariantCandidates(text string) []scoredCandidate {
	if idx.Len() == 0 || !hasCyrillic(text) {
		return nil
	}
	ensureNamesLoaded()

	var cands []scoredCandidate
	words := rePersonWord.FindAllStringIndex(text, -1)
	for i, sp := range words {
		ws, we := sp[0], sp[1]
		if !isBoundaryBefore(text, ws) || !IsBoundaryAfter(text, we) {
			continue
		}
		word := text[ws:we]
		norm := normalizeYo(word)

		// 1. Standalone surname mention (length > 3, non-ambiguous, non-stoplist, not geo/street)
		if !idx.isBlockedStandaloneSurname(word) && len(idx.bySurname[norm]) > 0 {
			if (!isLowercaseCyrillicWord(word) || !isLikelyVerbOrGreetingPrefix(word)) &&
				!isFollowedByGeographicNoun(text, we) && !isPrecededByAddressPrefix(text, ws) {
				cands = append(cands, scoredCandidate{
					Start:   ws,
					End:     we,
					Value:   word,
					Type:    EntityFIO,
					Score:   0.78,
					ruleSig: "ctx:person_surname",
				})
			}
		}

		// 2. Adjacent "FirstName Patronymic" pair matching same indexed person
		if i+1 < len(words) {
			nws, nwe := words[i+1][0], words[i+1][1]
			if isHorizontalSpace(text[we:nws]) && IsBoundaryAfter(text, nwe) {
				n2 := normalizeYo(text[nws:nwe])
				if idx.sharesGivenAndPatronymic(norm, n2) {
					cands = append(cands, scoredCandidate{
						Start:   ws,
						End:     nwe,
						Value:   text[ws:nwe],
						Type:    EntityFIO,
						Score:   0.82,
						ruleSig: "ctx:person_name_pat",
					})
				}
			}
		}
	}

	// 3. Initials + Surname mentions matching indexed person (skip regexes when text contains no dot)
	if strings.IndexByte(text, '.') >= 0 {
		for _, re := range []*regexp.Regexp{ReFIOInitials1, ReFIOInitials2, ReFIOInitialsCaps1, ReFIOInitialsCaps2} {
			for _, loc := range re.FindAllStringSubmatchIndex(text, -1) {
				s, e := loc[2], loc[3]
				if s < 0 || !IsBoundaryAfter(text, e) {
					continue
				}
				sub := strings.TrimSpace(text[s:e])
				if idx.matchesInitials(sub) {
					cands = append(cands, scoredCandidate{
						Start:   s,
						End:     e,
						Value:   sub,
						Type:    EntityFIO,
						Score:   0.94,
						ruleSig: "ctx:person_initials",
					})
				}
			}
		}
	}

	return cands
}

// FindTextMatchesInContext detects PII entities in text using both standard rules and
// second-pass coreference mentions for people indexed in idx.
// Passing nil for idx behaves identically to FindTextMatchesWithOptions.
// Results are cached in idx: table columns often repeat the same few texts many times.
func FindTextMatchesInContext(text string, disabled map[string]bool, idx *PersonIndex) []TextMatch {
	if idx == nil || len(disabled) > 0 {
		return findTextMatchesInContext(text, disabled, idx)
	}
	idx.flush()
	if cached, ok := idx.matches.get(text); ok {
		return slices.Clone(cached)
	}
	found := findTextMatchesInContext(text, nil, idx)
	idx.matches.put(text, found)
	return slices.Clone(found)
}

func findTextMatchesInContext(text string, disabled map[string]bool, idx *PersonIndex) []TextMatch {
	if isEntityTypeDisabled(disabled, EntityFIO) || idx.Len() == 0 {
		return FindTextMatchesWithOptions(text, disabled)
	}
	raw := findScoredCandidates(text, disabled, false)
	variants := idx.findVariantCandidates(text)
	if len(variants) > 0 {
		raw = append(raw, variants...)
	}
	if len(raw) == 0 {
		return nil
	}
	above := raw[:0]
	for _, c := range raw {
		if c.Score >= DefaultThreshold {
			above = append(above, c)
		}
	}
	if len(above) == 0 {
		return nil
	}
	resolved := resolveCandidateOverlaps(above)
	out := make([]TextMatch, len(resolved))
	for i, c := range resolved {
		out[i] = TextMatch{
			Start:      c.Start,
			End:        c.End,
			Value:      c.Value,
			EntityType: c.Type,
		}
	}
	return out
}
