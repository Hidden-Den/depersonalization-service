package detector

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PersonRoleStems lists lowercase Russian person-role stems shared between
// text detection (ReFIOPrefixed) and table column header classification.
var PersonRoleStems = []string{
	"сотрудник",
	"клиент",
	"пациент",
	"работник",
	"физлиц",
	"физ. лиц",
	"арендодател",
	"арендатор",
	"гражданин",
	"гражданк",
	"предпринимател",
	"директор",
	"гендиректор",
	"руководител",
	"представител",
	"исполнител",
	"ответственн",
	"заявител",
	"получател",
	"отправител",
	"заказчик",
	"покупател",
	"абонент",
	"студент",
	"ученик",
	"учениц",
	"родител",
	"водител",
	"подписант",
	"контактное лицо",
	"контактного лица",
	"контактному лицу",
	"контактным лицом",
	"контактном лице",
	"менеджер",
	"врач",
	"учащ",
	"пользовател",
	"автор",
	"создател",
	"куратор",
	"инициатор",
	"владелец",
	"владельц",
	"участник",
	"участниц",
	"кандидат",
	"респондент",
	"тестируем",
	"обучающ",
	"слушател",
}

var (
	ReFIOTurkic = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])([А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?\s+[А-ЯЁ][а-яё]+\s+[А-ЯЁ][а-яё]+\s+(?:оглы|кызы|уулу|улы|гызы))`)

	ReFIOPrefixed         *regexp.Regexp
	ReFIOPrefixedInitials *regexp.Regexp
	rePersonRoleWord      *regexp.Regexp

	ReFIOInitialsCaps1 = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])([А-ЯЁ]{2,}(?:-[А-ЯЁ]{2,})?(?:\s+[А-ЯЁ]\.\s*[А-ЯЁ]\.|\s+[А-ЯЁ]\.))`)
	ReFIOInitialsCaps2 = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])((?:[А-ЯЁ]\.\s*[А-ЯЁ]\.|[А-ЯЁ]\.)\s*[А-ЯЁ]{2,}(?:-[А-ЯЁ]{2,})?)`)

	reCapsRunWord = regexp.MustCompile(`[А-ЯЁ]{2,}(?:-[А-ЯЁ]{2,})?|[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?`)
	reTurkicTitle = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])([А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?\s+[А-ЯЁ][а-яё]+\s+[А-ЯЁ][а-яё]+\s+(?:[Оо]глы|[Кк]ызы|[Уу]улу|[Уу]лы|[Гг]ызы))`)
)

var upperAcronyms = map[string]bool{
	"ООО": true, "ОАО": true, "ЗАО": true, "ПАО": true, "АО": true, "ИП": true,
	"РФ": true, "СССР": true, "СНГ": true, "ИНН": true, "СНИЛС": true, "ОГРН": true,
	"КПП": true, "БИК": true, "ОКПО": true, "ФИО": true, "НДС": true, "МВД": true,
	"ФНС": true, "ФСБ": true, "УФМС": true, "УМВД": true, "МФЦ": true, "ЗАГС": true,
	"ГИБДД": true, "СНТ": true, "ТСЖ": true, "ГБУ": true, "ФГБУ": true, "МБУ": true,
	"МУП": true, "ГУП": true, "ФГУП": true, "ТТН": true, "ПДН": true, "РКН": true,
	"ЭТК": true, "ВУ": true, "ОСАГО": true, "КАСКО": true, "ДМС": true, "ОМС": true,
}

func init() {
	roleExpr := buildRoleAlternation(true)
	ReFIOPrefixed = regexp.MustCompile(`(?i:(?:^|[^\p{L}\p{N}_])(?:` + roleExpr + `)[:\s]+)([А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?(?:\s+[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?){1,2})`)
	ReFIOPrefixedInitials = regexp.MustCompile(`(?i:(?:^|[^\p{L}\p{N}_])(?:` + roleExpr + `)[:\s]+)([А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?\s+[А-ЯЁ]\.(?:\s*[А-ЯЁ]\.)?|(?:[А-ЯЁ]\.\s*){1,2}[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?)`)
	rePersonRoleWord = regexp.MustCompile(`^(?:` + buildRoleAlternation(false) + `)$`)
}

