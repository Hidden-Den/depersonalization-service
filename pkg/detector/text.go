package detector

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// TextMatch represents an identified sensitive personal data entity in unstructured text.
type TextMatch struct {
	Start      int        // 0-based byte offset in string
	End        int        // 0-based byte offset in string
	Value      string     // Matched and trimmed string value
	EntityType EntityType // Entity category
}

// Canonical regular expressions for Russian PII in unstructured text.
var (
	ReSNILSFormatted = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{3}[-\s]\d{3}[-\s]\d{3}[-\s]\d{2})`)
	ReSNILS11Digits  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{11})`)
	ReSNILSPrefixed  = regexp.MustCompile(`(?i)(?:СНИЛС|SNILS)[:\s№]*(\d{3}[-\s]\d{3}[-\s]\d{3}[-\s]\d{2}|\d{11})`)

	RePassport4_6      = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{4}[\s\-]+(?:№|N|no\.)?\s*\d{6})`)
	RePassport2_2_6    = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{2}\s+\d{2}\s*(?:№|N|no\.)?\s*\d{6})`)
	RePassportPrefixed = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:паспорт(?:а| гражданина рф)?(?:\s*(?:серия|номер|№|N|серии|номеру|серия\s+и\s+номер))*|серия\s+и\s+номер\s+паспорта)[:\s]*([0-9\s№Nno\.\-]{9,24})`)
	// "серия 4014 номер 382910": the word between series and number breaks the digit-only rules.
	RePassportSeriesNumber = regexp.MustCompile(`(?i)(?:серия|серии)[:\s]*(\d{2}\s?\d{2}[\s,]*(?:номер|номера|№|N)[:\s№]*\d{6})`)
	RePassportDeptCode     = regexp.MustCompile(`(?i)(?:код\s+подразделения|код\s+подр\.?|код\s+подр)[:\s№]*(\d{3}[\s\-]\d{3})`)

	ReINN12       = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{12})`)
	ReINNPrefixed = regexp.MustCompile(`(?i)(?:ИНН|INN)[:\s№]*\b(\d{10,12})\b`)
	ReINN10       = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{10})`)

	// Without "+" the separators stay narrow: pdf_redact_glyphs.go (detectGlyphTerms)
	// inspects PDF text tokens, where drawing operands like "8 595.276 842.0 re" can appear.
	RePhone         = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])((?:\+[ \t]*7[ \t\-.]*\(?(?:[ \t]*\d{3}[ \t]*)\)?(?:[ \t\-.]*\d){7}|[78][ \t\-\(]*\d{3}[ \t\-\)]*(?:\d{3}[ \t\-]*\d{2}[ \t\-]*\d{2}|\d{7})|[78]\.\d{3}\.\d{3}\.\d{2}\.\d{2})` + phoneExtPattern + `?)`)
	RePhonePrefixed = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])` + phoneLabelPattern + `[: \t]*((?:(?:\+\d{1,3}|8)[ \t\-]*)?\(?\d{3,5}\)?(?:[ \t\-]*\d){6,11}` + phoneExtPattern + `?)`)

	ReCard16            = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])((?:\d{4}[\s\-]?){4})`)
	ReCardGrouped       = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{4}(?:[ \-]\d{4}){3})`)
	ReBankAccount       = regexp.MustCompile(`(?i)(?:р/с|р/сч|расчетный\s+счет|расчётный\s+счёт|номер\s+счета|лицевой\s+счет|л/с|к/с|к/сч|корр(?:еспондентский)?\.?\s+счет|счет|счёт)[:\s№]*([0-9]{20})`)
	ReAccountStandalone = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])((?:40[5-8]|30[1-2]|42[3-6])\d{17})`)

	ReEmail = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(` + emailLocalClass + `@(?:` + emailDomainLabel + `\.)+` + emailTLDPattern + `)`)

	ReFIOPatronymic = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])([А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?\s+[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?\s+[А-ЯЁ][а-яё]+(?:овича|евича|ича|овны|евны|ичны|овичу|евичу|ичу|овне|евне|ичне|овичем|евичем|ичем|овной|евной|ичной|овиче|евиче|иче|ович|евич|ич|овна|евна|ична|овну|евну|ичну|овною|евною|ичною|оглы|кызы|уулу|улы|гызы|инична))`)
	ReFIOInitials1  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])([А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?(?:\s+[А-ЯЁ]\.\s*[А-ЯЁ]\.|\s+[А-ЯЁ]\.))`)
	ReFIOInitials2  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])((?:[А-ЯЁ]\.\s*[А-ЯЁ]\.|[А-ЯЁ]\.)\s*[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?)`)

	ReDateDMY       = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_\.])(\d{1,2}\.\d{1,2}\.\d{4})`)
	ReDateYMD       = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{4}-\d{2}-\d{2})`)
	ReDateSlash     = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{2}/\d{2}/\d{4})`)
	ReDateMonthName = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(\d{1,2}\s+(?:января|февраля|марта|апреля|мая|июня|июля|августа|сентября|октября|ноября|декабря)\s+\d{4})`)

	ReAddressPrefixed = regexp.MustCompile(`(?i:(?:зарегистрирован(?:ный|ная|о|ы)?(?:\s+по\s+месту\s+(?:жительства|пребывания|регистрации))?(?:\s+по\s+адресу)?|проживающ(?:ий|ая|ее|ие)?(?:\s+по\s+адресу)?|по\s+месту\s+(?:жительства|пребывания|регистрации)(?:\s+по\s+адресу)?|адрес\s+(?:регистрации|проживания|прописки|местонахождения|объекта|помещения|рег\.?|прож\.?)|фактический\s+адрес|юридический\s+адрес|место\s+(?:жительства|нахождения|регистрации)|по\s+адресу|адрес(?:\s+[^\s:;\n.,]{2,24}){1,3}\s*:|адрес)[:\s]+)([^\n\r\t;]{12,180})`)
)

// NonPIINumberExclusionWords lists non-PII document/item labels that suppress
// cue-less passport and 10-digit INN rules when appearing within 40 chars before a number.
var NonPIINumberExclusionWords = []string{
	"заказ", "артикул", "накладная", "ТТН", "счёт", "счет-фактура",
	"инв.", "инвентарный", "договор №", "заявка", "тикет", "партия",
	"лот", "штрихкод", "серийный номер", "S/N", "ОКПО", "КПП", "БИК",
}

