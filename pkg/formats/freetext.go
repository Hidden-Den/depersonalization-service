package formats

import (
	"sort"
	"strconv"
	"strings"
	"unicode"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

const (
	freeTextMinWords = 4
	freeTextMinShare = 0.6
)

var freeTextHeaderStems = []string{
	"коммент", "описан", "примечан", "пояснен", "обращен",
	"сообщен", "жалоб", "текст", "суть", "заметк",
	"comment", "descr", "note", "remark", "message",
}

var freeTextServiceShortStems = []string{
	"дат", "ном", "кол", "вид", "ид", "id", "num",
}

var freeTextServicePrefixStems = []string{
	"дата", "время", "номер", "код", "тип", "статус", "канал",
	"категори", "количеств", "сумм", "приоритет", "срок",
	"date", "time", "number", "status", "type", "code", "category", "count", "priority",
}

// TokenPair represents a generated semantic token and the original PII fragment it replaced.
type TokenPair struct {
	Token    string
	Original string
}

// IsFreeTextHeader reports whether a column header indicates a free-text column
// (comments, descriptions, notes, complaints, etc.).
func IsFreeTextHeader(header string) bool {
	if isCompetencySentence(header) {
		return false
	}
	if isFreeTextHeaderExact(header) {
		return true
	}
	if idx := strings.LastIndex(header, " / "); idx != -1 {
		leaf := strings.TrimSpace(header[idx+3:])
		if leaf != "" && isFreeTextHeaderExact(leaf) {
			return true
		}
	}
	return false
}

func isFreeTextHeaderExact(header string) bool {
	lower := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(header, "\ufeff")))
	if lower == "" || isCompetencySentence(lower) || strings.Contains(lower, "№") {
		return false
	}
	fields := strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, w := range fields {
		for _, short := range freeTextServiceShortStems {
			if w == short {
				return false
			}
		}
		for _, prefix := range freeTextServicePrefixStems {
			if strings.HasPrefix(w, prefix) {
				return false
			}
		}
	}
	if strings.Contains(lower, "доп. информ") ||
		strings.Contains(lower, "доп информ") ||
		strings.Contains(lower, "дополнительн информ") {
		return true
	}
	for _, w := range fields {
		for _, stem := range freeTextHeaderStems {
			if strings.HasPrefix(w, stem) {
				return true
			}
		}
	}
	return false
}

func isFreeTextByContent(samples []string) bool {
	if len(samples) == 0 {
		return false
	}
	nonEmpty := 0
	longCount := 0
	hasPII := false
	for _, s := range samples {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		nonEmpty++
		if len(strings.Fields(v)) >= freeTextMinWords {
			longCount++
		}
		if !hasPII && len(detector.FindTextMatches(v)) > 0 {
			hasPII = true
		}
	}
	if nonEmpty == 0 || !hasPII {
		return false
	}
	return float64(longCount)/float64(nonEmpty) >= freeTextMinShare
}

// ProcessFreeTextCell replaces only detected PII fragments inside val with semantic tokens
// from ts, preserving surrounding non-PII text and existing bracketed tokens.
// Returns the transformed string and unique TokenPair entries in order of appearance.
func ProcessFreeTextCell(ts *anonymizer.TokenSession, val string) (string, []TokenPair) {
	if ts == nil || strings.TrimSpace(val) == "" {
		return val, nil
	}

	matches := detector.FindTextMatches(val)
	if len(matches) == 0 {
		return val, nil
	}

	existingTokens := reBracketedTokenInText.FindAllStringIndex(val, -1)

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Start != matches[j].Start {
			return matches[i].Start < matches[j].Start
		}
		return matches[i].End > matches[j].End
	})

	type replacement struct {
		start int
		end   int
		token string
	}

	var reps []replacement
	var pairs []TokenPair
	seenTokens := make(map[string]bool)
	prevEnd := 0

	for _, m := range matches {
		if m.Start < 0 || m.End > len(val) || m.Start >= m.End {
			continue
		}
		if m.Start < prevEnd {
			continue
		}
		overlapsToken := false
		for _, tok := range existingTokens {
			if m.Start < tok[1] && m.End > tok[0] {
				overlapsToken = true
				break
			}
		}
		if overlapsToken {
			continue
		}

		tokenType := EntityTypeToTokenType(string(m.EntityType))
		token := ts.GenerateToken(tokenType, m.Value)
		reps = append(reps, replacement{
			start: m.Start,
			end:   m.End,
			token: token,
		})
		if !seenTokens[token] {
			seenTokens[token] = true
			pairs = append(pairs, TokenPair{
				Token:    token,
				Original: m.Value,
			})
		}
		prevEnd = m.End
	}

	if len(reps) == 0 {
		return val, nil
	}

	result := val
	for i := len(reps) - 1; i >= 0; i-- {
		r := reps[i]
		result = result[:r.start] + r.token + result[r.end:]
	}
	return result, pairs
}

