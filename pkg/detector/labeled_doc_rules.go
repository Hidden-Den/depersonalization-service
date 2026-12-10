package detector

import (
	"regexp"
	"strconv"
	"strings"
)

// Labeled document numbers (M18). A number written next to the name of a document
// ("СНИЛС 123-456-789 01", "полис ОМС 1111 2222 3333 4444", "военник: серия ВГ, номер 0055667")
// is that document's number even when its check digits fail: a typo must not leak it.
//
// The label decides the type. The number in one piece is looked for after the label,
// within its sentence and the next one. Series and number written apart are looked for
// from the start of the label's sentence on ("серию 43 21, а номер паспорта 987654"). A label of another number (ИНН, заказ, телефон, …) or of another document
// ends the search: the number after it is that label's own.

// labeledDocWindow is how far after a label, in bytes, its number is looked for.
const labeledDocWindow = 160

// labeledDocLookBack is how far before a label, in bytes, series and number are looked for.
const labeledDocLookBack = 80

type labeledDoc struct {
	entity EntityType
	label  *regexp.Regexp
	// whole matches the full number written in one piece (series and number together).
	whole *regexp.Regexp
	// series and number match the parts written apart ("серия 11-22, номер 333444").
	series, number *regexp.Regexp
	// reject drops a label whose window starts with it ("полис ОСАГО").
	reject *regexp.Regexp
}

const (
	// reNumSep is a separator inside a number: spaces and at most two punctuation marks.
	reNumSep  = `[ \t]*[^\p{L}\p{N}\s]{0,2}[ \t]*`
	reNumLead = `(?:^|[^\p{L}\p{N}_])`
	reNumTail = `(?:[^\p{L}\p{N}_]|$)`
	// reWordSep is the gap between a word ("серия", "номер") and its value.
	reWordSep = `[ \t:№\-–—]*`
	// reNumberWord is "номер" or "№", optionally with the document named after it
	// ("номер паспорта 987654").
	reNumberWord = `(?i:номер\p{L}*|№)` + reDocNoun + reWordSep
	reSeriesWord = `(?i:сери[яиюей]\p{L}*)` + reDocNoun + reWordSep
	// reDocNoun is the document optionally named after "номер"/"серия" ("серия прав").
	reDocNoun = `(?i:\s+(?:паспорт|документ|билет|свидетельств|полис|удостоверени|прав)\p{L}*)?`
)

// groups returns a regexp of digit groups of the given sizes joined by reNumSep.
func groups(sizes ...int) string {
	parts := make([]string, len(sizes))
	for i, n := range sizes {
		parts[i] = `\d{` + strconv.Itoa(n) + `}`
	}
	return strings.Join(parts, reNumSep)
}