// reNonPIINumberExclusion matches normalized (lowercase, ё -> е) exclusion labels
// at word boundaries so "заказ" does not reject "заказчик".
var reNonPIINumberExclusion = regexp.MustCompile(
	`(?:^|[^\p{L}\p{N}_])(` +
		`инв\.` +
		`|договор(?:а|у|ом|е)?[ \t]*№` +
		`|(?:` +
		`заказ(?:а|у|ом|е|ы|ов|ам|ами|ах)?` +
		`|артикул(?:а|у|ом|е|ы|ов|ам|ами|ах)?` +
		`|накладн(?:ая|ой|ую|ые|ых|ым|ыми)` +
		`|ттн` +
		`|счет-фактур(?:а|ы|е|у|ой|ою)?` +
		`|счет(?:а|у|ом|е|ы|ов|ам|ами|ах)?` +
		`|инв[ \t]+№` +
		`|инвентарн(?:ый|ого|ому|ым|ом|ая|ой|ую|ое|ые|ых|ыми)` +
		`|заявк(?:а|и|е|у|ой|ою|ам|ами|ах)` +
		`|тикет(?:а|у|ом|е|ы|ов|ам|ами|ах)?` +
		`|парти(?:я|и|ю|ей|ею|й|ям|ями|ях)` +
		`|лот(?:а|у|ом|е|ы|ов|ам|ами|ах)?` +
		`|штрих-?код(?:а|у|ом|е|ы|ов|ам|ами|ах)?` +
		`|серийн(?:ый|ого|ому|ым|ом|ые|ых|ыми)[ \t]+номер(?:а|у|ом|е|ы|ов)?` +
		`|s/n` +
		`|окпо` +
		`|кпп` +
		`|бик` +
		`)(?:$|[^\p{L}\p{N}_])` +
		`)`,
)

// IsBoundaryAfter checks whether the character immediately following end is a non-word boundary.
func IsBoundaryAfter(text string, end int) bool {
	if end >= len(text) {
		return true
	}
	rNext, _ := utf8.DecodeRuneInString(text[end:])
	return !unicode.IsLetter(rNext) && !unicode.IsDigit(rNext) && rNext != '_'
}

// TrimAddress strips common non-address suffixes and punctuation from an extracted address candidate.
func TrimAddress(s string) string {
	s = strings.TrimSpace(s)
	stopMarkers := []string{
		", ИНН", ", инн", ", ОГРН", ", огрн", ", СНИЛС", ", снилс",
		", тел", ", Тел", ", email", ", Email", ", E-mail", ", e-mail",
		", паспорт", ", Паспорт", ", дата", ", Дата", ", код", ", Код",
		", именуем", ", Именуем", ", р/с", ", Р/с", ", счет", ", Счет",
		", проживающ", ", Проживающ", ", зарегистрирован", ", Зарегистрирован",
		", адрес", ", Адрес", ", место", ", Место",
		". Дата", ". дата", ". Срок", ". срок", ". Оплата", ". оплата",
		". Начало", ". начало", ". Должность", ". должность",
		". Телефон", ". телефон", ". Тел", ". тел", ". Email", ". email",
		". ИНН", ". инн", ". СНИЛС", ". снилс", ". Паспорт", ". паспорт",
		". Режим", ". режим", ". Работник", ". работник",
		". Работодатель", ". работодатель", ". Условия", ". условия",
		"; ИНН", "; СНИЛС", "; Тел", "; Email", "; Паспорт",
	}
	for _, marker := range stopMarkers {
		if idx := strings.Index(s, marker); idx != -1 {
			s = strings.TrimSpace(s[:idx])
		}
	}

	if loc := addressFieldBreakRe.FindStringIndex(s); loc != nil {
		s = strings.TrimSpace(s[:loc[0]])
	}

	s = cutAtNonAddressPart(s)

	// "(адрес: 197374, г. ..., оф. 302) на обработку": the closing bracket ends the address.
	if idx := strings.IndexByte(s, ')'); idx != -1 && !strings.Contains(s[:idx], "(") {
		s = strings.TrimSpace(s[:idx])
	}

	for _, loc := range sentenceBreakRe.FindAllStringSubmatchIndex(s, -1) {
		word := s[loc[2]:loc[3]]
		wordUpper := strings.ToUpper(word)
		if nonFIOKeywords[wordUpper] || strings.HasPrefix(wordUpper, "УЛ") || strings.HasPrefix(wordUpper, "ПРОСП") {
			continue
		}
		// "г. Зеленоград", "ул. Тверская": the dot ends an abbreviation, not a sentence.
		if addressAbbreviations[strings.ToUpper(lastWordBefore(s, loc[0]))] {
			continue
		}
		s = strings.TrimSpace(s[:loc[0]])
		break
	}

	return strings.TrimRight(s, " ,.-—\t")
}

// findAddressIndexes is FindAllStringSubmatchIndex for address rules, whose raw
// match (up to 180 characters) is later cut by TrimAddress: the next search
// starts where the trimmed address ends, so a second address inside the first
// raw match is still found.
func findAddressIndexes(re *regexp.Regexp, text string) [][]int {
	var res [][]int
	pos := 0
	for pos < len(text) {
		loc := re.FindStringSubmatchIndex(text[pos:])
		if loc == nil {
			break
		}
		for k := range loc {
			if loc[k] >= 0 {
				loc[k] += pos
			}
		}
		res = append(res, loc)

		next := loc[1]
		if len(loc) >= 4 && loc[2] >= 0 {
			val := text[loc[2]:loc[3]]
			trimmed := TrimAddress(val)
			if idx := strings.Index(val, trimmed); idx >= 0 && trimmed != "" {
				next = loc[2] + idx + len(trimmed)
			}
		}
		if next <= pos {
			next = loc[1]
		}
		if next <= pos {
			break
		}
		pos = next
	}
	return res
}

// addressPartPrefixes are lowercase words that may open a comma-separated address part.
var addressPartPrefixes = []string{
	"г.", "г", "гор.", "город", "ул.", "ул", "улица", "д.", "д", "дом", "кв.", "кв", "квартира",
	"корп.", "корп", "корпус", "к.", "стр.", "стр", "строение", "лит.", "лит", "литер", "оф.", "оф", "офис",
	"пом.", "пом", "помещение", "обл.", "обл", "область", "р-н", "район", "пос.", "пос", "посёлок", "поселок",
	"п.", "пгт", "рп", "с.", "село", "дер.", "дер", "деревня", "х.", "ст-ца", "снт",
	"мкр.", "мкр", "микрорайон", "пр-т", "пр-кт", "проспект", "пр-д", "пр.", "пр",
	"пер.", "пер", "переулок", "ш.", "ш", "шоссе", "наб.", "наб", "набережная",
	"б-р", "бульвар", "пл.", "пл", "площадь", "тупик", "туп.", "туп", "аллея", "линия",
	"кв-л", "квартал", "проезд", "край", "респ.", "респ", "республика",
	"эт.", "эт", "этаж", "каб.", "кабинет", "вл.", "вл", "владение", "ком.", "комн.", "комната",
}