func buildRoleAlternation(withPhrases bool) string {
	var parts []string
	seen := make(map[string]bool)
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			parts = append(parts, p)
		}
	}

	if withPhrases {
		// Text-only markers & multi-word phrases first.
		add(`фио`)
		add(`подписал(?:а|и)?`)
		add(`сдал(?:а|и)?`)
		add(`принял(?:а|и)?`)
		add(`ип`)
		add(`граждан(?:ин(?:а|у|ом|е)?|к(?:а|и|е|у|ой))(?:\s+(?:российской\s+федерации|рф))?`)
		add(`контактн(?:ое|ого|ому|ым|ом)\s+лиц(?:о|а|у|ом|е)`)
		add(`физ\.?\s*лиц(?:о|а|у|ом|е)`)
	} else {
		// Exact single-word role inflections (yo-normalized to е).
		add(`фио`)
		add(`гражданин(?:а|у|ом|е)?`)
		add(`гражданк(?:а|и|е|у|ой)?`)
		add(`физлиц(?:о|а|у|ом|е)?`)
	}

	for _, stem := range PersonRoleStems {
		switch {
		case strings.HasPrefix(stem, "физ"), strings.HasPrefix(stem, "контактн"),
			stem == "гражданин", stem == "гражданк":
			continue
		case stem == "ответственн":
			add(`ответственн(?:ый|ого|ому|ым|ом|ая|ой|ую|ое|ые|ых|ыми)`)
		case stem == "владелец", stem == "владельц":
			add(`владел(?:ец|ьц(?:а|у|ем|е))`)
		case stem == "учащ", stem == "обучающ":
			add(regexp.QuoteMeta(stem) + `(?:ий|его|ему|им|ем|ие|их|ими|ая|ей|ую)`)
		case stem == "тестируем":
			add(`тестируем(?:ый|ого|ому|ым|ом|ая|ой|ую|ое|ые|ых|ыми)`)
		case strings.HasSuffix(stem, "тел"):
			add(regexp.QuoteMeta(stem) + `(?:ь|я|ю|ем|е|и|ей|ям|ями|ях)`)
		case stem == "студент":
			add(`студент(?:ка|ки|ке|ку|кой|а|у|ом|е|ы|ам|ами|ах)?`)
		case stem == "учениц", stem == "участниц":
			add(regexp.QuoteMeta(stem) + `(?:а|ы|е|у|ей|ою)?`)
		case stem == "врач":
			add(`врач(?:а|у|ом|ем|е|и|ей)?`)
		default:
			add(regexp.QuoteMeta(stem) + `(?:а|у|ом|ем|е|ы|и|ам|ами|ах)?`)
		}
	}

	return strings.Join(parts, "|")
}

// IsPersonRoleWord reports whether word matches a known single-word Russian person-role
// noun or role adjective inflection (e.g. "менеджер", "врачу", "ответственного"),
// rejecting derived non-role nouns ("ответственность", "врачебный") and surnames
// sharing a prefix (e.g. "Врачёв", "Авторханов", "Студентов").
func IsPersonRoleWord(word string) bool {
	norm := normalizeYo(strings.Trim(word, ".,:;!?\"'()[]{} \t"))
	if norm == "" {
		return false
	}
	if norm == "ответственность" || norm == "ответственности" || norm == "ответственностью" ||
		norm == "персонал" || strings.HasPrefix(norm, "персональн") {
		return false
	}
	return rePersonRoleWord.MatchString(norm)
}

func isPersonRoleWord(word string) bool {
	return IsPersonRoleWord(word)
}

func hasFirstNameOrPatronymic(s string) bool {
	for _, p := range strings.Fields(s) {
		if IsFirstNameForm(p) || IsPatronymicForm(p) {
			return true
		}
	}
	return false
}

