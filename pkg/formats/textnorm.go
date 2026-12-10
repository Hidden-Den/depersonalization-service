package formats

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"dep_service/pkg/detector"
)

// latinHomoglyphs maps Latin letters that look like Cyrillic ones. A surname typed with
// a Latin "o" ("Нoвиков") reads the same to a person but defeats Cyrillic name rules.
var latinHomoglyphs = map[rune]rune{
	'a': 'а', 'e': 'е', 'o': 'о', 'p': 'р', 'c': 'с', 'x': 'х', 'y': 'у',
	'A': 'А', 'B': 'В', 'E': 'Е', 'K': 'К', 'M': 'М', 'H': 'Н', 'O': 'О',
	'P': 'Р', 'C': 'С', 'T': 'Т', 'X': 'Х',
}

// normalizeForNames returns text with Latin homoglyphs inside Cyrillic words turned
// Cyrillic, plus the byte offset in text of every byte offset in the result (len+1
// entries).
// changed is false when there is nothing to normalize.
func normalizeForNames(text string) (norm string, origOff []int, changed bool) {
	runes := []rune(text)
	out := make([]rune, len(runes))
	copy(out, runes)
	for i := 0; i < len(runes); {
		if !unicode.IsLetter(runes[i]) {
			i++
			continue
		}
		j := i
		hasCyr := false
		for j < len(runes) && unicode.IsLetter(runes[j]) {
			if unicode.Is(unicode.Cyrillic, runes[j]) {
				hasCyr = true
			}
			j++
		}
		if hasCyr {
			for k := i; k < j; k++ {
				if c, ok := latinHomoglyphs[runes[k]]; ok {
					out[k] = c
					changed = true
				}
			}
		}
		i = j
	}
	if !changed {
		return text, nil, false
	}
	var b strings.Builder
	origOff = make([]int, 0, len(text)+8)
	pos := 0
	for i, r := range out {
		n := utf8.RuneLen(r)
		for k := 0; k < n; k++ {
			origOff = append(origOff, pos)
		}
		b.WriteRune(r)
		pos += utf8.RuneLen(runes[i])
	}
	origOff = append(origOff, pos)
	return b.String(), origOff, true
}

// isNameEntity reports the categories the normalized second pass may add.
func isNameEntity(et detector.EntityType) bool {
	switch normalizeEntityCategory(et) {
	case detector.EntityFIO, detector.EntityLastName, detector.EntityFirstName, detector.EntityPatronymic:
		return true
	}
	return false
}

// addNormalizedNameMatches runs name detection on the normalized text and adds name
// matches that the plain pass missed, mapped back to the original bytes so the token
// restores the text exactly as written.
func addNormalizedNameMatches(val string, matches []detector.TextMatch, idx *detector.PersonIndex) []detector.TextMatch {
	matches = addUnderscoreNameMatches(val, matches)
	matches = extendNamesWithPatronymic(val, matches)
	matches = addLowercaseNameMatches(val, matches)
	norm, off, changed := normalizeForNames(val)
	if !changed {
		return matches
	}
	for _, m := range detector.FindTextMatchesInContext(norm, nil, idx) {
		if !isNameEntity(m.EntityType) || m.Start < 0 || m.End > len(norm) || m.Start >= m.End {
			continue
		}
		start, end := off[m.Start], off[m.End]
		// A longer name that swallows plain-pass matches ("Нoвиков" + "Константин
		// Викторович") replaces them; a partial overlap keeps the plain-pass match.
		conflict := false
		kept := matches[:0:0]
		for _, e := range matches {
			if start < e.End && end > e.Start {
				if start <= e.Start && end >= e.End && isNameEntity(e.EntityType) {
					continue
				}
				conflict = true
			}
			kept = append(kept, e)
		}
		if conflict {
			continue
		}
		matches = append(kept, detector.TextMatch{Start: start, End: end, Value: val[start:end], EntityType: m.EntityType})
	}
	return matches
}

// reUnderscoreJoined matches words glued with underscores: "Морозов_программист",
// "Смирнова_Ольга_Игоревна", "Поле_ОГРНИП".
var reUnderscoreJoined = regexp.MustCompile(`[\p{L}\p{N}]+(?:_[\p{L}\p{N}]+)+`)

// addUnderscoreNameMatches masks a name inside underscore-joined words. Only a
// capitalized dictionary surname starts a name, optionally followed by a first name
// and a patronymic ("Морозов_Иван_Петрович"); a field label such as "Поле_Ник" is
// left alone, since the general name rules over-read short capitalized pairs.
func addUnderscoreNameMatches(val string, matches []detector.TextMatch) []detector.TextMatch {
	for _, loc := range reUnderscoreJoined.FindAllStringIndex(val, -1) {
		if strings.Contains(val[loc[0]:loc[1]], "@") {
			continue
		}
		pos := loc[0]
		segs := strings.Split(val[loc[0]:loc[1]], "_")
		starts := make([]int, len(segs))
		for i, sg := range segs {
			starts[i] = pos
			pos += len(sg) + 1
		}
		for i := 0; i < len(segs); i++ {
			if !isCapitalizedCyrillic(segs[i]) || !detector.IsDictSurnameForm(segs[i]) {
				continue
			}
			j := i + 1
			if j < len(segs) && isCapitalizedCyrillic(segs[j]) && detector.IsFirstNameForm(segs[j]) {
				j++
				if j < len(segs) && isCapitalizedCyrillic(segs[j]) && detector.IsPatronymicForm(segs[j]) {
					j++
				}
			}
			start := starts[i]
			end := starts[j-1] + len(segs[j-1])
			if !overlapsAny(matches, start, end) {
				matches = append(matches, detector.TextMatch{Start: start, End: end, Value: val[start:end], EntityType: detector.EntityFIO})
			}
			i = j - 1
		}
	}
	return matches
}

