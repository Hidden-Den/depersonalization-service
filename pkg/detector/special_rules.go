package detector

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Special category (Art. 10 152-FZ health) rules: ICD-10 codes and delimited clinical diagnoses (M8).
var (
	// ReICD10 matches an uppercase ICD-10 code (letter except U + 2 digits + optional .1-2 digits).
	// Matched in text only when a diagnosis/ICD/DS marker appears within 40 runes before it.
	ReICD10 = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])([A-TV-Z]\d{2}(?:\.\d{1,2})?)`)

	reSpecialDiagCue = regexp.MustCompile(
		`(?i)(?:^|[^\p{L}\p{N}_])(?:` +
			`(?:диагноз(?:\s+(?:основной|сопутствующий|клинический|предварительный))?|д-з)(?:[ \t]*:[ \t]*|[ \t]+[\-–][ \t]+|[ \t]*—[ \t]*)` +
			`|ds[ \t]*:[ \t]*` +
			`)`,
	)

	// ReDiagSpaceICD handles unpunctuated "диагноз J45.0 бронхиальная астма" as one contiguous span.
	reDiagSpaceICD = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(?:[Дд][Ии][Аа][Гг][Нн][Оо][Зз])[ \t]+([A-TV-Z]\d{2}(?:\.\d{1,2})?)`)

	specialFieldBreakRe = regexp.MustCompile(
		`(?i)(?:` +
			`\s+(?:телефон|тел\.?|моб\.?|e-?mail|инн|снилс|паспорт|полис|адрес|дата(?:\s+рождения)?|врач|сотрудник|работник|жалоб[аы]|лечение|назначени[яе]|рекомендаци[ия]|анамнез|мкб(?:-?10)?|код\s+мкб)` +
			`|[.;,]?\s+(?:сопутствующ(?:ий|ее)\s+диагноз|основной\s+диагноз|ds|д-з)` +
			`)\s*[:\-—]`,
	)

	specialJoinedICDRe = regexp.MustCompile(`[ \t]+(?:и|или)[ \t]+[A-TV-Z]\d{2}(?:\.\d{1,2})?`)

	specialStopMarkerRe = regexp.MustCompile(
		`(?i)(?:` +
			`,\s*(?:инн|снилс|огрн|тел\.?|e-?mail|паспорт|полис|дата|код|адрес|врач|назначен|жалоб|выписан|пациент)` +
			`|\.\s+(?:дата|срок|врач|тел\.?|телефон|e-?mail|инн|снилс|паспорт|полис|адрес|назначен|лечение|рекомендац|жалоб|пациент)` +
			`)`,
	)
)

var specialICDCueWords = map[string]bool{
	"диагноз": true, "диагноза": true, "диагнозу": true, "диагнозом": true, "диагнозе": true,
	"диагнозы": true, "диагнозов": true, "диагнозам": true, "диагнозами": true, "диагнозах": true,
	"мкб": true, "мкб10": true, "ds": true,
}

func hasICD10CueBefore(text string, start int) bool {
	win, winOffset := lastRunesBefore(text, start, 60)
	if idx := strings.LastIndexAny(win, "\n\r"); idx >= 0 {
		winOffset += idx + 1
		win = win[idx+1:]
	}
	winLower := strings.ToLower(win)
	// Match hyphenated "д-з" with non-letter boundaries inside the 40-rune window.
	for searchFrom := 0; ; {
		rel := strings.Index(winLower[searchFrom:], "д-з")
		if rel < 0 {
			break
		}
		abs := searchFrom + rel
		beforeOK := abs == 0
		if !beforeOK {
			rPrev, _ := utf8.DecodeLastRuneInString(winLower[:abs])
			beforeOK = !unicode.IsLetter(rPrev) && !unicode.IsDigit(rPrev)
		}
		afterIdx := abs + len("д-з")
		afterOK := afterIdx == len(winLower)
		if !afterOK {
			rNext, _ := utf8.DecodeRuneInString(winLower[afterIdx:])
			afterOK = !unicode.IsLetter(rNext) && !unicode.IsDigit(rNext)
		}
		if beforeOK && afterOK && utf8.RuneCountInString(text[winOffset+abs:start]) <= 40 {
			return true
		}
		searchFrom = afterIdx
	}

	i := 0
	for i < len(win) {
		r, size := utf8.DecodeRuneInString(win[i:])
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			i += size
			continue
		}
		wStart := i
		wEnd := i
		for wEnd < len(win) {
			wr, ws := utf8.DecodeRuneInString(win[wEnd:])
			if !unicode.IsLetter(wr) && !unicode.IsDigit(wr) {
				break
			}
			wEnd += ws
		}
		w := strings.ToLower(win[wStart:wEnd])
		if specialICDCueWords[w] {
			// Reject hyphenated non-marker compounds like "диагноз-исключение" while keeping "МКБ-10".
			isHyphenCompound := false
			if wEnd < len(win) && win[wEnd] == '-' {
				rAfterDash, _ := utf8.DecodeRuneInString(win[wEnd+1:])
				isHyphenCompound = unicode.IsLetter(rAfterDash)
			}
			if !isHyphenCompound && utf8.RuneCountInString(text[winOffset+wStart:start]) <= 40 {
				return true
			}
		}
		i = wEnd
	}
	return false
}