var salutationWords = map[string]bool{
	"уважаемый": true, "уважаемая": true, "уважаемое": true, "уважаемые": true,
	"уважаемого": true, "уважаемому": true, "уважаемым": true, "уважаемом": true,
	"уважаемой": true, "уважаемую": true, "уважаемою": true,
	"уважаемых": true, "уважаемыми": true,
	"многоуважаемый": true, "многоуважаемая": true, "многоуважаемое": true, "многоуважаемые": true,
	"многоуважаемого": true, "многоуважаемому": true, "многоуважаемым": true, "многоуважаемом": true,
	"многоуважаемой": true, "многоуважаемую": true, "многоуважаемою": true,
	"многоуважаемых": true, "многоуважаемыми": true,
	"дорогой": true, "дорогая": true, "дорогое": true, "дорогие": true,
	"дорогого": true, "дорогому": true, "дорогим": true, "дорогом": true,
	"дорогую": true, "дорогою": true, "дорогих": true, "дорогими": true,
	"господин": true, "господина": true, "господину": true, "господином": true, "господине": true,
	"господа": true, "господ": true, "господам": true, "господами": true, "господах": true,
	"госпожа": true, "госпожи": true, "госпоже": true, "госпожу": true, "госпожой": true, "госпожою": true,
	"госпожей": true, "госпожею": true,
	"г-н": true, "г-на": true, "г-ну": true, "г-ном": true, "г-не": true,
	"г-жа": true, "г-жи": true, "г-же": true, "г-жу": true, "г-жой": true, "г-жою": true,
}

func isSalutationWord(word string) bool {
	norm := normalizeYo(strings.Trim(word, ".,:;!?\"'()[]{} \t\u00a0"))
	return salutationWords[norm]
}

// stripLeadingSalutations removes leading salutation words ("Уважаемый", "Г-н", ...)
// separated by horizontal whitespace, returning the remaining substring and its byte offset.
func stripLeadingSalutations(val string) (string, int) {
	offset := 0
	for offset < len(val) {
		rest := val[offset:]
		wordEnd := len(rest)
		for i, r := range rest {
			if r == ' ' || r == '\t' || r == '\u00a0' {
				wordEnd = i
				break
			}
		}
		word := rest[:wordEnd]
		if !isSalutationWord(word) {
			break
		}
		if wordEnd == len(rest) {
			return "", offset + wordEnd
		}
		nextStart := wordEnd
		for nextStart < len(rest) {
			r, size := utf8.DecodeRuneInString(rest[nextStart:])
			if r != ' ' && r != '\t' && r != '\u00a0' {
				break
			}
			nextStart += size
		}
		offset += nextStart
	}
	return val[offset:], offset
}

func fioHasInitialsOrPatronymic(val string) bool {
	if _, _, dotCount, _, ok := splitInitialsMatch(val); ok && dotCount > 0 {
		return true
	}
	tc := titleCaseCyrillicText(val)
	for _, w := range strings.Fields(tc) {
		if IsPatronymicForm(w) {
			return true
		}
		switch strings.ToLower(w) {
		case "оглы", "кызы", "уулу", "улы", "гызы":
			return true
		}
	}
	return false
}

// IsRolePrefixedFIOValid checks 2-3 capitalized words after a role prefix,
// allowing non-morphological surnames when paired with a dictionary given name or patronymic.
// A 3-word match requires a patronymic so "роль + Организация + Имя Фамилия" is not fused.
func IsRolePrefixedFIOValid(s string) bool {
	parts := strings.Fields(s)
	if len(parts) < 2 || len(parts) > 3 {
		return false
	}
	for _, p := range parts {
		if isPersonRoleWord(p) || isSalutationWord(p) || (!IsFirstNameForm(p) && nonFIOKeywords[strings.ToUpper(p)]) {
			return false
		}
	}
	if !IsFIOValid(s) {
		return false
	}
	if len(parts) == 3 {
		return IsPatronymicForm(parts[1]) || IsPatronymicForm(parts[2])
	}
	return hasFirstNameOrPatronymic(s)
}

