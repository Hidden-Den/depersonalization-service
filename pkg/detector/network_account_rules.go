package detector

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Network identifier (IPv4, IPv6, MAC) and messenger/social account regular expressions and validators (M8).
var (
	reIPv4Base = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(\d{1,3}(?:\.\d{1,3}){3})`)
	reIPv6Cand = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_:])((?:[0-9a-fA-F]{1,4}:|:){2,}(?:(?:\d{1,3}\.){3}\d{1,3}|[0-9a-fA-F]{0,4})(?:%[a-zA-Z0-9._-]*[a-zA-Z0-9_-])?(?:/\d{1,3})?)`)

	reMACColon  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_:\-])((?:[0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2})`)
	reMACHyphen = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_:\-])((?:[0-9a-fA-F]{2}-){5}[0-9a-fA-F]{2})`)
	reMACCisco  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_.])((?:[0-9a-fA-F]{4}\.){2}[0-9a-fA-F]{4})`)

	// ReAccountAt matches @username handles (5-32 ASCII/digit/underscore chars).
	// Text matching requires an explicit cue word within 20 runes before '@'.
	ReAccountAt = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_.@])(@[a-zA-Z0-9_]{5,32})`)

	// ReAccountURL matches unambiguous messenger and social profile URLs without needing a cue word.
	ReAccountURL = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_./@])((?:https?://)?(?:www\.)?(?:(?:t\.me|telegram\.me)/[a-zA-Z0-9_]{3,64}|vk\.com/[a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)*|ok\.ru/profile/[a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)*|instagram\.com/[a-zA-Z0-9_]+(?:\.[a-zA-Z0-9_]+)*))`)

	reAccountSampleAt = regexp.MustCompile(`^@[a-zA-Z0-9_]{5,32}$`)
	reSimpleLogin     = regexp.MustCompile(`^[a-zA-Z0-9._-]{2,64}$`)
)

var ipv4RejectWords = map[string]bool{
	"версия": true, "версии": true, "версией": true, "версию": true, "версиях": true,
	"вер": true, "ver": true, "version": true,
	"build": true, "сборка": true, "сборки": true, "сборку": true,
	"v": true, "пункт": true, "подпункт": true, "раздел": true, "глава": true, "статья": true,
}

var ipv4AfterRejectWords = map[string]bool{
	"версия": true, "версии": true, "версией": true, "версию": true, "версиях": true,
	"вер": true, "ver": true, "version": true,
	"build": true, "сборка": true, "сборки": true, "сборку": true,
	"v": true,
}

var accountCueWords = map[string]bool{
	"telegram": true, "tg": true,
	"телеграм": true, "телеграма": true, "телеграме": true, "телеграму": true, "телеграмом": true, "телеграмах": true,
	"тг":  true,
	"ник": true, "ника": true, "нику": true, "ником": true, "нике": true, "ники": true,
	"никнейм": true, "никнейма": true, "никнейму": true, "никнеймом": true,
	"логин": true, "логина": true, "логину": true, "логином": true, "логине": true,
	"instagram": true, "инстаграм": true, "инстаграма": true, "инстаграме": true, "инстаграму": true, "инстаграмом": true,
	"vk": true, "вк": true, "вконтакте": true,
	"аккаунт": true, "аккаунта": true, "аккаунту": true, "аккаунтом": true,
	"мессенджер": true, "мессенджера": true, "мессенджере": true, "мессенджеру": true, "мессенджером": true,
	"мессенджеры": true, "мессенджеров": true, "мессенджерам": true, "мессенджерами": true, "мессенджерах": true,
	"профиль": true, "профиля": true,
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isHexByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isValidIPv4Octet(s string) bool {
	if len(s) == 0 || len(s) > 3 {
		return false
	}
	if len(s) > 1 && s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isASCIIDigit(s[i]) {
			return false
		}
	}
	n, err := strconv.Atoi(s)
	return err == nil && n >= 0 && n <= 255
}

func isValidCIDRMask(s string, maxMask int) bool {
	if len(s) == 0 || len(s) > 3 {
		return false
	}
	if len(s) > 1 && s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isASCIIDigit(s[i]) {
			return false
		}
	}
	n, err := strconv.Atoi(s)
	return err == nil && n >= 0 && n <= maxMask
}