func trimSpecialDiagnosis(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\n\r;"); idx != -1 {
		s = strings.TrimSpace(s[:idx])
	}

	for {
		loc := specialStopMarkerRe.FindStringIndex(s)
		if loc == nil {
			break
		}
		s = strings.TrimSpace(s[:loc[0]])
	}

	if loc := specialFieldBreakRe.FindStringIndex(s); loc != nil {
		s = strings.TrimSpace(s[:loc[0]])
	}

	// Unbalanced closing bracket closes parenthetical diagnosis snippets cleanly while keeping "(J45.0)" intact.
	if idx := strings.IndexByte(s, ')'); idx != -1 && !strings.Contains(s[:idx], "(") {
		s = strings.TrimSpace(s[:idx])
	}

	if loc := sentenceBreakRe.FindStringIndex(s); loc != nil {
		s = strings.TrimSpace(s[:loc[0]])
	}

	return strings.TrimRight(s, " .,-—–:;\t")
}

// sliceMaxDiagnosisRunes cuts text[start:] at most maxRunes runes, backing off to a word boundary if needed.
func sliceMaxDiagnosisRunes(text string, start, maxRunes int) string {
	pos := start
	runes := 0
	for pos < len(text) && runes < maxRunes {
		r, size := utf8.DecodeRuneInString(text[pos:])
		if r == '\n' || r == '\r' || r == ';' {
			break
		}
		pos += size
		runes++
	}
	if runes == maxRunes && pos < len(text) {
		rNext, _ := utf8.DecodeRuneInString(text[pos:])
		if unicode.IsLetter(rNext) || unicode.IsDigit(rNext) {
			// Back off to whitespace or punctuation so IsBoundaryAfter holds cleanly.
			cut := pos
			for cut > start {
				r, size := utf8.DecodeLastRuneInString(text[start:cut])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
					break
				}
				cut -= size
			}
			if cut > start {
				pos = cut
			}
		}
	}
	return text[start:pos]
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func findICD10Indexes(text string) [][2]int {
	raw := ReICD10.FindAllStringSubmatchIndex(text, -1)
	spans := make([][2]int, 0, len(raw))
	for _, loc := range raw {
		start, end := loc[2], loc[3]
		if end < len(text) && text[end] == '.' && end+1 < len(text) && isASCIIDigit(text[end+1]) {
			continue
		}
		if hasICD10CueBefore(text, start) {
			spans = append(spans, [2]int{start, end})
		}
	}
	return spans
}

func findDiagnosisIndexes(text string) [][2]int {
	var spans [][2]int

	for _, loc := range reSpecialDiagCue.FindAllStringIndex(text, -1) {
		valStart := loc[1]
		if valStart >= len(text) {
			continue
		}
		raw := sliceMaxDiagnosisRunes(text, valStart, 120)
		trimmed := trimSpecialDiagnosis(raw)
		if utf8.RuneCountInString(trimmed) < 2 || !hasLetter(trimmed) {
			continue
		}
		lead := strings.Index(raw, trimmed)
		if lead < 0 {
			continue
		}
		s := valStart + lead
		e := s + len(trimmed)
		spans = append(spans, [2]int{s, e})
	}

	for _, loc := range reDiagSpaceICD.FindAllStringSubmatchIndex(text, -1) {
		codeStart, codeEnd := loc[2], loc[3]
		if codeEnd < len(text) && text[codeEnd] == '.' && codeEnd+1 < len(text) && isASCIIDigit(text[codeEnd+1]) {
			continue
		}
		raw := sliceMaxDiagnosisRunes(text, codeStart, 120)
		if jLoc := specialJoinedICDRe.FindStringIndex(raw); jLoc != nil {
			raw = raw[:jLoc[0]]
		}
		trimmed := trimSpecialDiagnosis(raw)
		if len(trimmed) >= codeEnd-codeStart && hasLetter(trimmed) {
			lead := strings.Index(raw, trimmed)
			if lead >= 0 {
				s := codeStart + lead
				e := s + len(trimmed)
				spans = append(spans, [2]int{s, e})
			}
		}
	}

	return spans
}