// IsRolePrefixedInitialsValid checks surname + initials after a role prefix,
// allowing non-morphological surnames such as "Ким А." while keeping stop-lists intact.
func IsRolePrefixedInitialsValid(s string) bool {
	surname, initLetters, dotCount, initialsFirst, ok := splitInitialsMatch(s)
	if !ok || dotCount == 0 || dotCount > 2 {
		return false
	}
	for _, sp := range strings.Split(surname, "-") {
		if !isCapitalizedPart(sp) || fioStopWords[strings.ToLower(sp)] {
			return false
		}
	}
	if isPersonRoleWord(surname) || isSalutationWord(surname) {
		return false
	}
	surUpper := strings.ToUpper(surname)
	if nonFIOKeywords[surUpper] || addressAbbreviations[surUpper] {
		return false
	}
	if _, blocked := surnameStoplist[normalizeYo(surname)]; blocked {
		return false
	}
	if dotCount == 1 && initialsFirst && addressAbbreviations[initLetters] {
		return false
	}
	return true
}

// IsTurkicFIOValid verifies 4-word Turkic names ending in оглы/кызы/уулу/улы/гызы.
func IsTurkicFIOValid(s string) bool {
	parts := strings.Fields(s)
	if len(parts) != 4 {
		return false
	}
	switch strings.ToLower(parts[3]) {
	case "оглы", "кызы", "уулу", "улы", "гызы":
	default:
		return false
	}
	if isPersonRoleWord(parts[0]) || isSalutationWord(parts[0]) {
		return false
	}
	return IsFIOValid(strings.Join(parts[:3], " "))
}

var nonSurnamePrefixWords = map[string]bool{
	"прошу": true, "просим": true, "благодарю": true, "благодарим": true,
	"здравствуй": true, "здравствуйте": true, "привет": true, "приветствуем": true,
	"спасибо": true, "пожалуйста": true, "коллеги": true, "друзья": true,
	"передал": true, "сказал": true, "направил": true, "получил": true,
	"отправил": true, "сообщил": true, "подтвердил": true, "поручил": true,
	"попросил": true, "прислал": true, "подписал": true, "подготовил": true,
	"согласовал": true, "утвердил": true, "написал": true, "указал": true,
	"ждем": true, "ждём": true, "проверьте": true, "сообщите": true,
}

func isLikelyVerbOrGreetingPrefix(word string) bool {
	norm := normalizeYo(word)
	if nonSurnamePrefixWords[norm] || isPersonRoleWord(word) {
		return true
	}
	// Common verbs and short-form adjectives that must not be treated as surnames/patronymics.
	// Note: "ала", "яла", "ила", "ела", etc. cover most past-tense feminine verbs.
	for _, suf := range []string{
		"ать", "ять", "еть", "ить", "уть", "оть", "ыть", "ться", "тись",
		"айте", "яйте", "ейте", "ите", "уйте", "ьте",
		"аем", "яем", "уем", "ием", "ают", "яют", "уют",
		"ала", "яла", "ила", "ела", "ало", "яло", "ило", "ело",
		"али", "яли", "или", "ели",
		"шла", "шли", "шло", "шел", "шёл",
		"лась", "лись", "лось", "лся",
		"сла", "сли", "зла", "зли", "гла", "гли",
		"овал", "ировал", "ирует", "ает", "яет",
	} {
		if strings.HasSuffix(norm, suf) && hasMinRunes(strings.TrimSuffix(norm, suf), 2) {
			return true
		}
	}
	return false
}

// IsFullFIOPatronymicValid validates 3-word "Surname FirstName Patronymic" matches,
// rejecting sentence-opening verbs/roles before "FirstName Patronymic" so the latter
// is matched cleanly on its own by IsNamePatronymicValid.
func IsFullFIOPatronymicValid(s string) bool {
	if !IsFIOValid(s) {
		return false
	}
	parts := strings.Fields(s)
	if len(parts) != 3 {
		return false
	}
	if !IsSurnameOrAmbiguousForm(parts[0]) && IsFirstNameForm(parts[1]) && IsPatronymicForm(parts[2]) {
		if isLikelyVerbOrGreetingPrefix(parts[0]) {
			return false
		}
	}
	return true
}

func isAllCapsCyrillicWord(w string) bool {
	upperCount := 0
	for _, r := range w {
		if r == '-' {
			continue
		}
		if !unicode.Is(unicode.Cyrillic, r) || !unicode.IsUpper(r) {
			return false
		}
		upperCount++
	}
	return upperCount >= 2
}

