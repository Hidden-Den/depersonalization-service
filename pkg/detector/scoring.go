package detector

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// DefaultThreshold is the minimum confidence score required for a candidate
// to be returned by FindTextMatches and FindTextMatchesWithOptions.
const DefaultThreshold = 0.5

// Candidate represents a raw PII match before thresholding and overlap resolution.
type Candidate struct {
	Start   int
	End     int
	Value   string
	Type    EntityType
	Score   float64
	Signals []string
}

// ContextWordSet lists positive and negative context clues for an EntityType,
// checked within a 40-rune window preceding a candidate on the same line.
type ContextWordSet struct {
	Positive []string
	Negative []string
}

var contextWords = map[EntityType]ContextWordSet{
	EntityPassport: {
		Positive: []string{"паспорт", "паспортн", "удостовер", "серия"},
		Negative: NonPIINumberExclusionWords,
	},
	EntityINN: {
		Positive: []string{"инн", "inn"},
		Negative: NonPIINumberExclusionWords,
	},
	EntitySNILS: {
		Positive: []string{"снилс", "snils"},
	},
	EntityOGRNIP: {
		Positive: []string{"огрнип", "ogrnip"},
	},
	EntityOMS: {
		Positive: []string{"омс", "полис", "oms"},
	},
	EntityIDDoc: {
		Positive: []string{"загранпаспорт", "водительск", "военный билет", "вид на жительство", "внж", "свидетельство о рождении"},
	},
	EntityVehicle: {
		Positive: []string{"vin", "вин", "госномер", "грз", "тс"},
	},
	EntityAccount: {
		Positive: []string{"telegram", "телеграм", "tg", "whatsapp", "ватсап", "vk", "вк", "skype", "instagram"},
	},
	EntitySpecial: {
		Positive: []string{"диагноз", "мкб", "заболевание", "болезнь", "заключение", "жалобы", "анамнез", "патология", "лечение", "осмотре"},
	},
	EntityPhone: {
		Positive: []string{"тел", "телефон", "моб", "факс", "сот", "phone", "tel"},
		Negative: NonPIINumberExclusionWords,
	},
	EntityDate: {
		Positive: []string{"родился", "родилась", "дата рождения", "д.р.", "г.р.", "род."},
	},
	EntityCard: {
		Positive: []string{"карта", "р/с", "расчетный счет", "лицевой счет", "корр. счет"},
	},
}

var (
	reINNPosCue            = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(инн|inn)(?:$|[^\p{L}\p{N}_])`)
	rePassportPosCue       = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(паспорт[а-я]*|удостовер[а-я]*|сери[яию]|выдан[а-я]*)(?:$|[^\p{L}\p{N}_])`)
	rePhonePosCue          = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(тел(?:ефон)?|моб(?:ильный)?|факс|сот(?:овый)?|phone|tel)(?:$|[^\p{L}\p{N}_])`)
	reDatePosCue           = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_])(родился|родилась|дата[ \t]+рождения|д\.р\.|г\.р\.|род\.)`)
	reAdjacentExclTail     = regexp.MustCompile(`^(?:[ \t:№]+|(?:[ \t:№]*номер(?:[ \t:№]+|$)))*$`)
	reAdjacentExclPhoneNum = regexp.MustCompile(`(?:№|(?:^|[^\p{L}\p{N}_])номер(?:$|[^\p{L}\p{N}_]))`)
)

type scoredCandidate struct {
	Start       int
	End         int
	Value       string
	Type        EntityType
	Score       float64
	ruleSig     string
	posCtx      string
	negCtx      string
	hasChecksum bool
	dictName    bool
	dictSur     bool
	ambigSur    bool
}

func clampScore(s float64) float64 {
	if s < 0 {
		return 0
	}
	if s > 1 {
		return 1
	}
	return math.Round(s*1000) / 1000
}

func (c scoredCandidate) toPublicCandidate() Candidate {
	sigs := make([]string, 0, 5)
	if c.ruleSig != "" {
		sigs = append(sigs, c.ruleSig)
	}
	if c.hasChecksum {
		sigs = append(sigs, "checksum:ok")
	}
	if c.posCtx != "" {
		sigs = append(sigs, "ctx+:"+c.posCtx)
	}
	if c.negCtx != "" {
		sigs = append(sigs, "ctx-:"+c.negCtx)
	}
	if c.dictName {
		sigs = append(sigs, "dict:name")
	}
	if c.dictSur {
		sigs = append(sigs, "dict:surname")
	}
	if c.ambigSur {
		sigs = append(sigs, "ambiguous")
	}
	return Candidate{
		Start:   c.Start,
		End:     c.End,
		Value:   c.Value,
		Type:    c.Type,
		Score:   c.Score,
		Signals: sigs,
	}
}