// cutAtNonAddressPart drops everything from the first comma-separated part that
// starts with an ordinary lowercase word: "…, кв. 48, даю согласие …".
// Parts that start with a digit, a capital letter or an address word are kept.
func cutAtNonAddressPart(s string) string {
	parts := strings.Split(s, ",")
	for i := 1; i < len(parts); i++ {
		p := strings.TrimSpace(parts[i])
		if p == "" {
			continue
		}
		r, _ := utf8.DecodeRuneInString(p)
		if !unicode.IsLower(r) {
			continue
		}
		lower := strings.ToLower(p)
		isAddressWord := false
		for _, kw := range addressPartPrefixes {
			if strings.HasPrefix(lower, kw) {
				rest := lower[len(kw):]
				next, _ := utf8.DecodeRuneInString(rest)
				if strings.HasSuffix(kw, ".") || rest == "" || !unicode.IsLetter(next) {
					isAddressWord = true
					break
				}
			}
		}
		if !isAddressWord {
			return strings.TrimSpace(strings.Join(parts[:i], ","))
		}
	}
	return s
}

var (
	sentenceBreakRe     = regexp.MustCompile(`\.\s+([А-ЯЁ][а-яё]+)`)
	addressFieldBreakRe = regexp.MustCompile(`(?i)\s+(?:(?:контактн(?:ый|ые)\s+)?(?:номер(?:\s+телефона)?|данные)|(?:контактный|мобильный|моб\.?|рабочий|раб\.?|домашний|дом\.?)\s+телефон|телефон(?:\s+для\s+связи)?|тел\.?|моб\.?|e-?mail|эл\.?\s*почта|электронная\s+почта|почта|инн|снилс|паспорт|банковская\s+карта|карта\s+мир|расчетный\s+счет|р/с|счет|дата\s+рождения|дата|подпис[ьи]|сотрудник|работник|работодатель)\s*:`)
)

// lastWordBefore returns the letters immediately preceding byte offset end.
func lastWordBefore(s string, end int) string {
	start := end
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(s[:start])
		if !unicode.IsLetter(r) && r != '-' {
			break
		}
		start -= size
	}
	return s[start:end]
}

var addressAbbreviations = map[string]bool{
	"Г": true, "С": true, "Д": true, "П": true, "Р": true, "В": true, "Т": true, "Н": true,
	"Б": true, "М": true, "Х": true, "О": true, "УЛ": true, "КВ": true, "СТ": true, "ИМ": true, "ОБЛ": true,
	"ПЕР": true, "ПР": true, "ПЛ": true, "НАБ": true, "Ш": true, "СТР": true, "ЭТ": true,
	"ОФ": true, "РЕСП": true, "ПГТ": true, "РП": true, "СНТ": true, "ТУП": true, "ПОС": true,
	"ДЕР": true, "КОРП": true, "ЛИТ": true, "ПОМ": true, "МКР": true, "ВЛ": true,
	"РИС": true, "ТАБЛ": true, "СМ": true, "СР": true, "РУБ": true, "КОП": true,
	"ТЫС": true, "МЛН": true, "МЛРД": true, "ТЕЛ": true, "ФАКС": true, "ЭКЗ": true, "ПРИЛ": true,
}

