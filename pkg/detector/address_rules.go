package detector

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	addrPlaceWord = `[А-ЯЁ][а-яёА-ЯЁ0-9\-]+(?:\s+[А-ЯЁ][а-яёА-ЯЁ0-9\-]+){0,2}`

	addrCountryPart = `(?:[Рр]оссия|РФ)\s*,\s*`
	addrPostalPart  = `\d{6}\s*,\s*`

	addrRegionPart = `(?:` +
		`(?:` + addrPlaceWord + `\s+(?i:обл\.?|область|край|р-н|район|респ\.?|республика|ао|округ))` +
		`|(?:(?i:обл\.?|область|край|р-н|район|респ\.?|республика)\s+` + addrPlaceWord + `)` +
		`)`

	addrSettlementPart = `(?:` +
		`(?:(?i:г\.|гор\.|город|с\.|село|дер\.|деревня|пос\.|поселок|посёлок|п\.|пгт\.?|рп|х\.|ст-ца|снт\.?)\s*` + addrPlaceWord + `)` +
		`|(?:(?i:д\.|г|с|пос|п|дер)\s+` + addrPlaceWord + `)` +
		`)`

	addrBareCityPart = `[А-ЯЁ][а-яёА-ЯЁ\-]+(?:\s+[А-ЯЁ][а-яёА-ЯЁ\-]+)?`

	addrStreetPrefixDotted = `(?i:ул\.|пер\.|ш\.|наб\.|туп\.|мкр\.|пл\.)`
	addrStreetPrefixWord   = `(?i:ул|улица|пр-т|пр-кт|проспект|пр-д|проезд|пер|переулок|ш|шоссе|набережная|б-р|бульвар|тупик|туп|аллея|кв-л|квартал|мкр|микрорайон|площадь)`

	addrStreetTypeAfter = `(?i:улица|улице|улицы|проспект|проспекте|проспекта|переулок|переулке|переулка|шоссе|бульвар|бульваре|бульвара|набережная|набережной|площадь|площади|проезд|проезде|проезда|аллея|аллее|линия|линии|тупик|тупике|квартал|квартале)`

	addrStreetPart = `(?:` +
		`(?:` + addrStreetPrefixDotted + `\s*[^\s,;\n][^,;\n]{1,50}?)` +
		`|(?:` + addrStreetPrefixWord + `\s+[^\s,;\n][^,;\n]{1,50}?)` +
		`|(?:(?i:пр\.)\s*[А-ЯЁ][^,;\n]{1,45}?)` +
		`|(?:(?:\d+-?[яй]\s+)?(?i:линия)\s+[А-ЯЁ0-9][^,;\n]{1,40}?)` +
		`|(?:[А-ЯЁ][а-яёА-ЯЁ\-]+(?:\s+[А-ЯЁ][а-яёА-ЯЁ\-]+){0,2}\s+` + addrStreetTypeAfter + `)` +
		`)`

	addrHouseExplicit = `(?:(?i:д\.|д|дом|корп\.|корп|корпус|к\.|стр\.|стр|строение|кв\.|кв|квартира|оф\.|офис|пом\.|помещение|вл\.|владение|эт\.|этаж|ком\.|комн\.|каб\.)\s*\d+[а-яёА-ЯЁa-zA-Z]?(?:[-/]\d+[а-яёА-ЯЁ]?)?|(?i:лит\.|лит|литера)\s*[А-ЯЁA-Z0-9]+)`

	addrHouseBare = `\d{1,4}[а-яёА-ЯЁ]?(?:[-/]\d{1,4}[а-яёА-ЯЁ]?)?`

	addrHousingTail = `(?:` +
		`(?:,\s*` + addrHouseExplicit + `)` +
		`|(?:,\s*` + addrHouseBare + `(?:\s*,\s*(?:` + addrHouseExplicit + `|` + addrHouseBare + `))*)` +
		`|(?:\s+` + addrHouseExplicit + `)` +
		`|(?:\s+` + addrHouseBare + `)` +
		`)` +
		`(?:(?:,\s*(?:` + addrHouseExplicit + `|` + addrHouseBare + `))|(?:\s+` + addrHouseExplicit + `))*`

	addrPrefixChain = `(?:` +
		`(?:` + addrCountryPart + `(?:` + addrPostalPart + `)?(?:` + addrRegionPart + `(?:\s*,\s*|\s+))*(?:` + addrBareCityPart + `\s*,\s*)?(?:` + addrSettlementPart + `(?:\s*,\s*|\s+))*)` +
		`|(?:` + addrPostalPart + `(?:` + addrRegionPart + `(?:\s*,\s*|\s+))*(?:` + addrBareCityPart + `\s*,\s*)?(?:` + addrSettlementPart + `(?:\s*,\s*|\s+))*)` +
		`|(?:(?:` + addrRegionPart + `(?:\s*,\s*|\s+))+(?:` + addrBareCityPart + `\s*,\s*)?(?:` + addrSettlementPart + `(?:\s*,\s*|\s+))*)` +
		`|(?:` + addrSettlementPart + `(?:\s*,\s*|\s+))+` +
		`)?`
)

