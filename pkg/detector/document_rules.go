package detector

import "regexp"

// OMS policy and non-passport identity document (ID_DOC) regular expressions (M8).
var (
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

	// ReIDDocBirthCert matches an unambiguous Russian/Soviet birth certificate series and number
	// such as "IV-МЮ № 123456" or "II-АБ 654321" (Latin Roman numerals and Cyrillic lookalikes І, Х, С, Л).
	ReIDDocBirthCert = regexp.MustCompile(
		`(?:^|[^\p{L}\p{N}_])([IVXLCІХСЛ]{1,6}-[А-ЯЁ]{2}(?:[ \t]*№[ \t]*|[ \t]+(?:N[ \t]*)?)\d{6})`,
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
