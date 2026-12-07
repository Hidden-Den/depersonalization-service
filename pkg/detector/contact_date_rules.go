package detector

import (
	"regexp"
	"strings"
	"time"
)

const (
	emailLocalClass  = `[a-zA-Zа-яА-ЯёЁ0-9._%+-]+`
	emailDomainLabel = `[a-zA-Zа-яА-ЯёЁ0-9](?:[a-zA-Zа-яА-ЯёЁ0-9-]*[a-zA-Zа-яА-ЯёЁ0-9])?`
	emailTLDPattern  = `(?:[a-zA-Z]{2,}|(?i:рф|рус|москва|дети|онлайн|сайт|орг))`

	phoneLabelPattern = `(?:тел(?:ефон|\.)?|т\.|моб\.?|сот\.?|доп\.?[ \t]*тел\.?)`
	phoneExtPattern   = `(?:[ \t]*,?[ \t]*(?:добавочный[ \t]*|доб(?:\.[ \t]*|[ \t]+)|ext(?:\.[ \t]*|[ \t]+))\d{1,6})`
)

// Additional phone, obfuscated email, and date/birth-year regular expressions (M7).
var (
	// International E.164 numbers with leading "+" (horizontal spaces only).
	RePhoneIntl = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\+[ \t]*\d(?:[ \t\-\(\)]*\d){7,14}` + phoneExtPattern + `?)`)
	// City landline numbers without leading 8/+7: "(495) 123-45-67", "(8352) 12-34-56".
	RePhoneCity = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\(\d{3,5}\)[ \t]*\d{1,3}(?:[ \t\-]*\d{2,3}){1,3}` + phoneExtPattern + `?)`)
	// Short 6-7 digit local phone numbers recognized only right after an explicit phone label.
	RePhoneShortPrefixed = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])` + phoneLabelPattern + `[: \t]*(\d{2,3}(?:-\d{2}){2}|\d{3}-\d{4}` + phoneExtPattern + `?)`)

	// Obfuscated email variants: "ivan [at] mail.ru", "ivan(at)mail.ru",
	// "ivan собака mail.ru", "ivan @ mail . ru", plus [dot]/(dot)/{dot}/точка.
	ReEmailObfuscated = regexp.MustCompile(
		`(?:^|[^\p{L}\p{N}_])(` +
			emailLocalClass +
			`(?i:[ \t]*(?:\[at\]|\(at\)|\{at\})[ \t]*|[ \t]+собака[ \t]+|[ \t]*@[ \t]+|@)` +
			`(?:` + emailDomainLabel + `(?i:[ \t]*(?:\[dot\]|\(dot\)|\{dot\})[ \t]*|[ \t]+точка[ \t]+|[ \t]+\.[ \t]+|\.))` + `+` +
			emailTLDPattern +
			`)`,
	)

	// Two-digit year dotted dates (DD.MM.YY), dash dates (DD-MM-YYYY), and birth-year notations ("1985 г.р.", "род. 1975").
	ReDateDMY2            = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_\.])(\d{2}\.\d{2}\.\d{2})`)
	ReDateDMY2Short       = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_\.])(\d{1,2}\.\d{1,2}\.\d{2})`)
	ReDateDMYDash         = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_\-])(\d{1,2}-\d{1,2}-\d{4})`)
	ReDateBirthYearSuffix = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])((?:19\d{2}|20[0-2]\d)(?:[ \t]*г\.?[ \t]*р\.|[ \t]+(?:года[ \t]+рождения|г\.?[ \t]*рожд\.)))`)
	ReDateBirthYearPrefix = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])((?:г\.?[ \t]*р\.|род\.|года?[ \t]+рождения)[: \t]*(?:19\d{2}|20[0-2]\d))`)

	reDateYearSuffix       = regexp.MustCompile(`(?i)^г\.(?:[ \t]*р\.)?`)
	rePhoneExtensionSuffix = regexp.MustCompile(`(?i)` + phoneExtPattern + `$`)
)

// stripPhoneExtension separates an optional extension ("доб. 123", "ext. 12")
// from the main phone digits before counting digit length.
func stripPhoneExtension(s string) string {
	return rePhoneExtensionSuffix.ReplaceAllString(s, "")
}

func hasBalancedParens(s string) bool {
	open := false
	for _, r := range s {
		switch r {
		case '(':
			if open {
				return false
			}
			open = true
		case ')':
			if !open {
				return false
			}
			open = false
		}
	}
	return !open
}

func isRuPhoneValid(s string) bool {
	base := stripPhoneExtension(s)
	if !hasBalancedParens(base) {
		return false
	}
	d := CleanDigits(base)
	return len(d) >= 10 && len(d) <= 11
}

func isCityPhoneValid(s string) bool {
	base := stripPhoneExtension(s)
	if !hasBalancedParens(base) {
		return false
	}
	return len(CleanDigits(base)) == 10
}

func isIntlOrPrefixedPhoneValid(s string) bool {
	base := stripPhoneExtension(s)
	if !hasBalancedParens(base) {
		return false
	}
	d := CleanDigits(base)
	trimmed := strings.TrimSpace(base)
	if strings.HasPrefix(trimmed, "+") {
		if strings.HasPrefix(d, "7") {
			return len(d) == 11
		}
		return len(d) >= 8 && len(d) <= 15
	}
	return len(d) >= 10 && len(d) <= 11
}

func isShortPhoneValid(s string) bool {
	base := stripPhoneExtension(s)
	d := CleanDigits(base)
	return len(d) >= 6 && len(d) <= 7
}

func isDateDMYValid(s string) bool {
	_, err := time.Parse("2.1.2006", s)
	return err == nil
}

func isDateDMY2Valid(s string) bool {
	_, err := time.Parse("02.01.06", s)
	return err == nil
}

func isDateDMY2ShortValid(s string) bool {
	_, err := time.Parse("2.1.06", s)
	return err == nil
}

func isDateDMYDashValid(s string) bool {
	_, err := time.Parse("2-1-2006", s)
	return err == nil
}

func isDateYearSuffixAfter(text string, end int) bool {
	if end >= len(text) {
		return false
	}
	loc := reDateYearSuffix.FindStringIndex(text[end:])
	if loc == nil {
		return false
	}
	return IsBoundaryAfter(text, end+loc[1])
}

func isDateContextValid(text string, start, end int, val string) bool {
	// Reject dotted version/section sequences such as "1.12.10.20" or "12.05.24.1".
	if len(val) > 0 && val[0] >= '0' && val[0] <= '9' && strings.Contains(val, ".") {
		if start > 0 && text[start-1] == '.' {
			return false
		}
		if end < len(text) && text[end] == '.' && end+1 < len(text) && text[end+1] >= '0' && text[end+1] <= '9' {
			return false
		}
	}
	// Reject dash-separated codes such as "12-05-2024-01".
	if len(val) > 0 && val[0] >= '0' && val[0] <= '9' && strings.Contains(val, "-") {
		if start > 0 && text[start-1] == '-' {
			return false
		}
		if end < len(text) && text[end] == '-' && end+1 < len(text) && text[end+1] >= '0' && text[end+1] <= '9' {
			return false
		}
	}
	return true
}
