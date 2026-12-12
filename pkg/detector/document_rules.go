package detector

import (
	"regexp"
	"strings"
)

// reGradeOrdinalWord is an ordinal from first to thirty written out, in any case and gender:
// «восьмой», «третьего», «двадцать первом».
const reGradeOrdinalWord = `(?i:(?:двадцать|тридцать)[ \t]+)?(?i:(?:перв|втор|трет|четв[её]рт|пят|шест|седьм|восьм|девят|десят|одиннадцат|двенадцат|тринадцат|четырнадцат|пятнадцат|шестнадцат|семнадцат|восемнадцат|девятнадцат|двадцат|тридцат)(?:ьего|ьему|ьим|ьем|ья|ье|ый|ой|ий|ая|ое|ого|ому|ым|ом))`

var reCanonicalRoman = regexp.MustCompile(`^(?:C{0,3})(?:XC|XL|L?X{0,3})(?:IX|IV|V?I{0,3})$`)

// OMS policy and non-passport identity document (ID_DOC) regular expressions (M8).
var (
	// ReGradePrefixed matches a grade written after the word «грейд» (or «grade»), with
	// «должности» allowed between: «грейд 15», «грейд: G7», «грейд должности — 12+», «грейд
	// восьмой». Only the value is captured. «Грейдер» (a road grader) and a lowercase word after
	// the label («грейд от 12 до 15») do not match; a four-digit year does not fit two digits.
	ReGradePrefixed = regexp.MustCompile(
		`(?i:(?:^|[^\p{L}\p{N}_])(?:грейд(?:а|у|ом|е|ы|ов|ами|ах)?|grade)(?:\s+должност\p{L}*)?)` +
			`[ \t]*[:№\-–—]?[ \t]*((?:\p{Lu}{1,2}-?)?\d{1,2}\+?|` + reGradeOrdinalWord + `)(?:[^\p{L}\p{N}_]|$)`,
	)

	// ReGradeBeforeLabel matches a grade written before the word «грейд» in the singular:
	// «8 грейд», «8-й грейд», «восьмой грейд», «специалист 12 грейда», «на двадцать первом
	// грейде». Only the number or ordinal is captured. The plural («3 грейда» is taken as a grade
	// too; «15 грейдов», «грейды») and «грейдер» do not match.
	ReGradeBeforeLabel = regexp.MustCompile(
		`(?:^|[^\p{L}\p{N}_.,])(\d{1,2}(?i:-?(?:ый|ой|ий|й|ого|го|ому|му|ым|ом|м))?|` + reGradeOrdinalWord + `)` +
			`[ \t]+(?i:грейд(?:а|у|ом|е)?)(?:[^\p{L}\p{N}_]|$)`,
	)

	// ReOMSPrefixed matches a 16-digit unified OMS policy number in any horizontal grouping
	// only after an explicit policy cue ("полис", "полис ОМС", "ОМС", "ЕНП", "единый номер полиса").
	// OSAGO/KASKO policies are excluded because only optional "ОМС" and number markers are allowed.
	ReOMSPrefixed = regexp.MustCompile(
		`(?i)(?:^|[^\p{L}\p{N}_])(?:` +
			`единого?\s+номера?\s+полиса(?:\s+ОМС)?` +
			`|единый\s+номер\s+полиса(?:\s+ОМС)?` +
			`|полис(?:а|у|ом|е)?\s+ОМС` +
			`|полис(?:а|у|ом|е)?` +
			`|ОМС` +
			`|ЕНП` +
			`)(?:[ \t:№\-–—]+(?:(?:серия|серии|номер|номера|№|N|no\.?)[ \t:№\-–—]+)*|[ \t]*[:№]\s*)(\d(?:[ \t\-]*\d){15})`,
	)

	// ReIDDocForeignPassport matches a Russian foreign passport number (2 + 7 digits)
	// after "загранпаспорт", "заграничный паспорт", or "загран".
	ReIDDocForeignPassport = regexp.MustCompile(
		`(?i)(?:^|[^\p{L}\p{N}_])(?:` +
			`загранпаспорт(?:а|у|ом|е)?(?:\s+(?:рф|гражданина\s+рф))?` +
			`|заграничн(?:ый|ого|ому|ым|ом)\s+паспорт(?:а|у|ом|е)?(?:\s+(?:рф|гражданина\s+рф))?` +
			`|загран(?:\s+паспорт(?:а|у|ом|е)?)?` +
			`)(?:[ \t:№\-–—]+(?:(?:серия|серии|номер|номера|№|N|no\.?)[ \t:№\-–—]+)*|[ \t]*[:№]\s*)(\d{2}[ \t\-]*(?:(?:№|N|no\.?)[ \t]*)?\d{7})`,
	)

	// ReIDDocBirthCert matches a Russian/Soviet birth certificate series and number
	// such as "IV-МЮ № 123456" or "II-АБ 654321" (Latin Roman numerals and Cyrillic lookalikes І, Х, С, Л, any case);
	// series validity is enforced by IsBirthCertSeriesValid.
	ReIDDocBirthCert = regexp.MustCompile(
		`(?i)(?:^|[^\p{L}\p{N}_])([IVXLCІХСЛ]{1,6}-[А-ЯЁ]{2}(?:[ \t]*№[ \t]*|[ \t]+(?:N[ \t]*)?)\d{6})`,
	)

	// ReIDDocDriverLicense matches driver's license numbers ("NN NN NNNNNN" or "NN АБ NNNNNN")
	// after "водительское удостоверение", "ВУ", "вод. уд.", or "в/у".
	ReIDDocDriverLicense = regexp.MustCompile(
		`(?i)(?:^|[^\p{L}\p{N}_])(?:` +
			`водительск(?:ое|ого|ому|им|ом)\s+удостоверени(?:е|я|ю|ем|и)` +
			`|вод\.?\s*уд\.?` +
			`|в/у` +
			`|ву` +
			`)(?:[ \t:№\-–—]+(?:(?:серия|серии|номер|номера|№|N|no\.?)[ \t:№\-–—]+)*|[ \t]*[:№]\s*)(\d{2}[ \t]*\d{2}[ \t]*(?:(?:№|N|no\.?)[ \t]*)?\d{6}|\d{2}[ \t]*[А-ЯЁа-яёA-Za-z]{2}[ \t]*(?:(?:№|N|no\.?)[ \t]*)?\d{6})`,
	)

	// ReIDDocMilitaryID matches military ID numbers ("АБ NNNNNNN") after "военный билет".
	ReIDDocMilitaryID = regexp.MustCompile(
		`(?i)(?:^|[^\p{L}\p{N}_])военн(?:ый|ого|ому|ым|ом)\s+билет(?:а|у|ом|е)?(?:[ \t:№\-–—]+(?:(?:серия|серии|номер|номера|№|N|no\.?)[ \t:№\-–—]+)*|[ \t]*[:№]\s*)([А-ЯЁа-яёA-Za-z]{2}[ \t]*(?:(?:№|N|no\.?)[ \t]*)?\d{7})`,
	)

	// ReIDDocResidence matches residence permit numbers (9 digits, e.g. "NN NNNNNNN")
	// after "вид на жительство", "ВНЖ", or "РВП".
	ReIDDocResidence = regexp.MustCompile(
		`(?i)(?:^|[^\p{L}\p{N}_])(?:` +
			`вид(?:а|у|ом|е)?\s+на\s+жительство` +
			`|ВНЖ` +
			`|РВП` +
			`)(?:[ \t:№\-–—]+(?:(?:серия|серии|номер|номера|№|N|no\.?)[ \t:№\-–—]+)*|[ \t]*[:№]\s*)(\d{2}[ \t]*(?:(?:№|N|no\.?)[ \t]*)?\d{7}|\d{9})`,
	)
)

// IsBirthCertSeriesValid verifies that the prefix before '-' is a valid Roman numeral (with Cyrillic lookalikes І, Х, С, Л).
func IsBirthCertSeriesValid(s string) bool {
	dash := strings.IndexByte(s, '-')
	if dash <= 0 {
		return false
	}
	var b strings.Builder
	for _, r := range s[:dash] {
		switch r {
		case 'I', 'i', 'І', 'і':
			b.WriteByte('I')
		case 'V', 'v':
			b.WriteByte('V')
		case 'X', 'x', 'Х', 'х':
			b.WriteByte('X')
		case 'L', 'l', 'Л', 'л':
			b.WriteByte('L')
		case 'C', 'c', 'С', 'с':
			b.WriteByte('C')
		default:
			return false
		}
	}
	norm := b.String()
	return len(norm) > 0 && len(norm) <= 6 && reCanonicalRoman.MatchString(norm)
}