var labeledDocs = []labeledDoc{
	{
		entity: EntitySNILS,
		label:  regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:сн[иы]лс\p{L}*|страхов\p{L}*\s+(?:номер|сч[её]т)\p{L}*(?:\s+индивидуальн\p{L}*)?(?:\s+лицев\p{L}*\s+сч[её]т\p{L}*)?)`),
		whole:  regexp.MustCompile(reNumLead + `(\d{3}` + reNumSep + `\d{3}` + reNumSep + `\d{3}` + reNumSep + `\d{2})` + reNumTail),
	},
	{
		entity: EntityOMS,
		label:  regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:полис\p{L}*(?:\s+омс)?|омс|енп|единый\s+номер\s+полиса)(?:[^\p{L}]|$)`),
		whole:  regexp.MustCompile(reNumLead + `(` + groups(4, 4, 4, 4) + `)` + reNumTail),
		reject: regexp.MustCompile(`(?i)^[ \t:№-]*(?:осаго|каско|страховани\p{L}*\s+(?:имущества|авто|жилья)|ипотечн\p{L}*|взр|путешеств\p{L}*)`),
	},
	{
		entity: EntityCard,
		label:  regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:карт(?:а|ы|у|е|ой|очк\p{L}*)?|card)(?:[^\p{L}]|$)`),
		whole:  regexp.MustCompile(reNumLead + `(` + groups(4, 4, 4, 4) + `)` + reNumTail),
	},
	{
		entity: EntityPassport,
		label:  regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:паспорт\p{L}*|документ\p{L}*,?\s+удостоверяющ\p{L}*\s+личность|удостоверени\p{L}*\s+личности)`),
		whole:  regexp.MustCompile(reNumLead + `(\d{2}` + reNumSep + `\d{2}(?:[ \t,]*` + reNumberWord + `|` + reNumSep + `)\d{6})` + reNumTail),
		series: regexp.MustCompile(reSeriesWord + `(\d{2}` + reNumSep + `\d{2})` + reNumTail),
		number: regexp.MustCompile(reNumberWord + `(\d{6})` + reNumTail),
	},
	{
		entity: EntityIDDoc, // military ID: two letters and seven digits
		label:  regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:в[ао]енн\p{L}*\s+б[еи]л[еи]т\p{L}*|военник\p{L}*|воинск\p{L}*\s+уч[её]т\p{L}*|в\s*/\s*б)(?:[^\p{L}]|$)`),
		whole:  regexp.MustCompile(reNumLead + `(\p{Lu}{2}[ \t,]*(?:` + reNumberWord + `)?\d{7})` + reNumTail),
		series: regexp.MustCompile(reSeriesWord + `(\p{Lu}{2})(?:[^\p{L}\p{N}_]|$)`),
		number: regexp.MustCompile(reNumberWord + `(\d{7})` + reNumTail),
	},
	{
		entity: EntityIDDoc, // birth certificate: Roman numeral, two letters, six digits
		label:  regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:свид(?:ет)?ельств\p{L}*(?:\s+о\s+рождении)?|о\s+рождении)`),
		whole:  regexp.MustCompile(`(?i)` + reNumLead + `([IVXLCІХСЛ]{1,6}[ \t]*[-–—,]?[ \t]*[А-ЯЁ]{2}[ \t,]*(?:` + reNumberWord + `)?\d{6})` + reNumTail),
		series: regexp.MustCompile(reSeriesWord + `(?i:([IVXLCІХСЛ]{1,6}[ \t]*[-–—,]?[ \t]*[А-ЯЁ]{2}))(?:[^\p{L}\p{N}_]|$)`),
		number: regexp.MustCompile(reNumberWord + `(\d{6})` + reNumTail),
		reject: regexp.MustCompile(`(?i)^[ \t:№-]*(?:на\s+товарн|о\s+(?:государственн\p{L}*\s+)?регистрац|о\s+прав|о\s+собственност|о\s+постановк|о\s+внесени|об?\s+аккредитац|об?\s+оконч|о\s+квалификац)`),
	},
	{
		entity: EntityIDDoc, // driver's license: "77 АВ 123456", "77АВ123456", "99 99 123456"
		label:  regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:водительск\p{L}*(?:\s+удостоверени\p{L}*)?|вод\.?\s*уд\.?|в\s*/\s*у|ву|права)(?:[^\p{L}]|$)`),
		whole:  regexp.MustCompile(reNumLead + `(\d{2}` + reNumSep + `(?:\p{Lu}{2}|\d{2})(?:[ \t,]*` + reNumberWord + `|` + reNumSep + `)\d{6})` + reNumTail),
		series: regexp.MustCompile(reSeriesWord + `(\d{2}` + reNumSep + `(?:\d{2}|\p{Lu}{2}))(?:[^\p{L}\p{N}_]|$)`),
		number: regexp.MustCompile(reNumberWord + `(\d{3}` + reNumSep + `\d{3})` + reNumTail),
	},
}

// reSentenceEnd is the end of a sentence: a full stop, question or exclamation mark
// followed by a capital letter, or a line break.
var reSentenceEnd = regexp.MustCompile(`[.!?]\s+\p{Lu}|\n`)

// reOtherNumberLabels names numbers that are never a document's own: a number after them
// belongs to them ("паспорт: нет, ИНН 7707083893").
var reOtherNumberLabels = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:инн|огрн\p{L}*|кпп|бик|тел\p{L}*|моб\p{L}*|р\s*/\s*с|заказ\p{L}*|договор\p{L}*|заявк\p{L}*|заявлени\p{L}*|обращени\p{L}*|счет[аеу]?|сч[её]т(?:а|е|у|ом)?|квитанци\p{L}*|чек\p{L}*|накладн\p{L}*|артикул\p{L}*|трек\p{L}*)(?:[^\p{L}]|$)`)