var nonFIOKeywords = map[string]bool{
	"МОСКВА": true, "САНКТ-ПЕТЕРБУРГ": true, "ПЕТЕРБУРГ": true, "ПИТЕР": true, "НОВОСИБИРСК": true,
	"ЕКАТЕРИНБУРГ": true, "КАЗАНЬ": true, "НИЖНИЙ НОВГОРОД": true, "ЧЕЛЯБИНСК": true, "САМАРА": true,
	"ОМСК": true, "РОСТОВ-НА-ДОНУ": true, "РОСТОВ": true, "УФА": true, "КРАСНОЯРСК": true,
	"ВОРОНЕЖ": true, "ПЕРМЬ": true, "ВОЛГОГРАД": true, "КРАСНОДАР": true, "САРАТОВ": true,
	"ТЮМЕНЬ": true, "ТОЛЬЯТТИ": true, "ИЖЕВСК": true, "БАРНАУЛ": true, "УЛЬЯНОВСК": true,
	"ИРКУТСК": true, "ХАБАРОВСК": true, "ЯРОСЛАВЛЬ": true, "ВЛАДИВОСТОК": true, "МАХАЧКАЛА": true,
	"ТОМСК": true, "ОРЕНБУРГ": true, "КЕМЕРОВО": true, "НОВОКУЗНЕЦК": true, "РЯЗАНЬ": true,
	"АСТРАХАНЬ": true, "ПЕНЗА": true, "ЛИПЕЦК": true, "КИРОВ": true, "ЧЕБОКСАРЫ": true,
	"ТУЛА": true, "КАЛИНИНГРАД": true, "БАЛАШИХА": true, "КУРСК": true, "СЕВАСТОПОЛЬ": true,
	"УЛАН-УДЭ": true, "СОЧИ": true, "СТАВРОПОЛЬ": true, "ТВЕРЬ": true, "МАГНИТОГОРСК": true,
	"ИВАНОВО": true, "БРЯНСК": true, "СУРГУТ": true, "ВЛАДИМИР": true, "ЧИТА": true,
	"АРХАНГЕЛЬСК": true, "КАЛУГА": true, "СМОЛЕНСК": true, "ВОЛЖСКИЙ": true, "ЯКУТСК": true,
	"САРАНСК": true, "ЧЕРЕПОВЕЦ": true, "КУРГАН": true, "ВОЛОГДА": true, "ОРЁЛ": true, "ОРЕЛ": true,
	"ПОДОЛЬСК": true, "ГРОЗНЫЙ": true, "ВЛАДИКАВКАЗ": true, "ТАМБОВ": true, "МУРМАНСК": true,
	"ПЕТРОЗАВОДСК": true, "НИЖНЕВАРТОВСК": true, "КОСТРОМА": true, "СТЕРЛИТАМАК": true, "НОВОРОССИЙСК": true,
	"ЙОШКАР-ОЛА": true, "ХИМКИ": true, "ТАГАНРОГ": true, "КОМСОМОЛЬСК-НА-АМУРЕ": true, "СЫКТЫВКАР": true,
	"НАЛЬЧИК": true, "НИЖНЕКАМСК": true, "ШАХТЫ": true, "ДЗЕРЖИНСК": true, "БРАТСК": true,
	"ОРСК": true, "АНГАРСК": true, "ЭНГЕЛЬС": true, "БЛАГОВЕЩЕНСК": true, "СТАРЫЙ ОСКОЛ": true,
	"ВЕЛИКИЙ НОВГОРОД": true, "КОРОЛЁВ": true, "КОРОЛЕВ": true, "ПСКОВ": true, "МЫТИЩИ": true,
	"БИЙСК": true, "ЛЮБЕРЦЫ": true, "ПРОКОПЬЕВСК": true, "ЮЖНО-САХАЛИНСК": true, "АРМАВИР": true,
	"РЫБИНСК": true, "БАЛАКОВО": true, "АБАКАН": true, "СЕВЕРОДВИНСК": true, "ПЕТРОПАВЛОВСК-КАМЧАТСКИЙ": true,
	"НОРИЛЬСК": true, "УССУРИЙСК": true, "ВОЛГОДОНСК": true, "СЫЗРАНЬ": true, "КАМЕНСК-УРАЛЬСКИЙ": true,
	"ЗЛАТОУСТ": true, "НОВОЧЕРКАССК": true, "КРАСНОГОРСК": true, "ЭЛЕКТРОСТАЛЬ": true, "АЛЬМЕТЬЕВСК": true,
	"САЛАВАТ": true, "МИАСС": true, "КЕРЧЬ": true, "НАХОДКА": true, "КОПЕЙСК": true,
	"ПЯТИГОРСК": true, "РУБЦОВСК": true, "БЕРЕЗНИКИ": true, "КОЛОМНА": true, "МАЙКОП": true,
	"ОДИНЦОВО": true, "ХАСАВЮРТ": true, "КОВРОВ": true, "КИСЛОВОДСК": true, "НЕФТЕКАМСК": true,
	"НЕФТЕЮГАНСК": true, "НОВОЧЕБОКСАРСК": true, "СЕРПУХОВ": true, "ЩЁЛКОВО": true, "ЩЕЛКОВО": true,
	"НОВОМОСКОВСК": true, "БАТАЙСК": true, "ПЕРВОУРАЛЬСК": true, "ДОМОДЕДОВО": true, "ДЕРБЕНТ": true,
	"ЧЕРКЕССК": true, "ОРЕХОВО-ЗУЕВО": true, "НЕВИННОМЫССК": true, "ДИМИТРОВГРАД": true, "НАЗРАНЬ": true,
	"КЫЗЫЛ": true, "ОКТЯБРЬСКИЙ": true, "ОБНИНСК": true, "КАСПИЙСК": true, "НОВЫЙ УРЕНГОЙ": true,
	"РАМЕНСКОЕ": true, "МУРОМ": true, "НОВОШАХТИНСК": true, "ЖУКОВСКИЙ": true, "СЕВЕРСК": true,
	"ЕССЕНТУКИ": true, "НОЯБРЬСК": true, "АРТЁМ": true, "АРТЕМ": true, "ЕВПАТОРИЯ": true,
	"АЧИНСК": true, "ЕЛЕЦ": true, "СЕРГИЕВ ПОСАД": true, "АРЗАМАС": true, "ДОЛГОПРУДНЫЙ": true,
	"ЭЛИСТА": true, "БЕРДСК": true, "НОВОКУЙБЫШЕВСК": true, "ПУШКИНО": true, "ЖЕЛЕЗНОГОРСК": true,
	"НОГИНСК": true, "ЛЕНИНГРАДСКАЯ": true, "МОСКОВСКАЯ": true, "РОССИЯ": true, "ФЕДЕРАЦИЯ": true,
	"ТАБЛИЦА": true, "ПРИЛОЖЕНИЕ": true, "ПРИКАЗ": true, "ДОГОВОР": true, "АКТ": true,
	"СЧЕТ": true, "СЧЁТ": true, "УСЛУГА": true, "УСЛУГИ": true, "ТАРИФ": true, "ТАРИФЫ": true,
	"УТВЕРЖДЕНО": true, "БЛОКИРОВКА": true, "ПЕРИОД": true, "СТОИМОСТЬ": true, "ТЕРРИТОРИЯ": true,
	"НАИМЕНОВАНИЕ": true, "МОРАТОРИЙ": true, "АБОНЕНТ": true, "ОБЛАСТЬ": true, "РАЙОН": true,
	"КРАЙ": true, "ГОРОД": true, "СЕЛО": true, "ДЕРЕВНЯ": true, "ПОСЕЛОК": true, "ПОСЁЛОК": true,
	"УЛИЦА": true, "ПРОСПЕКТ": true, "ПЕРЕУЛОК": true, "ПЛОЩАДЬ": true, "ШОССЕ": true, "СТРОЕНИЕ": true,
}

var fioStopWords = map[string]bool{
	"дает": true, "обязуется": true, "обязан": true, "вправе": true, "имеет": true,
	"согласен": true, "поручает": true, "принимает": true, "согласие": true,
	"обработку": true, "компании": true, "договора": true, "настоящий": true,
	"трудовой": true, "договор": true, "общество": true, "ответственностью": true,
	"стороны": true, "сторона": true, "работодатель": true, "работник": true,
	"предмет": true, "оплата": true, "режим": true, "срок": true, "действие": true,
	"защита": true, "персональных": true, "данных": true, "конфиденциальность": true,
	"адреса": true, "реквизиты": true, "подписи": true, "отметка": true, "получении": true,
	"экземпляра": true, "генеральный": true, "директор": true, "руководитель": true,
	"ведущего": true, "разработчика": true, "программного": true, "обеспечения": true,
	"условия": true, "рабочего": true, "времени": true, "отдыха": true, "гарантии": true,
	"примечание": true, "передано": true, "выдано": true, "подписано": true, "проверено": true,
	"проверили": true, "утверждено": true, "согласовано": true, "направлено": true, "ознакомлен": true,
	"также": true, "дополнительно": true, "однако": true, "поэтому": true, "кроме": true,
	"затем": true, "далее": true, "итого": true, "всего": true, "причем": true,
	"причём": true, "впрочем": true, "наконец": true, "следовательно": true, "например": true,
}

// IsFIOValid verifies whether full FIO words are valid capitalized Cyrillic names without common document stop words.
func IsFIOValid(s string) bool {
	parts := strings.Fields(s)
	if len(parts) < 2 || len(parts) > 3 {
		return false
	}
	for _, p := range parts {
		if fioStopWords[strings.ToLower(p)] || isSalutationWord(p) {
			return false
		}
		subparts := strings.Split(p, "-")
		for _, sp := range subparts {
			runes := []rune(sp)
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
			if fioStopWords[strings.ToLower(sp)] {
				return false
			}
		}
	}
	return true
}