// sameLineWindowBefore returns up to maxRunes immediately preceding start on the same line, normalized.
func sameLineWindowBefore(text string, start, maxRunes int) string {
	pos := start
	runes := 0
	for pos > 0 && runes < maxRunes {
		r, size := utf8.DecodeLastRuneInString(text[:pos])
		if r == '\n' || r == '\r' {
			break
		}
		pos -= size
		runes++
	}
	if pos == start {
		return ""
	}
	return normalizeYo(text[pos:start])
}

func matchContextWordBefore(win string, re *regexp.Regexp, group, maxRunesAfter int) string {
	if win == "" {
		return ""
	}
	locs := re.FindAllStringSubmatchIndex(win, -1)
	for i := len(locs) - 1; i >= 0; i-- {
		loc := locs[i]
		s, e := loc[0], loc[1]
		if group*2+1 < len(loc) && loc[group*2] >= 0 {
			s, e = loc[group*2], loc[group*2+1]
		}
		if utf8.RuneCountInString(win[s:]) <= maxRunesAfter {
			return strings.TrimSpace(win[s:e])
		}
	}
	return ""
}

func isPhoneNumberRequiredExclusionWord(word string) bool {
	if strings.HasPrefix(word, "счет-фактур") {
		return false
	}
	return strings.HasPrefix(word, "заявк") ||
		strings.HasPrefix(word, "заказ") ||
		strings.HasPrefix(word, "счет") ||
		strings.HasPrefix(word, "тикет")
}

func matchAdjacentExclusionBefore(win string, entityType EntityType) string {
	if win == "" {
		return ""
	}
	locs := reNonPIINumberExclusion.FindAllStringSubmatchIndex(win, -1)
	if len(locs) == 0 {
		return ""
	}
	loc := locs[len(locs)-1]
	s, e := loc[0], loc[1]
	if len(loc) >= 4 && loc[2] >= 0 {
		s, e = loc[2], loc[3]
	}
	word := strings.TrimSpace(win[s:e])
	tail := win[e:]
	if !reAdjacentExclTail.MatchString(tail) {
		return ""
	}
	if entityType == EntityPhone && isPhoneNumberRequiredExclusionWord(word) {
		if !reAdjacentExclPhoneNum.MatchString(tail) {
			return ""
		}
	}
	return word
}

func evaluateContextForEntity(t EntityType, text string, start int) (posCtx, negCtx string) {
	win := sameLineWindowBefore(text, start, 60)
	if win == "" {
		return "", ""
	}
	switch t {
	case EntityPassport:
		posCtx = matchContextWordBefore(win, rePassportPosCue, 1, 40)
		negCtx = matchAdjacentExclusionBefore(win, t)
	case EntityINN:
		posCtx = matchContextWordBefore(win, reINNPosCue, 1, 40)
		negCtx = matchAdjacentExclusionBefore(win, t)
	case EntityPhone:
		posCtx = matchContextWordBefore(win, rePhonePosCue, 1, 40)
		negCtx = matchAdjacentExclusionBefore(win, t)
	case EntityDate:
		posCtx = matchContextWordBefore(win, reDatePosCue, 1, 40)
	default:
		if cw, ok := contextWords[t]; ok {
			for _, w := range cw.Positive {
				normW := normalizeYo(w)
				if idx := strings.LastIndex(win, normW); idx >= 0 && utf8.RuneCountInString(win[idx:]) <= 40 {
					posCtx = normW
					break
				}
			}
			for _, w := range cw.Negative {
				normW := normalizeYo(w)
				if idx := strings.LastIndex(win, normW); idx >= 0 && utf8.RuneCountInString(win[idx:]) <= 40 {
					negCtx = normW
					break
				}
			}
		}
	}
	return posCtx, negCtx
}

type intervalNode struct {
	start, end int
	prio       uint64
	left       *intervalNode
	right      *intervalNode
}

type intervalTreap struct {
	root  *intervalNode
	state uint64
}

func newIntervalTreap() *intervalTreap {
	return &intervalTreap{state: 0x9e3779b97f4a7c15}
}

func (t *intervalTreap) nextPrio() uint64 {
	x := t.state
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	t.state = x
	return x
}

func (t *intervalTreap) overlaps(start, end int) bool {
	n := t.root
	for n != nil {
		if end <= n.start {
			n = n.left
		} else if start >= n.end {
			n = n.right
		} else {
			return true
		}
	}
	return false
}

func rotateRight(y *intervalNode) *intervalNode {
	x := y.left
	y.left = x.right
	x.right = y
	return x
}