func lastRunesBefore(text string, end, maxRunes int) (string, int) {
	pos := end
	count := 0
	for pos > 0 && count < maxRunes {
		_, size := utf8.DecodeLastRuneInString(text[:pos])
		if size <= 0 {
			break
		}
		pos -= size
		count++
	}
	return text[pos:end], pos
}

func hasVersionClauseBefore(text string, start int) bool {
	if start > 0 {
		prev := text[start-1]
		if prev == 'v' || prev == 'V' {
			return true
		}
		if prev == '.' && start >= 2 {
			p2 := text[start-2]
			if isASCIIDigit(p2) || p2 == 'v' || p2 == 'V' {
				return true
			}
		}
	}
	win, _ := lastRunesBefore(text, start, 35)
	// Restrict to the current clause so "IP 192.168.1.1, версия 1.2.3.4" does not bleed across clauses.
	if idx := strings.LastIndexAny(win, ",;\n\r"); idx >= 0 {
		win = win[idx+1:]
	}
	words := strings.FieldsFunc(strings.ToLower(win), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, w := range words {
		if ipv4RejectWords[w] {
			return true
		}
	}
	return false
}

func hasVersionWordImmediatelyAfter(text string, end int) bool {
	rest := text[end:]
	// Read up to 20 runes within the current clause.
	byteLen := 0
	runes := 0
	for byteLen < len(rest) && runes < 20 {
		r, size := utf8.DecodeRuneInString(rest[byteLen:])
		if r == ',' || r == ';' || r == '\n' || r == '\r' {
			break
		}
		byteLen += size
		runes++
	}
	words := strings.FieldsFunc(strings.ToLower(rest[:byteLen]), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return len(words) > 0 && ipv4AfterRejectWords[words[0]]
}

func isValidIPv4AddrOnly(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		if !isValidIPv4Octet(p) {
			return false
		}
	}
	return true
}

func findIPv4Indexes(text string) [][2]int {
	raw := reIPv4Base.FindAllStringSubmatchIndex(text, -1)
	spans := make([][2]int, 0, len(raw))
	for _, loc := range raw {
		start, end := loc[2], loc[3]
		if !isValidIPv4AddrOnly(text[start:end]) {
			continue
		}
		// Attach optional /prefix CIDR mask (0..32) unless followed by ".digit" (e.g. "1.1.1.1/10.0.0.1").
		if end+1 < len(text) && text[end] == '/' {
			mStart := end + 1
			mEnd := mStart
			for mEnd < len(text) && isASCIIDigit(text[mEnd]) && mEnd-mStart <= 3 {
				mEnd++
			}
			maskStr := text[mStart:mEnd]
			notDotDigit := !(mEnd < len(text) && text[mEnd] == '.' && mEnd+1 < len(text) && isASCIIDigit(text[mEnd+1]))
			if mEnd > mStart && mEnd-mStart <= 2 && notDotDigit && IsBoundaryAfter(text, mEnd) && isValidCIDRMask(maskStr, 32) {
				end = mEnd
			}
		}
		// Reject 5-part dotted numbers such as "1.2.3.4.5".
		if end < len(text) && text[end] == '.' && end+1 < len(text) && isASCIIDigit(text[end+1]) {
			continue
		}
		if !IsBoundaryAfter(text, end) {
			continue
		}
		if hasVersionClauseBefore(text, start) || hasVersionWordImmediatelyAfter(text, end) {
			continue
		}
		spans = append(spans, [2]int{start, end})
	}
	return spans
}

func isIPv6StringValid(s string) bool {
	addrPart := s
	if slash := strings.IndexByte(addrPart, '/'); slash >= 0 {
		mask := addrPart[slash+1:]
		addrPart = addrPart[:slash]
		if strings.Contains(addrPart, "%") || !isValidCIDRMask(mask, 128) {
			return false
		}
	}
	core := addrPart
	if pct := strings.IndexByte(core, '%'); pct >= 0 {
		if pct+1 >= len(core) {
			return false
		}
		core = core[:pct]
	}
	parts := strings.Split(core, ":")
	nonEmpty := 0
	for _, p := range parts {
		if p != "" {
			nonEmpty++
		}
	}
	if nonEmpty == 0 {
		return false
	}
	lastPart := parts[len(parts)-1]
	hasEmbeddedIPv4 := strings.Contains(lastPart, ".")
	if strings.Contains(core, "::") {
		if len(parts) < 3 {
			return false
		}
	} else if hasEmbeddedIPv4 {
		if len(parts) != 7 {
			return false
		}
	} else if len(parts) != 8 {
		return false
	}
	addr, err := netip.ParseAddr(addrPart)
	return err == nil && addr.Is6()
}

func findIPv6Indexes(text string) [][2]int {
	raw := reIPv6Cand.FindAllStringSubmatchIndex(text, -1)
	spans := make([][2]int, 0, len(raw))
	for _, loc := range raw {
		start, end := loc[2], loc[3]
		if end < len(text) && (text[end] == ':' || text[end] == '%') {
			continue
		}
		if isIPv6StringValid(text[start:end]) {
			spans = append(spans, [2]int{start, end})
		}
	}
	return spans
}

func findMACIndexes(text string) [][2]int {
	type macRule struct {
		re  *regexp.Regexp
		sep byte
	}
	rules := []macRule{
		{reMACColon, ':'},
		{reMACHyphen, '-'},
		{reMACCisco, '.'},
	}
	var spans [][2]int
	for _, rule := range rules {
		for _, loc := range rule.re.FindAllStringSubmatchIndex(text, -1) {
			start, end := loc[2], loc[3]
			if end+1 < len(text) && text[end] == rule.sep && isHexByte(text[end+1]) {
				continue
			}
			spans = append(spans, [2]int{start, end})
		}
	}
	return spans
}

func hasAccountCueBefore(text string, start int) bool {
	// Read up to 40 runes before '@' so cue words whose end lies within 20 runes of '@' match cleanly.
	win, winOffset := lastRunesBefore(text, start, 40)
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
		word := strings.ToLower(win[wStart:wEnd])
		if accountCueWords[word] {
			gapRunes := utf8.RuneCountInString(text[winOffset+wEnd : start])
			if gapRunes <= 20 {
				return true
			}
		}
		i = wEnd
	}
	return false
}