func splitInitialsMatch(match string) (surnamePart, initLetters string, dotCount int, initialsFirst, ok bool) {
	clean := strings.TrimSpace(match)
	if clean == "" {
		return "", "", 0, false, false
	}
	var initialPart string
	if r, size := utf8.DecodeRuneInString(clean); unicode.IsUpper(r) && strings.HasPrefix(clean[size:], ".") {
		initialsFirst = true
		pos := 0
		for count := 0; count < 2 && pos < len(clean); count++ {
			rest := clean[pos:]
			trimmed := strings.TrimLeft(rest, " \t")
			pos += len(rest) - len(trimmed)
			r0, s0 := utf8.DecodeRuneInString(clean[pos:])
			if !unicode.IsUpper(r0) || !strings.HasPrefix(clean[pos+s0:], ".") {
				break
			}
			initialPart += string(r0) + "."
			pos += s0 + 1
		}
		surnamePart = strings.TrimSpace(clean[pos:])
	} else {
		parts := strings.Fields(clean)
		if len(parts) < 2 {
			return "", "", 0, false, false
		}
		surnamePart = parts[0]
		initialPart = strings.Join(parts[1:], "")
	}
	if surnamePart == "" || initialPart == "" {
		return "", "", 0, false, false
	}
	dotCount = strings.Count(initialPart, ".")
	initLetters = strings.ToUpper(strings.Trim(initialPart, ".,:;!?\"'()[]{} \t"))
	return surnamePart, initLetters, dotCount, initialsFirst, true
}

// IsFIOInitialsValid verifies surname and initials formatting while filtering abbreviations and city names.
func IsFIOInitialsValid(match string) bool {
	surnamePart, initialLetters, dotCount, initialsFirst, ok := splitInitialsMatch(match)
	if !ok || dotCount == 0 || dotCount > 2 {
		return false
	}
	for _, sp := range strings.Split(surnamePart, "-") {
		if !isCapitalizedPart(sp) || fioStopWords[strings.ToLower(sp)] {
			return false
		}
	}
	surnameUpper := strings.ToUpper(strings.Trim(surnamePart, ".,:;!?\"'()[]{} \t"))
	if nonFIOKeywords[surnameUpper] || addressAbbreviations[surnameUpper] || isSalutationWord(surnamePart) {
		return false
	}
	if dotCount == 1 {
		// Address prefixes ("Г. Москва", "Д. Берёзовка", "С. Ивановка") put the letter before the noun;
		// trailing single initials ("Соколова Д.", "Петров С.") are given-name initials after a valid surname.
		if initialsFirst && addressAbbreviations[initialLetters] {
			return false
		}
		if !IsSurnameOrAmbiguousForm(surnamePart) {
			return false
		}
	}
	return true
}

// FindTextMatches searches text for all recognized Russian personal data entities,
// sorting matches and filtering overlapping intervals.
func FindTextMatches(text string) []TextMatch {
	return FindTextMatchesWithOptions(text, nil)
}