func rotateLeft(x *intervalNode) *intervalNode {
	y := x.right
	x.right = y.left
	y.left = x
	return y
}

func insertIntervalNode(root *intervalNode, start, end int, prio uint64) *intervalNode {
	if root == nil {
		return &intervalNode{start: start, end: end, prio: prio}
	}
	if start < root.start {
		root.left = insertIntervalNode(root.left, start, end, prio)
		if root.left.prio < root.prio {
			root = rotateRight(root)
		}
	} else {
		root.right = insertIntervalNode(root.right, start, end, prio)
		if root.right.prio < root.prio {
			root = rotateLeft(root)
		}
	}
	return root
}

func (t *intervalTreap) insert(start, end int) {
	t.root = insertIntervalNode(t.root, start, end, t.nextPrio())
}

func resolveCandidateOverlaps(cands []scoredCandidate) []scoredCandidate {
	if len(cands) <= 1 {
		return cands
	}
	// Sweep sorted by Start asc to partition into disjoint overlap clusters in O(N log N).
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].Start != cands[j].Start {
			return cands[i].Start < cands[j].Start
		}
		return cands[i].End > cands[j].End
	})

	out := make([]scoredCandidate, 0, len(cands))
	clusterStart := 0
	clusterMaxEnd := cands[0].End

	flushCluster := func(endIdx int) {
		n := endIdx - clusterStart
		if n == 1 {
			out = append(out, cands[clusterStart])
			return
		}
		cluster := cands[clusterStart:endIdx]
		sort.SliceStable(cluster, func(i, j int) bool {
			if cluster[i].Score != cluster[j].Score {
				return cluster[i].Score > cluster[j].Score
			}
			li := cluster[i].End - cluster[i].Start
			lj := cluster[j].End - cluster[j].Start
			if li != lj {
				return li > lj
			}
			pi := entityPriority(cluster[i].Type)
			pj := entityPriority(cluster[j].Type)
			if pi != pj {
				return pi < pj
			}
			return cluster[i].Start < cluster[j].Start
		})
		pickedStart := len(out)
		treap := newIntervalTreap()
		for _, cand := range cluster {
			if !treap.overlaps(cand.Start, cand.End) {
				treap.insert(cand.Start, cand.End)
				out = append(out, cand)
			}
		}
		if len(out)-pickedStart > 1 {
			picked := out[pickedStart:]
			sort.Slice(picked, func(i, j int) bool {
				return picked[i].Start < picked[j].Start
			})
		}
	}

	for i := 1; i < len(cands); i++ {
		if cands[i].Start >= clusterMaxEnd {
			flushCluster(i)
			clusterStart = i
			clusterMaxEnd = cands[i].End
		} else if cands[i].End > clusterMaxEnd {
			clusterMaxEnd = cands[i].End
		}
	}
	flushCluster(len(cands))
	return out
}

func analyzeFIOCandidateSignals(val string) (dictName, dictSur, ambigSur bool) {
	var dualCount int
	var hasExclusiveAmbig bool
	for _, p := range strings.Fields(val) {
		clean := strings.Trim(p, ".,:;!?\"'()[]{}")
		if clean == "" || strings.Contains(clean, ".") {
			continue
		}
		if hasAllCapsCyrillicWord(clean) || isLowercaseCyrillicWord(clean) {
			clean = titleCaseCyrillicText(clean)
		}
		isName := IsFirstNameForm(clean)
		isSur := IsDictSurnameForm(clean)
		isAmb := !isSur && IsAmbiguousSurnameForm(clean)
		switch {
		case isName && isSur:
			dualCount++
		case isName:
			dictName = true
		case isSur:
			dictSur = true
		case isAmb:
			hasExclusiveAmbig = true
		}
	}
	for i := 0; i < dualCount; i++ {
		if !dictSur && dictName {
			dictSur = true
		} else if !dictName && dictSur {
			dictName = true
		} else if !dictName {
			dictName = true
		} else {
			dictSur = true
		}
	}
	if hasExclusiveAmbig && !dictSur {
		ambigSur = true
	}
	return dictName, dictSur, ambigSur
}

// FindTextCandidates returns all raw PII candidates with confidence scores and signal breakdowns,
// including candidates below DefaultThreshold, for testing and diagnostics.
func FindTextCandidates(text string, disabled map[string]bool) []Candidate {
	raw := findScoredCandidates(text, disabled, true)
	if len(raw) == 0 {
		return nil
	}
	out := make([]Candidate, len(raw))
	for i, c := range raw {
		out[i] = c.toPublicCandidate()
	}
	return out
}
