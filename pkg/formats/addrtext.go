package formats

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"dep_service/pkg/detector"
)

// Addresses written without a street marker (M18): "адрес Советская 91", "доставьте на
// казань, чернышевского 78, кв 45", "на Гагарина 33 корпус 2". People type addresses in
// messages this way; the detector's address rules need "ул.", "д." and the like.

const (
	// addrUnitWord is a part of a building after the house number.
	addrUnitWord = `(?:кв|квартира|корп|корпус|к|стр|строение|подъезд|подьезд|под|этаж|эт|офис|оф|пом|помещение|лит|литера|каб|кабинет)`
	// addrUnit is "кв 45", "корпус 2", "подъезд 3", or "5 подъезд".
	addrUnit = `(?:` + addrUnitWord + `\.?[ \t]*№?[ \t]*\d{1,4}[а-яёa-z]?|\d{1,2}[ \t]*(?:подъезд|подьезд|под|этаж|эт)\.?)`
	// addrHouse is a house number: "91", "24к3", "156А", "12/2".
	addrHouse = `\d{1,4}(?:[ \t]?[а-яёa-z])?(?:[/к]\d{1,3}[а-яё]?)?`
)

var (
	// reAddrUnitTail matches building parts after an address, joined by commas or spaces.
	reAddrUnitTail = regexp.MustCompile(`(?i)^(?:[ \t]*,?[ \t]*` + addrUnit + `(?:[^\p{L}\p{N}_]|$))+`)

	// reAddrCue is a word after which an address follows. Strong cues name the address;
	// weak ones ("на", "в") are prepositions and need a street-like name after them.
	reAddrStrongCue = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:(?:адр[еe]?с\p{L}*(?:[ \t]+(?:офиса|доставки|проживания|регистрации|объекта|клиента|получателя))?|по\s+адресу|местоположени\p{L}*|проживани\p{L}*|прописк\p{L}*|находится|приеду|приезжайте)(?:[ \t]*(?:на|в|:|-))?|(?:доставк\p{L}*|доставьте|доставить|привезите|привезти)[ \t]*(?:на|в|во|по|:))[ \t:]*$`)
	reAddrWeakCue   = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:на|в|во)[ \t]+$`)

	// reHouseNumber is a house number standing alone.
	reHouseNumber = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(` + addrHouse + `)(?:[^\p{L}\p{N}_]|$)`)
	// reStreet1 and reStreet2 are a one- or two-word street name right before a house number,
	// optionally with "<город>, " before it.
	reStreet1 = regexp.MustCompile(`(?:(\p{L}+(?:-\p{L}+)*),[ \t]*)?(\p{L}+(?:-\p{L}+)*)(?:[ \t]+|[ \t]*,[ \t]*)$`)
	reStreet2 = regexp.MustCompile(`(?:(\p{L}+(?:-\p{L}+)*),[ \t]*)?(\p{L}+(?:-\p{L}+)*[ \t]+\p{L}+(?:-\p{L}+)*)(?:[ \t]+|[ \t]*,[ \t]*)$`)

	// reStreetLikeEnding is the ending of a street name that is an adjective or a surname
	// in the genitive: "Тверской", "Речная", "Гагарина", "Маяковского".
	reStreetLikeEnding = regexp.MustCompile(`(?i)(?:ская|ской|скую|ского|цкая|цкой|цкого|ная|ной|ную|ного|вая|вой|вого|ова|ева|ёва|ина|ына|ого|его)$`)

	// reHouseFollowBad rejects a "house number" that is an amount: "на неделе 2 раза".
	reHouseFollowBad = regexp.MustCompile(`(?i)^[ \t]*(?:раз\p{L}*|дн\p{L}*|день|час\p{L}*|мин\p{L}*|сек\p{L}*|недел\p{L}*|месяц\p{L}*|год\p{L}*|лет|руб\p{L}*|р\.|₽|тыс\p{L}*|млн|млрд|шт\p{L}*|чел\p{L}*|человек\p{L}*|%|процент\p{L}*|км|м|см|мм|кг|г\.|гр|л|мл|штук\p{L}*|балл\p{L}*|мест\p{L}*|страниц\p{L}*|стр\.|класс\p{L}*|курс\p{L}*|числ\p{L}*|января|февраля|марта|апреля|мая|июня|июля|августа|сентября|октября|ноября|декабря|:\d|\.\d|,\d)`)

	// reCityBefore is "<Город>, " right before an address.
	reCityBefore = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_-])(\p{Lu}\p{Ll}+(?:-\p{L}+)*)[ \t]*,[ \t]*$`)
)

