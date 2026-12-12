package detector

import (
	"regexp"
	"strings"
)

// textPrefilter holds cheap facts about a text that let the detector skip regexes
// which cannot match it. A prefilter must never reject a text its regex would match.
type textPrefilter struct {
	hasDigit bool
	hasDot   bool
	lower    string
}

func newTextPrefilter(text string) textPrefilter {
	p := textPrefilter{lower: strings.ToLower(text)}
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c >= '0' && c <= '9':
			p.hasDigit = true
		case c == '.':
			p.hasDot = true
		}
		if p.hasDigit && p.hasDot {
			break
		}
	}
	return p
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

var (
	// fioPrefixCues covers every alternative of buildRoleAlternation(true).
	fioPrefixCues = append([]string{
		"фио", "подписал", "сдал", "принял", "ип", "граждан", "контактн", "физ",
	}, PersonRoleStems...)
	addressPrefixCues = []string{"адрес", "зарегистрирован", "проживающ", "мест"}
	turkicCues        = []string{"оглы", "кызы", "уулу", "улы", "гызы"}
	lowerPatHints     = []string{
		"ович", "евич", "ильич", "кузьмич", "фомич", "лукич", "саввич", "никитич",
		"овн", "евн", "иничн", "оглы", "кызы", "уулу", "улы", "гызы",
	}
)

// mayMatch reports whether re can possibly match the text. Unknown regexes always may.
func (p *textPrefilter) mayMatch(re *regexp.Regexp, entityType EntityType) bool {
	switch re {
	case ReFIOPrefixed:
		return containsAny(p.lower, fioPrefixCues)
	case ReFIOPrefixedInitials:
		return p.hasDot && containsAny(p.lower, fioPrefixCues)
	case ReFIOInitials1, ReFIOInitials2, ReFIOInitialsCaps1, ReFIOInitialsCaps2:
		return p.hasDot
	case ReFIOTurkic:
		return containsAny(p.lower, turkicCues)
	case ReAddressPrefixed:
		return containsAny(p.lower, addressPrefixCues)
	case ReGradePrefixed, ReGradeBeforeLabel:
		// A grade may be written out («восьмой грейд»), so the label is the cue, not a digit.
		return strings.Contains(p.lower, "грейд") || strings.Contains(p.lower, "grade")
	case ReAddressPostal:
		return p.hasDigit
	case ReAddressStreet:
		// A house part is a number or "лит. А".
		return p.hasDigit || strings.Contains(p.lower, "лит")
	}
	switch entityType {
	case EntityCard, EntitySNILS, EntityPhone, EntityINN, EntityOGRNIP,
		EntityPassport, EntityOMS, EntityIDDoc, EntityDate:
		return p.hasDigit
	}
	return true
}