var (
	// ReAddressStreet matches structured addresses starting with country/postal/region/settlement/street
	// and ending at street+house or settlement+house (e.g. "снт Берёзка, д. 24").
	ReAddressStreet = regexp.MustCompile(
		`(?:^|[^\p{L}\p{N}_])(` +
			addrPrefixChain +
			`(?:` +
			`(?:` + addrStreetPart + `(?:,\s*` + addrStreetPart + `)*` + addrHousingTail + `)` +
			`|(?:` + addrSettlementPart + `,\s*` + addrHouseExplicit + `(?:,\s*(?:` + addrHouseExplicit + `|` + addrHouseBare + `))*)` +
			`)` +
			`)`,
	)

	// ReAddressPostal matches postal-code-led free-form addresses that may include region/city/street text.
	ReAddressPostal = regexp.MustCompile(
		`(?:^|[^\p{L}\p{N}_])((?:(?:[Рр]оссия|РФ)\s*,\s*)?\d{6},\s*(?:` +
			addrRegionPart + `|` + addrSettlementPart + `|` + addrStreetPart +
			`)[^\n\r\t;]{6,180})`,
	)

	reAddrExplicitStreet     = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:(?:ул\.|пер\.|ш\.|наб\.|туп\.|мкр\.|пл\.)|(?:улица|пр-т|пр-кт|проспект|пр-д|проезд|переулок|шоссе|набережная|б-р|бульвар|тупик|аллея|линия|кв-л|квартал|мкр|снт|площадь)(?:$|[^\p{L}\p{N}_]))`)
	reAddrDotlessStreet      = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:ул|пер|ш|туп|мкр|пл)\s+[А-ЯЁа-яё0-9]`)
	reAddrPrStreet           = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])[Пп]р\.\s*[А-ЯЁ]`)
	reAddrUlMarker           = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:ул\.|ул\s+|улица\s+)`)
	reAddrHouseUnit          = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:д\.|д|дом|кв\.|кв|квартира|корп\.|корп|корпус|стр\.|стр|строение|оф\.|офис|пом\.|помещение)\s*\d`)
	reAddrExplicitHouse      = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:д\.|д|дом)\s*\d`)
	reAddrDottedMarker       = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:(?:г\.|гор\.|ул\.|д\.|кв\.|корп\.|стр\.|обл\.|пер\.|ш\.|наб\.|с\.|дер\.|пос\.|респ\.|пр\.)|(?:город|улица|дом|квартира|корпус|строение|область|переулок|пр-т|пр-кт|проспект|проезд|шоссе|набережная|б-р|бульвар|село|деревня|поселок|посёлок|республика|край|район|аллея|тупик|линия|квартал)(?:$|[^\p{L}\p{N}_]))`)
	reAddrStreetMarkerPrefix = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:(?:ул\.|пер\.|ш\.|наб\.|туп\.|мкр\.|пл\.|пр\.)\s*|(?:ул|улица|пр-т|пр-кт|проспект|пр-д|проезд|пер|переулок|ш|шоссе|набережная|б-р|бульвар|тупик|туп|аллея|линия|кв-л|квартал|мкр|микрорайон|снт|пл|площадь)\s+)`)
	reAddrStreetTypePost     = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])` + addrStreetTypeAfter + `(?:$|[^\p{L}\p{N}_])`)
	reAddrCapCyrWord         = regexp.MustCompile(`[А-ЯЁ][а-яёА-ЯЁ\-]+`)
	reAddrTrailingNumber     = regexp.MustCompile(`\d+[а-яёА-ЯЁ]?(?:[-/]\d+[а-яёА-ЯЁ]?)?$`)
	reAddrTrailingFourDigits = regexp.MustCompile(`(?:^|[^\d])\d{4}$`)
	reAddrFollowBadUnit      = regexp.MustCompile(`(?i)^\s*(?:(?:январ[ья]|феврал[ья]|март[а]?|апрел[ья]|ма[йя]|июн[ья]|июл[ья]|август[а]?|сентябр[ья]|октябр[ья]|ноябр[ья]|декабр[ья]|раз(?:а|у|ов|ами|ах)?|дн(?:я|ей|ю|ем|ям|ями|ях)|день|час(?:а|у|ов|ам|ами|ах)?|ч\.|мин(?:ут[аыеу]?|\.)?|сек(?:унд[аыеу]?|\.)?|км\.?|м\.?|см\.?|мм\.?|га\.?|кг\.?|л\.?|метр(?:а|ов|у|ом|ам|ами|ах)?|километр(?:а|ов|у|ом|ам|ами|ах)?|год(?:а|у|ов|ы|ам|ами|ах)?|лет|недел[ьяиюей]|месяц(?:а|ев|у|ем|ам|ами|ах)?|рубл(?:я|ей|ю|ём|ем|ям|ями|ях)?|руб\.?|коп\.?|тысяч(?:а|и|е|у|ей)?|тыс\.?|млн\.?|млрд\.?|шт\.?|экз\.?|человек(?:а|у|ом|ам|ами|ах)?|чел\.?)(?:$|[^\p{L}\p{N}_])|%)`)
	reAddrFollowYearG        = regexp.MustCompile(`(?i)^\s*г\.(?:$|[^\p{L}\p{N}_])`)
)

func isAddressContextValid(text string, start, end int, val string) bool {
	if end < len(text) {
		trimmed := strings.TrimSpace(val)
		if reAddrTrailingNumber.MatchString(trimmed) {
			// Guard trailing house numbers ("ул. Ленина, 12", "ул. Ленина, д. 12") against
			// swallowing part of a dotted/slash date ("12.05.2024", "12/05/2024", "12 марта") or money ("12 руб.").
			rest := text[end:]
			if len(rest) > 1 && (rest[0] == '.' || rest[0] == '/') && unicode.IsDigit(rune(rest[1])) {
				return false
			}
			if !hasAddressHousingMarker(trimmed) {
				if reAddrFollowBadUnit.MatchString(rest) {
					return false
				}
				if reAddrFollowYearG.MatchString(rest) && reAddrTrailingFourDigits.MatchString(trimmed) {
					return false
				}
			}
		}
	}
	return IsAddressValid(val)
}

func lastCommaPart(s string) string {
	if idx := strings.LastIndexByte(s, ','); idx != -1 {
		return s[idx+1:]
	}
	return s
}

func hasAddressStreetMarker(s string) bool {
	return reAddrExplicitStreet.MatchString(s) || reAddrDotlessStreet.MatchString(s) || reAddrPrStreet.MatchString(s)
}

func hasAddressHousingMarker(s string) bool {
	return reAddrHouseUnit.MatchString(s)
}

func hasCapitalizedStreetName(s string) bool {
	if loc := reAddrStreetMarkerPrefix.FindStringIndex(s); loc != nil {
		if reAddrCapCyrWord.MatchString(s[loc[1]:]) {
			return true
		}
	}
	if reAddrStreetTypePost.MatchString(s) {
		return reAddrCapCyrWord.MatchString(s)
	}
	return false
}

// IsAddressValid verifies whether a candidate address contains street or housing markers,
// and enforces street + capitalized name + house-level rules when commas are absent.
func IsAddressValid(s string) bool {
	s = TrimAddress(s)
	if len(s) < 10 {
		return false
	}
	hasStreet := hasAddressStreetMarker(s) || reAddrStreetTypePost.MatchString(s)
	hasHouse := hasAddressHousingMarker(s)
	if !hasStreet && !hasHouse {
		return false
	}
	if strings.Count(s, ",") == 0 {
		if !hasStreet || !hasCapitalizedStreetName(s) {
			return false
		}
		if !reAddrExplicitHouse.MatchString(s) {
			if !reAddrUlMarker.MatchString(s) {
				return false
			}
			r, _ := utf8.DecodeLastRuneInString(s)
			if !hasHouse && !reAddrTrailingNumber.MatchString(s) && !unicode.IsDigit(r) {
				return false
			}
		}
		return true
	}
	if !reAddrDottedMarker.MatchString(s) && !hasHouse {
		last := strings.TrimSpace(lastCommaPart(s))
		r, _ := utf8.DecodeLastRuneInString(last)
		if !reAddrTrailingNumber.MatchString(last) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