// addrStopWords are words that look like a street or a city in these patterns but are not.
var addrStopWords = map[string]bool{
	"привет": true, "здравствуйте": true, "спасибо": true, "добрый": true, "день": true,
	"вечер": true, "утро": true, "пожалуйста": true, "итак": true, "кстати": true, "короче": true,
	"адрес": true, "объект": true, "квартира": true, "офис": true, "дом": true, "город": true,
	"сумму": true, "сумма": true, "странице": true, "неделе": true, "неделю": true, "течение": true,
	"году": true, "год": true, "месяц": true, "время": true, "этаже": true, "этаж": true,
	"основной": true, "одной": true, "другой": true, "новой": true, "старой": true, "той": true,
	"какой": true, "такой": true, "этой": true, "второго": true, "третьего": true, "первого": true,
	"нового": true, "старого": true, "каждого": true, "одного": true, "другого": true, "своего": true,
	"всего": true, "него": true, "его": true, "ничего": true, "чего": true, "сегодня": true,
	"среднего": true, "последнего": true, "большого": true, "малого": true, "общего": true,
	"которой": true, "которого": true, "всей": true, "своей": true, "моей": true, "твоей": true,
	"нашей": true, "вашей": true, "кино": true, "метро": true, "очереди": true, "очередь": true,
	"порядке": true, "размере": true, "сроке": true, "руке": true, "ноге": true, "доске": true,
	"ступени": true, "уровне": true, "линии": true, "позиции": true, "версии": true, "главе": true,
	"завтра": true, "послезавтра": true, "вчера": true, "утром": true, "вечером": true, "днём": true,
	"днем": true, "ночью": true, "позже": true, "около": true, "после": true, "через": true, "примерно": true,
	"часам": true, "часов": true, "минут": true, "только": true, "уже": true, "ещё": true, "еще": true,
	"от": true, "до": true, "из": true, "к": true, "ко": true, "по": true, "с": true, "со": true,
	"за": true, "для": true, "при": true, "об": true, "о": true, "у": true, "и": true, "а": true,
	"диапазоне": true, "интервале": true, "пределах": true, "строке": true, "строка": true,
	"пункте": true, "пункт": true, "статье": true, "части": true, "разделе": true, "приложении": true,
}

// extendAddressMatches adds to each address the city written right before it
// ("Тюмень, ул. Республики, д. 78") and the building parts after it ("…, подъезд 3").
func extendAddressMatches(val string, matches []detector.TextMatch) []detector.TextMatch {
	for i := range matches {
		m := &matches[i]
		if m.EntityType != detector.EntityAddress {
			continue
		}
		if loc := reCityBefore.FindStringSubmatchIndex(val[:m.Start]); loc != nil {
			city := val[loc[2]:loc[3]]
			if !addrStopWords[strings.ToLower(city)] && !isNameWord(city) && !overlapsOther(matches, i, loc[2], m.Start) {
				m.Start = loc[2]
			}
		}
		if loc := reAddrUnitTail.FindStringIndex(val[m.End:]); loc != nil {
			end := len(strings.TrimRightFunc(val[:m.End+loc[1]], isAddrTailJunk))
			if end > m.End && !overlapsOther(matches, i, m.End, end) {
				m.End = end
			}
		}
		m.Value = val[m.Start:m.End]
	}
	return matches
}

func isAddrTailJunk(r rune) bool { return r == ',' || r == '.' || unicode.IsSpace(r) }

// isNameWord reports a capitalized first name or surname: "Анна, ул. Ленина 5" — the
// word before the comma is the addressee, not the city.
func isNameWord(w string) bool {
	return detector.IsFirstNameForm(w) || detector.IsDictSurnameForm(w)
}

func overlapsOther(matches []detector.TextMatch, self, start, end int) bool {
	for j, e := range matches {
		if j != self && start < e.End && end > e.Start {
			return true
		}
	}
	return false
}

// addBareStreetMatches masks an address with no street marker after an address cue:
// "адрес Советская 91", "на тверской 25", "доставьте на казань, чернышевского 78, кв 45".
// After a strong cue ("адрес", "по адресу", "доставка на") any street name counts. After a
// preposition ("на", "в") the street name must look like one (an adjective or a surname in
// the genitive) or the house must have a building part after it ("кв 45", "корпус 2").
func addBareStreetMatches(val string, matches []detector.TextMatch) []detector.TextMatch {
	for _, h := range reHouseNumber.FindAllStringSubmatchIndex(val, -1) {
		houseS, end := h[2], h[3]
		if reHouseFollowBad.MatchString(val[end:]) {
			continue
		}
		tail := reAddrUnitTail.FindStringIndex(val[end:])
		start := -1
		for _, re := range []*regexp.Regexp{reStreet1, reStreet2} {
			loc := re.FindStringSubmatchIndex(val[:houseS])
			if loc == nil {
				continue
			}
			if s := bareStreetStart(val, loc, tail != nil); s >= 0 {
				start = s
				break
			}
		}
		if start < 0 {
			continue
		}
		if tail != nil {
			end += tail[1]
			end = len(strings.TrimRightFunc(val[:end], isAddrTailJunk))
		}
		if overlapsAny(matches, start, end) {
			continue
		}
		matches = append(matches, detector.TextMatch{Start: start, End: end, Value: val[start:end], EntityType: detector.EntityAddress})
	}
	return matches
}

// bareStreetStart checks a street candidate before a house number (loc: the optional city
// and the street) and returns where the address starts, or -1.
func bareStreetStart(val string, loc []int, hasUnit bool) int {
	streetS, streetE := loc[4], loc[5]
	street := val[streetS:streetE]
	words := strings.Fields(street)
	first, last := strings.ToLower(words[0]), strings.ToLower(words[len(words)-1])
	if addrStopWords[first] || addrStopWords[last] || !hasLetterRunes(street, 3) {
		return -1
	}
	if reAddrWeakCue.MatchString(" " + first + " ") {
		return -1 // the preposition is the cue, not part of the street
	}
	start := streetS
	if loc[2] >= 0 && !addrStopWords[strings.ToLower(val[loc[2]:loc[3]])] {
		start = loc[2]
	}
	head := val[:start]
	if reAddrStrongCue.MatchString(head) {
		return start
	}
	if reAddrWeakCue.MatchString(head) && (reStreetLikeEnding.MatchString(last) || hasUnit && startsUpper(street)) {
		return start
	}
	return -1
}

func hasLetterRunes(s string, n int) bool {
	c := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			c++
		}
	}
	return c >= n && utf8.RuneCountInString(s) >= n
}

func startsUpper(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(r)
}