func hasAllCapsCyrillicWord(s string) bool {
	for _, w := range strings.Fields(s) {
		if isAllCapsCyrillicWord(w) {
			return true
		}
	}
	return false
}

func isHorizontalSpace(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r != ' ' && r != '\t' && r != '\u00a0' {
			return false
		}
	}
	return true
}

func titleCaseCyrillicText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	newWord := true
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			var nr rune
			if newWord {
				nr = unicode.ToUpper(r)
				newWord = false
			} else {
				nr = unicode.ToLower(r)
			}
			if utf8.RuneLen(nr) == utf8.RuneLen(r) {
				b.WriteRune(nr)
			} else {
				b.WriteRune(r)
			}
		} else {
			b.WriteRune(r)
			newWord = true
		}
	}
	return b.String()
}

// findCapsFIOMatches detects 2-4 word FIOs written in ALL CAPS or mixed case
// (e.g. "ИВАНОВ ИВАН ИВАНОВИЧ", "ИВАНОВ Иван Иванович") by converting Cyrillic
// runs to Title Case (byte-length invariant in UTF-8) and applying FIO rules,
// requiring at least one dictionary given name or patronymic.
func findCapsFIOMatches(text string) [][2]int {
	rawLocs := reCapsRunWord.FindAllStringIndex(text, -1)
	if len(rawLocs) < 2 {
		return nil
	}

	var words [][2]int
	for _, loc := range rawLocs {
		if !isBoundaryBefore(text, loc[0]) || !IsBoundaryAfter(text, loc[1]) {
			continue
		}
		words = append(words, [2]int{loc[0], loc[1]})
	}
	if len(words) < 2 {
		return nil
	}

	// Group into maximal contiguous runs on a single line, breaking at acronyms.
	var runs [][2]int
	i := 0
	for i < len(words) {
		if upperAcronyms[strings.ToUpper(text[words[i][0]:words[i][1]])] {
			i++
			continue
		}
		runStart := words[i][0]
		j := i + 1
		for j < len(words) {
			if upperAcronyms[strings.ToUpper(text[words[j][0]:words[j][1]])] {
				break
			}
			if !isHorizontalSpace(text[words[j-1][1]:words[j][0]]) {
				break
			}
			j++
		}
		if j-i >= 2 {
			runEnd := words[j-1][1]
			if hasAllCapsCyrillicWord(text[runStart:runEnd]) {
				runs = append(runs, [2]int{runStart, runEnd})
			}
		}
		i = j
	}

	var result [][2]int
	for _, run := range runs {
		runStart, runEnd := run[0], run[1]
		origRun := text[runStart:runEnd]
		tcRun := titleCaseCyrillicText(origRun)
		if len(tcRun) != len(origRun) {
			continue
		}

		var cands [][2]int
		addCand := func(s, e int) {
			if s < 0 || e > len(tcRun) || s >= e {
				return
			}
			if !hasAllCapsCyrillicWord(origRun[s:e]) {
				return
			}
			sub := tcRun[s:e]
			if !hasFirstNameOrPatronymic(sub) {
				return
			}
			cands = append(cands, [2]int{runStart + s, runStart + e})
		}

		for _, loc := range reTurkicTitle.FindAllStringSubmatchIndex(tcRun, -1) {
			s, e := loc[2], loc[3]
			if IsBoundaryAfter(tcRun, e) && IsTurkicFIOValid(tcRun[s:e]) {
				addCand(s, e)
			}
		}
		for _, loc := range ReFIOPatronymic.FindAllStringSubmatchIndex(tcRun, -1) {
			s, e := loc[2], loc[3]
			if IsBoundaryAfter(tcRun, e) {
				sub := tcRun[s:e]
				parts := strings.Fields(sub)
				if len(parts) == 3 && IsFIOValid(sub) && IsSurnameOrAmbiguousForm(parts[0]) {
					addCand(s, e)
				}
			}
		}
		for _, loc := range ReFIOPrefixed.FindAllStringSubmatchIndex(tcRun, -1) {
			s, e := loc[2], loc[3]
			if IsBoundaryAfter(tcRun, e) && IsRolePrefixedFIOValid(tcRun[s:e]) {
				addCand(s, e)
			}
		}
		for _, sp := range findNameSurnameWindows(tcRun, 3) {
			if IsNameSurnameValid(tcRun[sp[0]:sp[1]]) {
				addCand(sp[0], sp[1])
			}
		}
		for _, sp := range findNameSurnameWindows(tcRun, 2) {
			sub := tcRun[sp[0]:sp[1]]
			if IsNameSurnameValid(sub) || IsNamePatronymicValid(sub) {
				addCand(sp[0], sp[1])
			}
		}

		sort.SliceStable(cands, func(a, b int) bool {
			if cands[a][0] != cands[b][0] {
				return cands[a][0] < cands[b][0]
			}
			return cands[a][1] > cands[b][1]
		})
		lastEnd := -1
		for _, c := range cands {
			if c[0] >= lastEnd {
				result = append(result, c)
				lastEnd = c[1]
			}
		}
	}
	return result
}