func isCapitalizedCyrillic(w string) bool {
	r, _ := utf8.DecodeRuneInString(w)
	return unicode.IsUpper(r) && unicode.Is(unicode.Cyrillic, r)
}

func overlapsAny(matches []detector.TextMatch, start, end int) bool {
	for _, e := range matches {
		if start < e.End && end > e.Start {
			return true
		}
	}
	return false
}

// reCyrWord matches one Cyrillic word, hyphenated parts included.
var reCyrWord = regexp.MustCompile(`[\p{Cyrillic}]+(?:-[\p{Cyrillic}]+)*`)

// extendNamesWithPatronymic masks "<Имя> <Отчество> [<Фамилия>]" around a capitalized
// patronymic ("Слава Олеговна Тарасова"): a patronymic marks a person's name for sure,
// so the word before it is the first name even when it is also a common word ("Слава",
// "Вера"). Name matches inside the span are merged into it.
func extendNamesWithPatronymic(val string, matches []detector.TextMatch) []detector.TextMatch {
	words := reCyrWord.FindAllStringIndex(val, -1)
	adjacent := func(a, b []int) bool {
		return strings.TrimLeft(val[a[1]:b[0]], " \t") == "" && b[0] > a[1]
	}
	for k := 1; k < len(words); k++ {
		pat, first := val[words[k][0]:words[k][1]], val[words[k-1][0]:words[k-1][1]]
		if !isCapitalizedCyrillic(pat) || !detector.IsPatronymicForm(pat) ||
			!isCapitalizedCyrillic(first) || !adjacent(words[k-1], words[k]) {
			continue
		}
		start, end := words[k-1][0], words[k][1]
		if k+1 < len(words) && adjacent(words[k], words[k+1]) {
			sur := val[words[k+1][0]:words[k+1][1]]
			if isCapitalizedCyrillic(sur) && (detector.IsDictSurnameForm(sur) || detector.IsSurnameForm(sur)) {
				end = words[k+1][1]
			}
		}
		et := detector.EntityFIO
		kept := matches[:0:0]
		conflict := false
		for _, e := range matches {
			if start < e.End && end > e.Start {
				if !isNameEntity(e.EntityType) {
					conflict = true
					break
				}
				if e.Start < start {
					start = e.Start
				}
				if e.End > end {
					end = e.End
				}
				continue
			}
			kept = append(kept, e)
		}
		if conflict {
			continue
		}
		matches = append(kept, detector.TextMatch{Start: start, End: end, Value: val[start:end], EntityType: et})
	}
	return matches
}

// addLowercaseNameMatches masks a name written in lowercase ("кандидата сергея иванова",
// "меня зовут анна смирнова"): two adjacent lowercase words, one an unambiguous first name
// and the other a dictionary surname, in either order, plus a patronymic after the first
// name. A common word that is also a name ("вера", "роман") or a surname ("орёл") does not
// start a match: lowercase gives no other sign of a name.
func addLowercaseNameMatches(val string, matches []detector.TextMatch) []detector.TextMatch {
	words := reCyrWord.FindAllStringIndex(val, -1)
	adjacent := func(a, b []int) bool {
		return b[0] > a[1] && strings.Trim(val[a[1]:b[0]], " \t") == ""
	}
	word := func(k int) string { return val[words[k][0]:words[k][1]] }
	for k := 0; k+1 < len(words); k++ {
		w1, w2 := word(k), word(k+1)
		if !isLowercaseCyrillic(w1) || !isLowercaseCyrillic(w2) || !adjacent(words[k], words[k+1]) {
			continue
		}
		c1, c2 := capitalizeWord(w1), capitalizeWord(w2)
		start, end := words[k][0], words[k+1][1]
		switch {
		case detector.IsUnambiguousFirstNameForm(c1) && detector.IsPatronymicForm(c2):
			// "анна сергеевна [смирнова]"
			if k+2 < len(words) && adjacent(words[k+1], words[k+2]) && isLowercaseCyrillic(word(k+2)) &&
				detector.IsDictSurnameForm(capitalizeWord(word(k+2))) {
				end = words[k+2][1]
			}
		case detector.IsUnambiguousFirstNameForm(c1) && detector.IsDictSurnameForm(c2):
			// "анна смирнова"
		case detector.IsDictSurnameForm(c1) && detector.IsUnambiguousFirstNameForm(c2):
			// "смирнова анна [сергеевна]"
			if k+2 < len(words) && adjacent(words[k+1], words[k+2]) && isLowercaseCyrillic(word(k+2)) &&
				detector.IsPatronymicForm(capitalizeWord(word(k+2))) {
				end = words[k+2][1]
			}
		default:
			continue
		}
		if overlapsAny(matches, start, end) {
			continue
		}
		matches = append(matches, detector.TextMatch{Start: start, End: end, Value: val[start:end], EntityType: detector.EntityFIO})
		k += len(strings.Fields(val[start:end])) - 1
	}
	return matches
}

func isLowercaseCyrillic(w string) bool {
	for _, r := range w {
		if r == '-' {
			continue
		}
		if !unicode.Is(unicode.Cyrillic, r) || !unicode.IsLower(r) {
			return false
		}
	}
	return w != ""
}

// capitalizeWord upper-cases the first letter of w and of each hyphenated part.
func capitalizeWord(w string) string {
	parts := strings.Split(w, "-")
	for i, p := range parts {
		for j, r := range p {
			parts[i] = string(unicode.ToUpper(r)) + p[j+utf8.RuneLen(r):]
			break
		}
	}
	return strings.Join(parts, "-")
}