func findAccountAtIndexes(text string) [][2]int {
	raw := ReAccountAt.FindAllStringSubmatchIndex(text, -1)
	spans := make([][2]int, 0, len(raw))
	for _, loc := range raw {
		start, end := loc[2], loc[3]
		if hasAccountCueBefore(text, start) {
			spans = append(spans, [2]int{start, end})
		}
	}
	return spans
}

// IsNetIDSample reports whether the entire trimmed table cell represents an IPv4, IPv6, or MAC address.
func IsNetIDSample(s string) bool {
	if isIPv6StringValid(s) {
		return true
	}
	if slash := strings.IndexByte(s, '/'); slash >= 0 {
		addr, mask := s[:slash], s[slash+1:]
		if isValidIPv4AddrOnly(addr) && isValidCIDRMask(mask, 32) {
			return true
		}
	} else if isValidIPv4AddrOnly(s) {
		return true
	}
	return hasExactSpan(reMACColon, s) || hasExactSpan(reMACHyphen, s) || hasExactSpan(reMACCisco, s)
}

func hasExactSpan(re *regexp.Regexp, s string) bool {
	loc := re.FindStringSubmatchIndex(s)
	return loc != nil && loc[2] == 0 && loc[3] == len(s)
}

// IsAccountSample reports whether a table cell represents a @username handle or supported social/messenger URL.
func IsAccountSample(s string) bool {
	if reAccountSampleAt.MatchString(s) {
		return true
	}
	return hasExactSpan(ReAccountURL, s)
}

// IsSimpleLoginSample reports whether a non-email value inside a "Логин" column looks like a handle or plain username.
func IsSimpleLoginSample(s string) bool {
	if IsAccountSample(s) {
		return true
	}
	if !reSimpleLogin.MatchString(s) || strings.Contains(s, "@") {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') {
			return true
		}
	}
	return false
}