// IsCapsFIOInitialsValid validates ALL-CAPS surname + initials matches.
func IsCapsFIOInitialsValid(s string) bool {
	surname, initLetters, dotCount, initialsFirst, ok := splitInitialsMatch(s)
	if !ok || dotCount == 0 || dotCount > 2 {
		return false
	}
	if upperAcronyms[strings.ToUpper(surname)] {
		return false
	}
	tc := titleCaseCyrillicText(s)
	if !IsFIOInitialsValid(tc) {
		return false
	}
	tcSurname, _, _, _, _ := splitInitialsMatch(tc)
	if dotCount == 1 && initialsFirst && addressAbbreviations[initLetters] {
		return false
	}
	return IsSurnameOrAmbiguousForm(tcSurname)
}

var (
	reLowerCyrillicWord = regexp.MustCompile(`[а-яё]{2,}(?:-[а-яё]{2,})?`)
	reLowerPatHint      = regexp.MustCompile(`(?:ович|евич|ильич|кузьмич|фомич|лукич|саввич|никитич|овн|евн|иничн|никитичн|саввичн|фоминичн|кузьминичн|лукиничн|оглы|кызы|уулу|улы|гызы)`)
	nonPatronymicLower  = map[string]bool{
		"кирпич": true, "кирпича": true, "кирпичу": true, "кирпичом": true, "кирпиче": true,
		"москвич": true, "москвича": true, "москвичу": true, "москвичом": true, "москвиче": true,
		"паралич": true, "паралича": true, "кулич": true, "кулича": true,
		"царевна": true, "царевны": true, "королевна": true, "королевны": true,
	}
	validIchnaPatStems = map[string]bool{
		"никитичн": true, "саввичн": true, "фоминичн": true,
		"кузьминичн": true, "лукиничн": true, "ильиничн": true,
	}
)

func isLowercaseCyrillicWord(w string) bool {
	if w == "" {
		return false
	}
	parts := strings.Split(w, "-")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if utf8.RuneCountInString(p) < 2 {
			return false
		}
		for _, r := range p {
			if !unicode.Is(unicode.Cyrillic, r) || !unicode.IsLower(r) {
				return false
			}
		}
	}
	return true
}

func hasLowercasePatronymicHint(text string) bool {
	if text == "" {
		return false
	}
	return reLowerPatHint.MatchString(strings.ToLower(text))
}

func isValidLowercasePatronymic(norm string) bool {
	if nonPatronymicLower[norm] {
		return false
	}
	// Guard -ичн* against short-form adjectives ("органична", "логична", "отлична"):
	// only real Russian -ична/-инична patronymic stems are accepted in lowercase.
	for _, end := range []string{"ична", "ичны", "ичне", "ичну", "ичной", "ичною"} {
		if strings.HasSuffix(norm, end) {
			if strings.HasSuffix(norm, "ин"+end) {
				return hasMinRunes(strings.TrimSuffix(norm, "ин"+end), 2)
			}
			stem := strings.TrimSuffix(norm, end) + "ичн"
			return validIchnaPatStems[stem]
		}
	}
	return true
}