// ApplyCell applies the semantic-token strategy to a single cell value according to colType
// and records the resulting token mappings into dm (if non-nil).
// For ColFreeText, only individual PII pairs are written to dm, never the entire cell.
func ApplyCell(ts *anonymizer.TokenSession, colType ColumnType, val string, dm *depmap.DepMap) (newVal string, changed bool) {
	if strings.TrimSpace(val) == "" || colType == ColUnknown || ts == nil {
		return val, false
	}

	if colType == ColFreeText {
		res, pairs := ProcessFreeTextCell(ts, val)
		if len(pairs) == 0 {
			return val, false
		}
		if dm != nil {
			for _, p := range pairs {
				dm.Put(p.Token, p.Original)
			}
		}
		return res, true
	}

	tokenType, ok := ColumnTypeToTokenType(colType)
	if !ok {
		return val, false
	}
	token := ts.GenerateToken(tokenType, val)
	if dm != nil {
		dm.Put(token, val)
	}
	return token, true
}

// ApplyColumnModes applies per-sheet manual column mode overrides ("free_text", "off", "auto")
// from options["column_modes_by_sheet"] onto colTypes in place. Column indices are 1-based.
func ApplyColumnModes(sheetName string, colTypes []ColumnType, options map[string]interface{}) {
	if options == nil || len(colTypes) == 0 {
		return
	}
	raw, ok := options["column_modes_by_sheet"]
	if !ok || raw == nil {
		return
	}

	modes := extractSheetColumnModes(sheetName, raw)
	if len(modes) == 0 {
		return
	}

	for colIdx, mode := range modes {
		idx := colIdx - 1
		if idx < 0 || idx >= len(colTypes) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(mode)) {
		case "free_text":
			colTypes[idx] = ColFreeText
		case "off":
			colTypes[idx] = ColUnknown
		}
	}
}

func extractSheetColumnModes(sheetName string, raw interface{}) map[int]string {
	switch m := raw.(type) {
	case map[string]map[int]string:
		return m[sheetName]
	case map[string]map[string]string:
		sheetMap, ok := m[sheetName]
		if !ok {
			return nil
		}
		out := make(map[int]string, len(sheetMap))
		for k, v := range sheetMap {
			if idx, err := strconv.Atoi(strings.TrimSpace(k)); err == nil {
				out[idx] = v
			}
		}
		return out
	case map[string]interface{}:
		sheetVal, ok := m[sheetName]
		if !ok || sheetVal == nil {
			return nil
		}
		switch sm := sheetVal.(type) {
		case map[int]string:
			return sm
		case map[string]string:
			out := make(map[int]string, len(sm))
			for k, v := range sm {
				if idx, err := strconv.Atoi(strings.TrimSpace(k)); err == nil {
					out[idx] = v
				}
			}
			return out
		case map[string]interface{}:
			out := make(map[int]string, len(sm))
			for k, v := range sm {
				if vs, ok := v.(string); ok {
					if idx, err := strconv.Atoi(strings.TrimSpace(k)); err == nil {
						out[idx] = vs
					}
				}
			}
			return out
		}
	}
	return nil
}