// FindTextMatchesWithOptions searches text with support for disabling specific EntityType categories,
// scoring all candidates against DefaultThreshold and resolving overlaps by highest confidence.
func FindTextMatchesWithOptions(text string, disabled map[string]bool) []TextMatch {
	raw := findScoredCandidates(text, disabled, false)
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

type ruleScoreSpec struct {
	base       float64
	ruleSig    string
	checkFn    func(string) bool
	checkBonus float64
	scoreFn    func(string) float64
	useCtx     bool
	useCtxFn   func(string) bool
	posBonus   float64
	negPenalty float64
	isFIO      bool
}

// IsEntityTypeDisabled reports whether entityType is switched off in disabled.
func IsEntityTypeDisabled(disabled map[string]bool, entityType EntityType) bool {
	return isEntityTypeDisabled(disabled, entityType)
}

func isEntityTypeDisabled(disabled map[string]bool, entityType EntityType) bool {
	if disabled == nil {
		return false
	}
	if disabled[string(entityType)] {
		return true
	}
	if entityType == EntityCard && disabled["CARD"] {
		return true
	}
	return false
}

var reDecimalNumber = regexp.MustCompile(`^\s*[-+]?\d{1,9}[.,]\d+(?:[eE][-+]?\d+)?\s*$`)

// fractionStart returns where the fraction begins if text is nothing but a decimal number, or 0.
func fractionStart(text string) int {
	i := strings.IndexAny(text, ".,")
	if i < 0 || len(text) > 64 || !reDecimalNumber.MatchString(text) {
		return 0
	}
	return i + 1
}

func findScoredCandidates(text string, disabled map[string]bool, collectSignals bool) []scoredCandidate {
	var cands []scoredCandidate
	pre := newTextPrefilter(text)
	fraction := fractionStart(text)

	addIndexMatches := func(indexes [][2]int, entityType EntityType, validateFn func(string) bool, spec ruleScoreSpec) {
		if isEntityTypeDisabled(disabled, entityType) {
			return
		}
		for _, span := range indexes {
			start, end := span[0], span[1]

			val := text[start:end]
			trimmed := strings.TrimSpace(val)
			if trimmed == "" {
				continue
			}
			leadTrim := strings.Index(val, trimmed)
			start += leadTrim
			end = start + len(trimmed)
			val = trimmed

			if entityType == EntityAddress {
				val = TrimAddress(val)
				end = start + len(val)
			}

			if entityType == EntityFIO {
				stripped, offset := stripLeadingSalutations(val)
				if offset > 0 {
					if stripped == "" {
						continue
					}
					start += offset
					val = stripped
					if validateFn == nil && len(strings.Fields(val)) < 2 {
						continue
					}
				}
			}

			if entityType == EntitySNILS && start > 0 && text[start-1] == '+' {
				continue
			}
			// 10-12 digits after the decimal point are not a document number.
			if fraction > 0 && start == fraction {
				continue
			}
			if !(IsBoundaryAfter(text, end) || (entityType == EntityDate && isDateYearSuffixAfter(text, end))) {
				continue
			}
			if entityType == EntityAddress && !isAddressContextValid(text, start, end, val) {
				continue
			}
			if entityType == EntityDate && !isDateContextValid(text, start, end, val) {
				continue
			}
			if validateFn != nil && !validateFn(val) {
				continue
			}

			score := spec.base
			var dictName, dictSur, ambigSur bool
			if spec.isFIO && (spec.scoreFn != nil || collectSignals) {
				dictName, dictSur, ambigSur = analyzeFIOCandidateSignals(val)
			}
			if spec.scoreFn != nil {
				score = spec.scoreFn(val)
			}
			hasCheck := false
			if spec.checkBonus > 0 && (spec.checkFn == nil || spec.checkFn(val)) {
				hasCheck = true
				score += spec.checkBonus
			}

			useCtx := spec.useCtx || (spec.useCtxFn != nil && spec.useCtxFn(val))
			var posCtx, negCtx string
			if useCtx || collectSignals {
				posCtx, negCtx = evaluateContextForEntity(entityType, text, start)
				if useCtx {
					if posCtx != "" {
						score += spec.posBonus
					}
					if negCtx != "" {
						score -= spec.negPenalty
					}
				}
			}

			cands = append(cands, scoredCandidate{
				Start:       start,
				End:         end,
				Value:       val,
				Type:        entityType,
				Score:       clampScore(score),
				ruleSig:     spec.ruleSig,
				posCtx:      posCtx,
				negCtx:      negCtx,
				hasChecksum: hasCheck,
				dictName:    dictName,
				dictSur:     dictSur,
				ambigSur:    ambigSur,
			})
		}
	}

	addRegexMatches := func(re *regexp.Regexp, submatchIdx int, entityType EntityType, validateFn func(string) bool, spec ruleScoreSpec) {
		if isEntityTypeDisabled(disabled, entityType) {
			return
		}
		if !pre.mayMatch(re, entityType) {
			return
		}
		var rawIndexes [][]int
		if entityType == EntityAddress {
			rawIndexes = findAddressIndexes(re, text)
		} else {
			rawIndexes = re.FindAllStringSubmatchIndex(text, -1)
		}
		spans := make([][2]int, 0, len(rawIndexes))
		for _, loc := range rawIndexes {
			if submatchIdx*2+1 < len(loc) && loc[submatchIdx*2] >= 0 {
				spans = append(spans, [2]int{loc[submatchIdx*2], loc[submatchIdx*2+1]})
			} else {
				spans = append(spans, [2]int{loc[0], loc[1]})
			}
		}
		addIndexMatches(spans, entityType, validateFn, spec)
	}

	// 1. Bank card & 20-digit Account
	addRegexMatches(ReCard16, 1, EntityCard, ValidateCardNumber, ruleScoreSpec{
		base: 0.55, ruleSig: "rule:card_16", checkBonus: 0.30,
	})
	// A 4x4 grouped number with a payment-system prefix is a card even when a test number fails Luhn.
	addRegexMatches(ReCardGrouped, 1, EntityCard, func(s string) bool {
		return HasCardPrefix(CleanDigits(s)) && !looksLikeYearList(s)
	}, ruleScoreSpec{
		base: 0.80, ruleSig: "rule:card_grouped", checkFn: ValidateCardNumber, checkBonus: 0.05,
	})
	addRegexMatches(ReBankAccount, 1, EntityCard, func(s string) bool {
		return len(CleanDigits(s)) == 20
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:account_prefixed"})
	addRegexMatches(ReAccountStandalone, 1, EntityCard, func(s string) bool {
		return len(CleanDigits(s)) == 20
	}, ruleScoreSpec{base: 0.80, ruleSig: "rule:account_standalone"})

	// 2. SNILS
	addRegexMatches(ReSNILSFormatted, 1, EntitySNILS, func(s string) bool {
		return len(CleanDigits(s)) == 11
	}, ruleScoreSpec{base: 0.80, ruleSig: "rule:snils_formatted", checkFn: ValidateSNILS, checkBonus: 0.15})
	addRegexMatches(ReSNILS11Digits, 1, EntitySNILS, ValidateSNILS, ruleScoreSpec{
		base: 0.58, ruleSig: "rule:snils_digits", checkBonus: 0.30,
	})
	addRegexMatches(ReSNILSPrefixed, 1, EntitySNILS, func(s string) bool {
		return len(CleanDigits(s)) == 11
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:snils_prefixed", checkFn: ValidateSNILS, checkBonus: 0.05})

	// 3. Email (Cyrillic/Latin and obfuscated variants)
	addRegexMatches(ReEmail, 1, EntityEmail, nil, ruleScoreSpec{base: 0.85, ruleSig: "rule:email"})
	addRegexMatches(ReEmailObfuscated, 1, EntityEmail, nil, ruleScoreSpec{base: 0.80, ruleSig: "rule:email_obfuscated"})

	// 4. Phone (RU, international E.164, city landlines, prefixed/short local)
	isBareDigitsPhone := func(s string) bool {
		return !strings.ContainsAny(s, "+()- \t")
	}
	phoneFmtSpec := ruleScoreSpec{
		ruleSig: "rule:phone_format",
		scoreFn: func(s string) float64 {
			if isBareDigitsPhone(s) {
				return 0.55
			}
			return 0.80
		},
		useCtxFn:   isBareDigitsPhone,
		posBonus:   0.35,
		negPenalty: 0.40,
	}
	phonePreSpec := ruleScoreSpec{base: 0.92, ruleSig: "rule:phone_prefixed"}
	addRegexMatches(RePhone, 1, EntityPhone, isRuPhoneValid, phoneFmtSpec)
	addRegexMatches(RePhoneIntl, 1, EntityPhone, isIntlOrPrefixedPhoneValid, phoneFmtSpec)
	addRegexMatches(RePhoneCity, 1, EntityPhone, isCityPhoneValid, phoneFmtSpec)
	addRegexMatches(RePhonePrefixed, 1, EntityPhone, isIntlOrPrefixedPhoneValid, phonePreSpec)
	addRegexMatches(RePhoneShortPrefixed, 1, EntityPhone, isShortPhoneValid, phonePreSpec)

	// 5. INN & OGRNIP
	addRegexMatches(ReINN12, 1, EntityINN, ValidateINN12, ruleScoreSpec{
		base: 0.55, ruleSig: "rule:inn_12", checkBonus: 0.30,
	})
	addRegexMatches(ReINNPrefixed, 1, EntityINN, func(s string) bool {
		d := CleanDigits(s)
		return len(d) == 10 || len(d) == 12
	}, ruleScoreSpec{
		base:    0.90,
		ruleSig: "rule:inn_prefixed",
		checkFn: func(s string) bool {
			d := CleanDigits(s)
			return ValidateINN10(d) || ValidateINN12(d)
		},
		checkBonus: 0.05,
	})
	addRegexMatches(ReINN10, 1, EntityINN, ValidateINN10, ruleScoreSpec{
		base: 0.30, ruleSig: "rule:inn_10", checkBonus: 0.30,
		useCtx: true, posBonus: 0.40, negPenalty: 0.50,
	})
	addRegexMatches(ReOGRNIP15, 1, EntityOGRNIP, ValidateOGRNIP, ruleScoreSpec{
		base: 0.55, ruleSig: "rule:ogrnip_15", checkBonus: 0.30,
	})
	addRegexMatches(ReOGRNIPPrefixed, 1, EntityOGRNIP, func(s string) bool {
		return len(CleanDigits(s)) == 15
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:ogrnip_prefixed", checkFn: ValidateOGRNIP, checkBonus: 0.05})

	// 6. Passport, Dept Code, OMS, and other identity documents (ID_DOC)
	passportBareSpec := ruleScoreSpec{
		base:    0.40,
		ruleSig: "rule:passport_bare",
		checkFn: func(s string) bool {
			d := CleanDigits(s)
			return len(d) == 10 && ValidatePassportSeries(d[:4])
		},
		checkBonus: 0.30,
		useCtx:     true,
		posBonus:   0.50,
		negPenalty: 0.50,
	}
	tenDigits := func(s string) bool { return len(CleanDigits(s)) == 10 }
	addRegexMatches(RePassport4_6, 1, EntityPassport, tenDigits, passportBareSpec)
	addRegexMatches(RePassport2_2_6, 1, EntityPassport, tenDigits, passportBareSpec)
	addRegexMatches(RePassportPrefixed, 1, EntityPassport, tenDigits, ruleScoreSpec{base: 0.90, ruleSig: "rule:passport_prefixed"})
	addRegexMatches(RePassportSeriesNumber, 1, EntityPassport, tenDigits, ruleScoreSpec{base: 0.90, ruleSig: "rule:passport_series"})
	addRegexMatches(RePassportDeptCode, 1, EntityPassport, func(s string) bool {
		return len(CleanDigits(s)) == 6
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:passport_dept"})
	addRegexMatches(ReOMSPrefixed, 1, EntityOMS, func(s string) bool {
		return len(CleanDigits(s)) == 16
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:oms_prefixed"})
	addRegexMatches(ReIDDocForeignPassport, 1, EntityIDDoc, func(s string) bool {
		return len(CleanDigits(s)) == 9
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:iddoc_prefixed"})
	addRegexMatches(ReIDDocDriverLicense, 1, EntityIDDoc, func(s string) bool {
		d := len(CleanDigits(s))
		return d == 8 || d == 10
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:iddoc_prefixed"})
	addRegexMatches(ReIDDocMilitaryID, 1, EntityIDDoc, func(s string) bool {
		return len(CleanDigits(s)) == 7
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:iddoc_prefixed"})
	addRegexMatches(ReIDDocResidence, 1, EntityIDDoc, func(s string) bool {
		return len(CleanDigits(s)) == 9
	}, ruleScoreSpec{base: 0.90, ruleSig: "rule:iddoc_prefixed"})
	addRegexMatches(ReIDDocBirthCert, 1, EntityIDDoc, IsBirthCertSeriesValid, ruleScoreSpec{base: 0.85, ruleSig: "rule:iddoc_birthcert"})

	// 6.3. A grade written after its label («грейд 15»). Grades are always personal data
	// (WRK-211); without the label a number is not a grade.
	addRegexMatches(ReGradePrefixed, 1, EntityGrade, nil, ruleScoreSpec{base: 0.90, ruleSig: "rule:grade_prefixed"})
	addRegexMatches(ReGradeBeforeLabel, 1, EntityGrade, nil, ruleScoreSpec{base: 0.90, ruleSig: "rule:grade_prefixed"})

	// 6.4. Numbers written after the name of their document, check digits or not (M18).
	labeledSpec := ruleScoreSpec{base: 0.88, ruleSig: "rule:labeled_doc"}
	for _, et := range []EntityType{EntitySNILS, EntityOMS, EntityCard, EntityPassport, EntityIDDoc} {
		if !isEntityTypeDisabled(disabled, et) {
			addIndexMatches(findLabeledDocIndexes(text, et), et, nil, labeledSpec)
		}
	}

	// 6.5. Vehicle identifiers
	addRegexMatches(ReVehiclePlate, 1, EntityVehicle, nil, ruleScoreSpec{base: 0.80, ruleSig: "rule:vehicle_plate"})
	addRegexMatches(ReVehicleVINPrefixed, 1, EntityVehicle, IsVehicleVINValid, ruleScoreSpec{base: 0.90, ruleSig: "rule:vehicle_vin"})

	// 6.6. Network identifiers (IPv4, IPv6, MAC)
	netSpec := ruleScoreSpec{base: 0.80, ruleSig: "rule:net_id"}
	if !isEntityTypeDisabled(disabled, EntityNetID) {
		addIndexMatches(findIPv4Indexes(text), EntityNetID, nil, netSpec)
		addIndexMatches(findIPv6Indexes(text), EntityNetID, nil, netSpec)
		addIndexMatches(findMACIndexes(text), EntityNetID, nil, netSpec)
	}

	// 6.7. Messenger & social network accounts
	addRegexMatches(ReAccountURL, 1, EntityAccount, nil, ruleScoreSpec{base: 0.80, ruleSig: "rule:account_url"})
	if !isEntityTypeDisabled(disabled, EntityAccount) {
		addIndexMatches(findAccountAtIndexes(text), EntityAccount, nil, ruleScoreSpec{base: 0.90, ruleSig: "rule:account_at"})
	}

	// 7. Address
	addRegexMatches(ReAddressPostal, 1, EntityAddress, IsAddressValid, ruleScoreSpec{base: 0.87, ruleSig: "rule:address_format"})
	addRegexMatches(ReAddressStreet, 1, EntityAddress, IsAddressValid, ruleScoreSpec{base: 0.87, ruleSig: "rule:address_format"})
	addRegexMatches(ReAddressPrefixed, 1, EntityAddress, IsAddressValid, ruleScoreSpec{base: 0.92, ruleSig: "rule:address_prefixed"})

	// 7.5. Special categories
	specialSpec := ruleScoreSpec{base: 0.90, ruleSig: "rule:special_med"}
	if !isEntityTypeDisabled(disabled, EntitySpecial) {
		addIndexMatches(findDiagnosisIndexes(text), EntitySpecial, nil, specialSpec)
		addIndexMatches(findICD10Indexes(text), EntitySpecial, nil, specialSpec)
	}

	// 8. FIO
	scoreFIOWindow := func(val string) float64 {
		dictName, dictSur, ambigSur := analyzeFIOCandidateSignals(val)
		if fioHasInitialsOrPatronymic(val) {
			if len(strings.Fields(val)) >= 3 {
				s := 0.85
				if dictName && dictSur {
					s = 0.95
				}
				return s
			}
			// 2-word "Имя Отчество": passes threshold, below 0.8 PersonIndex anchor floor.
			s := 0.50
			if dictName {
				s += 0.20
			}
			return s
		}
		s := 0.40
		if dictName {
			s += 0.20
		}
		if dictSur {
			s += 0.20
		} else if !ambigSur {
			s += 0.15
		}
		if ambigSur && !dictName {
			s -= 0.30
		}
		return s
	}
	addRegexMatches(ReFIOTurkic, 1, EntityFIO, IsTurkicFIOValid, ruleScoreSpec{base: 0.85, ruleSig: "rule:fio_turkic", isFIO: true})
	addRegexMatches(ReFIOPatronymic, 1, EntityFIO, IsFullFIOPatronymicValid, ruleScoreSpec{base: 0.85, ruleSig: "rule:fio_patronymic", isFIO: true})
	addRegexMatches(ReFIOPrefixed, 1, EntityFIO, IsRolePrefixedFIOValid, ruleScoreSpec{
		ruleSig: "rule:fio_prefixed",
		isFIO:   true,
		scoreFn: func(val string) float64 {
			if fioHasInitialsOrPatronymic(val) {
				return 0.92
			}
			return 0.80
		},
	})
	addRegexMatches(ReFIOPrefixedInitials, 1, EntityFIO, IsRolePrefixedInitialsValid, ruleScoreSpec{base: 0.92, ruleSig: "rule:fio_prefixed_initials", isFIO: true})
	fioInitSpec := ruleScoreSpec{
		ruleSig: "rule:fio_initials",
		isFIO:   true,
		scoreFn: func(val string) float64 {
			surnamePart, _, _, _, ok := splitInitialsMatch(val)
			if ok && IsSurnameOrAmbiguousForm(surnamePart) {
				return 0.90
			}
			return 0.80
		},
	}
	addRegexMatches(ReFIOInitials1, 1, EntityFIO, IsFIOInitialsValid, fioInitSpec)
	addRegexMatches(ReFIOInitials2, 1, EntityFIO, IsFIOInitialsValid, fioInitSpec)
	addIndexMatches(findCapsFIOMatches(text), EntityFIO, nil, ruleScoreSpec{
		ruleSig: "rule:fio_caps",
		isFIO:   true,
		scoreFn: func(val string) float64 {
			if fioHasInitialsOrPatronymic(val) {
				return 0.85
			}
			return scoreFIOWindow(val)
		},
	})
	fioCapsInitSpec := ruleScoreSpec{base: 0.85, ruleSig: "rule:fio_caps_initials", isFIO: true}
	addRegexMatches(ReFIOInitialsCaps1, 1, EntityFIO, IsCapsFIOInitialsValid, fioCapsInitSpec)
	addRegexMatches(ReFIOInitialsCaps2, 1, EntityFIO, IsCapsFIOInitialsValid, fioCapsInitSpec)
	addIndexMatches(findNameSurnameWindows(text, 3), EntityFIO, IsNameSurnameValid, ruleScoreSpec{
		ruleSig: "rule:fio_window3",
		isFIO:   true,
		scoreFn: scoreFIOWindow,
	})
	addIndexMatches(findNameSurnameWindows(text, 2), EntityFIO, func(s string) bool {
		return IsNameSurnameValid(s) || IsNamePatronymicValid(s)
	}, ruleScoreSpec{
		ruleSig: "rule:fio_window2",
		isFIO:   true,
		scoreFn: scoreFIOWindow,
	})
	addIndexMatches(findLowercaseFIOMatches(text), EntityFIO, nil, ruleScoreSpec{
		ruleSig: "rule:fio_lowercase",
		isFIO:   true,
		scoreFn: func(val string) float64 {
			if len(strings.Fields(val)) >= 3 {
				return 0.85
			}
			return 0.70
		},
	})

	// 9. Dates
	dateFmtSpec := ruleScoreSpec{base: 0.80, ruleSig: "rule:date_format"}
	datePreSpec := ruleScoreSpec{base: 0.90, ruleSig: "rule:date_prefixed"}
	dateShortBirthSpec := ruleScoreSpec{base: 0.20, ruleSig: "rule:date_short_birth", useCtx: true, posBonus: 0.70}
	addRegexMatches(ReDateDMY, 1, EntityDate, isDateDMYValid, dateFmtSpec)
	addRegexMatches(ReDateDMY2, 1, EntityDate, isDateDMY2Valid, dateFmtSpec)
	addRegexMatches(ReDateDMY2Short, 1, EntityDate, isDateDMY2ShortValid, dateShortBirthSpec)
	addRegexMatches(ReDateDMYDash, 1, EntityDate, isDateDMYDashValid, dateFmtSpec)
	addRegexMatches(ReDateYMD, 1, EntityDate, func(s string) bool {
		_, err := time.Parse("2006-01-02", s)
		return err == nil
	}, dateFmtSpec)
	addRegexMatches(ReDateSlash, 1, EntityDate, func(s string) bool {
		_, err := time.Parse("02/01/2006", s)
		return err == nil
	}, dateFmtSpec)
	addRegexMatches(ReDateMonthName, 1, EntityDate, IsMonthNameDateValid, dateFmtSpec)
	addRegexMatches(ReDateBirthYearSuffix, 1, EntityDate, nil, datePreSpec)
	addRegexMatches(ReDateBirthYearPrefix, 1, EntityDate, nil, datePreSpec)

	return cands
}

var monthNames = map[string]time.Month{
	"января": time.January, "февраля": time.February, "марта": time.March,
	"апреля": time.April, "мая": time.May, "июня": time.June,
	"июля": time.July, "августа": time.August, "сентября": time.September,
	"октября": time.October, "ноября": time.November, "декабря": time.December,
}

// IsMonthNameDateValid checks a date like "15 марта 2024" for a real calendar day.
func IsMonthNameDateValid(s string) bool {
	parts := strings.Fields(s)
	if len(parts) != 3 {
		return false
	}
	month, ok := monthNames[strings.ToLower(parts[1])]
	if !ok {
		return false
	}
	day, err1 := strconv.Atoi(parts[0])
	year, err2 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || day < 1 || day > 31 {
		return false
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC).Day() == day
}

// looksLikeYearList rejects "2020 2021 2022 2023"-style table headers.
func looksLikeYearList(s string) bool {
	for _, g := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '-' }) {
		y, err := strconv.Atoi(g)
		if err != nil || y < 1900 || y > 2099 {
			return false
		}
	}
	return true
}

func entityPriority(t EntityType) int {
	switch t {
	case EntityCard:
		return 1
	case EntityPassport:
		return 2
	case EntityOMS:
		return 3
	case EntityIDDoc:
		return 4
	case EntitySNILS:
		return 5
	case EntityINN:
		return 6
	case EntityOGRNIP:
		return 7
	case EntityEmail:
		return 8
	case EntityVehicle:
		return 9
	case EntityNetID:
		return 10
	case EntityAccount:
		return 11
	case EntityPhone:
		return 12
	case EntityFIO:
		return 13
	case EntityAddress:
		return 14
	case EntitySpecial:
		return 15
	case EntityDate:
		return 16
	default:
		return 17
	}
}