func isStrictPatronymicEnd(norm string) bool {
	if !isValidLowercasePatronymic(norm) {
		return false
	}
	for _, suf := range []string{
		"овича", "евича", "овичу", "евичу", "овичем", "евичем", "овиче", "евиче", "ович", "евич",
		"овны", "евны", "овне", "евне", "овну", "евну", "овной", "евной", "овною", "евною", "овна", "евна",
		"инична", "иничны", "иничне", "иничну", "иничной", "иничною",
		"ична", "ичны", "ичне", "ичну", "ичной", "ичною",
		"оглы", "кызы", "уулу", "улы", "гызы",
	} {
		if strings.HasSuffix(norm, suf) && hasMinRunes(strings.TrimSuffix(norm, suf), 2) {
			return true
		}
	}
	return false
}

func isLowercaseSurnameCandidate(lowerWord string) bool {
	norm := normalizeYo(lowerWord)
	if fioStopWords[norm] || unknownSurnameStopWords[norm] || isPersonRoleWord(lowerWord) || isSalutationWord(lowerWord) || isLikelyVerbOrGreetingPrefix(lowerWord) {
		return false
	}
	if _, blocked := possessiveCommonNouns[norm]; blocked {
		return false
	}
	tc := titleCaseCyrillicText(lowerWord)
	return IsSurnameForm(tc)
}

// findLowercaseFIOMatches detects 2-3 word all-lowercase FIOs containing a dictionary given name
// and a patronymic (with an optional adjacent surname before or after).
func findLowercaseFIOMatches(text string) [][2]int {
	if !hasLowercasePatronymicHint(text) {
		return nil
	}
	rawLocs := reLowerCyrillicWord.FindAllStringIndex(text, -1)
	if len(rawLocs) < 2 {
		return nil
	}
	words := make([][2]int, 0, len(rawLocs))
	for _, loc := range rawLocs {
		if isBoundaryBefore(text, loc[0]) && IsBoundaryAfter(text, loc[1]) {
			words = append(words, [2]int{loc[0], loc[1]})
		}
	}
	if len(words) < 2 {
		return nil
	}

	ensureNamesLoaded()
	var out [][2]int
	lastEnd := -1
	for i := 0; i < len(words)-1; i++ {
		if words[i][0] < lastEnd {
			continue
		}
		if !isHorizontalSpace(text[words[i][1]:words[i+1][0]]) {
			continue
		}
		w1 := text[words[i][0]:words[i][1]]
		w2 := text[words[i+1][0]:words[i+1][1]]
		n1 := normalizeYo(w1)
		n2 := normalizeYo(w2)

		if fioStopWords[n1] || fioStopWords[n2] || isPersonRoleWord(w1) || isPersonRoleWord(w2) || isSalutationWord(w1) || isSalutationWord(w2) {
			continue
		}
		if !isValidLowercasePatronymic(n2) {
			continue
		}
		tc1 := titleCaseCyrillicText(w1)
		tc2 := titleCaseCyrillicText(w2)
		if !IsFirstNameForm(tc1) || !IsPatronymicForm(tc2) {
			continue
		}
		if _, amb := ambiguousFirstNameForms[n1]; amb && !isStrictPatronymicEnd(n2) {
			continue
		}

		start, end := words[i][0], words[i+1][1]
		if i > 0 && words[i-1][0] >= lastEnd && isHorizontalSpace(text[words[i-1][1]:words[i][0]]) {
			prev := text[words[i-1][0]:words[i-1][1]]
			if isLowercaseSurnameCandidate(prev) {
				start = words[i-1][0]
				out = append(out, [2]int{start, end})
				lastEnd = end
				continue
			}
		}
		if i+2 < len(words) && isHorizontalSpace(text[words[i+1][1]:words[i+2][0]]) {
			next := text[words[i+2][0]:words[i+2][1]]
			if isLowercaseSurnameCandidate(next) {
				end = words[i+2][1]
			}
		}
		out = append(out, [2]int{start, end})
		lastEnd = end
	}
	return out
}