// findLabeledDocIndexes returns the spans of document numbers written next to a label of
// the given entity type, in one piece or as series and number apart.
func findLabeledDocIndexes(text string, entity EntityType) [][2]int {
	var out [][2]int
	seen := map[[2]int]bool{}
	add := func(base int, m []int) {
		k := [2]int{base + m[2], base + m[3]}
		if inNumberRun(text, k[0], k[1]) {
			return
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, d := range labeledDocs {
		if d.entity != entity {
			continue
		}
		for _, loc := range d.label.FindAllStringIndex(text, -1) {
			post, postFrom := afterLabel(text, loc[1], d)
			if d.reject != nil && d.reject.MatchString(post) {
				continue
			}
			if m := d.whole.FindStringSubmatchIndex(post); m != nil {
				add(postFrom, m)
				continue
			}
			// Series and number apart: before, around and after the label
			// ("серию 43 21, а номер паспорта 987654").
			preFrom := beforeLabel(text, loc[0], d)
			around := text[preFrom : postFrom+len(post)]
			for _, part := range []*regexp.Regexp{d.series, d.number} {
				if part == nil {
					continue
				}
				if m := part.FindStringSubmatchIndex(around); m != nil {
					add(preFrom, m)
				}
			}
		}
	}
	return out
}

// afterLabel returns the text after a label: up to labeledDocWindow bytes, the label's
// sentence and the next one, ending where another number's or document's label starts.
func afterLabel(text string, from int, own labeledDoc) (string, int) {
	to := runeBoundary(text, from+labeledDocWindow)
	win := text[from:to]
	if ends := reSentenceEnd.FindAllStringIndex(win, 2); len(ends) == 2 {
		win = win[:ends[1][0]+1]
	}
	if cut := firstOtherLabel(win, own); cut >= 0 {
		win = win[:cut]
	}
	return win, from
}

// beforeLabel returns where the text before a label starts: the start of the label's
// sentence, at most labeledDocLookBack bytes back, after the last label of another number
// or document.
func beforeLabel(text string, to int, own labeledDoc) int {
	from := to - labeledDocLookBack
	if from < 0 {
		from = 0
	}
	for from > 0 && from < len(text) && !isRuneStart(text[from]) {
		from--
	}
	win := text[from:to]
	if ends := reSentenceEnd.FindAllStringIndex(win, -1); len(ends) > 0 {
		cut := ends[len(ends)-1][1] - 1 // keep the capital letter that starts the sentence
		for cut > 0 && !isRuneStart(win[cut]) {
			cut--
		}
		from += cut
		win = win[cut:]
	}
	return from + lastOtherLabelEnd(win, own)
}

func runeBoundary(text string, i int) int {
	if i >= len(text) {
		return len(text)
	}
	for i < len(text) && !isRuneStart(text[i]) {
		i++
	}
	return i
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// otherLabels returns the labels that end a document's window.
func otherLabels(own labeledDoc) []*regexp.Regexp {
	res := []*regexp.Regexp{reOtherNumberLabels}
	for _, o := range labeledDocs {
		if o.label != own.label {
			res = append(res, o.label)
		}
	}
	return res
}

// firstOtherLabel returns where the first label of another number or document starts in
// win, or -1. A label that is also the document's own ("номер паспорта") does not count.
func firstOtherLabel(win string, own labeledDoc) int {
	first := -1
	for _, re := range otherLabels(own) {
		for _, m := range re.FindAllStringIndex(win, -1) {
			if own.label.MatchString(win[m[0]:m[1]]) {
				continue
			}
			if first < 0 || m[0] < first {
				first = m[0]
			}
			break
		}
	}
	return first
}

// lastOtherLabelEnd returns where the last label of another number or document ends in
// win, or 0.
func lastOtherLabelEnd(win string, own labeledDoc) int {
	last := 0
	for _, re := range otherLabels(own) {
		for _, m := range re.FindAllStringIndex(win, -1) {
			if own.label.MatchString(win[m[0]:m[1]]) {
				continue
			}
			if m[1] > last {
				last = m[1]
			}
		}
	}
	return last
}

var (
	reDigitBefore = regexp.MustCompile(`\d[ \t]*[^\p{L}\p{N}\s]?[ \t]*$`)
	reDigitAfter  = regexp.MustCompile(`^[ \t]*[^\p{L}\p{N}\s]?[ \t]*\d`)
)

// inNumberRun reports a span with more numbers right before and right after it: a piece of
// a longer run of numbers ("75 117 98 …"), not a document number.
func inNumberRun(text string, start, end int) bool {
	from := start - 8
	if from < 0 {
		from = 0
	}
	for from > 0 && !isRuneStart(text[from]) {
		from--
	}
	return reDigitBefore.MatchString(text[from:start]) && reDigitAfter.MatchString(text[end:runeBoundary(text, end+8)])
}
