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

func nonSpaceRuneCount(s string) int {
	n := 0
	for _, r := range s {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}

func normalizeEntityCategory(et detector.EntityType) detector.EntityType {
	return detector.EntityType(NormalizeCategoryKey(string(et)))
}

func entityTypeToColumnType(et detector.EntityType) ColumnType {
	switch normalizeEntityCategory(et) {
	case detector.EntityFIO:
		return ColFIO
	case detector.EntityPhone:
		return ColPhone
	case detector.EntityEmail:
		return ColEmail
	case detector.EntitySNILS:
		return ColSNILS
	case detector.EntityINN:
		return ColINN
	case detector.EntityPassport:
		return ColPassport
	case detector.EntityCard:
		return ColCard
	case detector.EntityAddress:
		return ColAddress
	case detector.EntityDate:
		return ColDate
	case detector.EntityEmployeeID, "TABEL":
		return ColEmployeeID
	case detector.EntityGrade:
		return ColGrade
	case detector.EntityOMS:
		return ColOMS
	case detector.EntityIDDoc:
		return ColIDDoc
	case detector.EntityOGRNIP:
		return ColOGRNIP
	case detector.EntityVehicle:
		return ColVehicle
	case detector.EntityNetID:
		return ColNetID
	case detector.EntityAccount:
		return ColAccount
	case detector.EntitySpecial:
		return ColSpecial
	default:
		return ColUnknown
	}
}

// mixedValueMaxWords is the longest cell, in words, still treated as a labelled
// value ("тел 89000000001") rather than prose when classifying mixed columns.
const mixedValueMaxWords = 4

// detectFallbackColumnType runs as a safety pass for columns still classified as
// ColUnknown after structured sample checks and header rules. Using detector.FindTextMatches
// on sample cells it upgrades a column whose PII-bearing cells (>=50%, or >=3) are one
// category, each covering >=80% of the cell, to that structured ColumnType. A column of
// short values of 2+ categories (>=80% of cells) is handled cell by cell as ColFreeText.
// Anything else, prose with scattered PII included, stays ColUnknown: free-text search
// in such columns is switched on by the user.
func detectFallbackColumnType(samples []string) ColumnType {
	if len(samples) == 0 {
		return ColUnknown
	}
	nonEmpty := 0
	hitCount := 0
	allSingleCovered80 := true
	allHitsShortValues := true
	categories := make(map[detector.EntityType]int)
	categoryCells := make(map[detector.EntityType]int)

	sampleIdx := detector.NewPersonIndex()
	for _, s := range samples {
		if strings.TrimSpace(s) != "" {
			sampleIdx.AddText(s)
		}
	}

	for _, s := range samples {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		nonEmpty++

		matches := detector.FindTextMatchesInContext(v, nil, sampleIdx)
		if len(matches) == 0 {
			continue
		}
		hitCount++
		seenInCell := make(map[detector.EntityType]bool)
		for _, m := range matches {
			cat := normalizeEntityCategory(m.EntityType)
			categories[cat]++
			if !seenInCell[cat] {
				seenInCell[cat] = true
				categoryCells[cat]++
			}
		}
		covered := len(matches) == 1 && nonSpaceRuneCount(matches[0].Value)*5 >= nonSpaceRuneCount(v)*4
		if !covered {
			allSingleCovered80 = false
			if len(strings.Fields(v)) > mixedValueMaxWords {
				allHitsShortValues = false
			}
		}
	}

	if nonEmpty == 0 || hitCount == 0 {
		return ColUnknown
	}
	significantCategories := 0
	for _, cellCount := range categoryCells {
		if cellCount*5 >= nonEmpty {
			significantCategories++
		}
	}
	if significantCategories >= 2 {
		// A column of short values where each cell is one whole PII value of a
		// different kind (e.g. "Контакты" with phones and e-mails) is still a data
		// column: it is handled cell by cell. Prose with scattered PII is left to the
		// user, who can switch the column to free-text search in the preview.
		if allHitsShortValues && hitCount*5 >= nonEmpty*4 {
			return ColFreeText
		}
		return ColUnknown
	}
	if hitCount*2 < nonEmpty && hitCount < 3 {
		return ColUnknown
	}
	if len(categories) == 1 && allSingleCovered80 && hitCount*2 >= nonEmpty {
		for cat := range categories {
			if ct := entityTypeToColumnType(cat); ct != ColUnknown {
				return ct
			}
		}
	}
	return ColUnknown
}

// ProcessFreeTextCell replaces only detected PII fragments inside val with semantic tokens
// from ts, preserving surrounding non-PII text and existing bracketed tokens.
// Returns the transformed string and unique TokenPair entries in order of appearance.
func ProcessFreeTextCell(ts *anonymizer.TokenSession, val string) (string, []TokenPair) {
	return ProcessFreeTextCellExcluding(ts, val, nil)
}

// FindDocumentTextMatches finds personal data in a line or paragraph of a text document
// (.txt, .docx, .odt, .pdf): the detector's rules plus the text rules of this package,
// without the categories switched off in disabled. Matches are sorted and do not overlap.
func FindDocumentTextMatches(text string, disabled map[string]bool, idx *detector.PersonIndex) []detector.TextMatch {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return refineTextMatches(text, detector.FindTextMatchesInContext(text, disabled, idx), disabled, idx)
}

// refineTextMatches adds to the detector's matches what it misses in written text (names
// with homoglyphs, underscores or in lowercase, addresses without a street marker, the
// city and building parts around an address) and drops organizations' numbers. The result
// is sorted by start, longer first, without overlaps.
func refineTextMatches(val string, matches []detector.TextMatch, disabled map[string]bool, idx *detector.PersonIndex) []detector.TextMatch {
	matches = addNormalizedNameMatches(val, matches, idx)
	matches = dropOrganizationNumbers(matches)
	matches = addBareStreetMatches(val, matches)
	matches = extendAddressMatches(val, matches)
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Start != matches[j].Start {
			return matches[i].Start < matches[j].Start
		}
		return matches[i].End > matches[j].End
	})
	out := matches[:0]
	prevEnd := 0
	for _, m := range matches {
		if m.Start < prevEnd || detector.IsEntityTypeDisabled(disabled, m.EntityType) {
			continue
		}
		out = append(out, m)
		prevEnd = m.End
	}
	return out
}

// FindFreeTextMatches detects PII fragments inside free-text val, filtering overlaps
// and existing bracketed tokens so counting and replacement operate on the exact same spans.
func FindFreeTextMatches(val string) []detector.TextMatch {
	return FindFreeTextMatchesInContext(val, nil)
}

// FindFreeTextMatchesInContext detects PII fragments inside free-text val using idx for
// cross-cell person coreference, filtering overlaps and existing bracketed tokens.
func FindFreeTextMatchesInContext(val string, idx *detector.PersonIndex) []detector.TextMatch {
	if strings.TrimSpace(val) == "" {
		return nil
	}
	matches := refineTextMatches(val, detector.FindTextMatchesInContext(val, nil, idx), nil, idx)
	if len(matches) == 0 {
		return nil
	}

	existingTokens := reIssuedTokenInText.FindAllStringIndex(val, -1)

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Start != matches[j].Start {
			return matches[i].Start < matches[j].Start
		}
		return matches[i].End > matches[j].End
	})

	var accepted []detector.TextMatch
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
		accepted = append(accepted, m)
		prevEnd = m.End
	}
	return accepted
}

// ProcessFreeTextCellExcluding replaces detected PII fragments inside val with semantic tokens
// from ts, except fragments whose normalized category key is present in excluded.
// Filtering happens after FindTextMatches so weaker rules cannot partially capture excluded spans.
func ProcessFreeTextCellExcluding(ts *anonymizer.TokenSession, val string, excluded map[string]bool) (string, []TokenPair) {
	return ProcessFreeTextCellInContext(ts, val, excluded, nil)
}

// ProcessFreeTextCellInContext replaces detected PII fragments inside val using idx for person coreference.
func ProcessFreeTextCellInContext(ts *anonymizer.TokenSession, val string, excluded map[string]bool, idx *detector.PersonIndex) (string, []TokenPair) {
	if ts == nil || strings.TrimSpace(val) == "" {
		return val, nil
	}

	matches := FindFreeTextMatchesInContext(val, idx)
	if len(matches) == 0 {
		return val, nil
	}

	var normExcluded map[string]bool
	if len(excluded) > 0 {
		normExcluded = make(map[string]bool, len(excluded))
		for k, v := range excluded {
			if v {
				if nk := NormalizeCategoryKey(k); nk != "" {
					normExcluded[nk] = true
				}
			}
		}
	}

	type replacement struct {
		start int
		end   int
		token string
	}

	var reps []replacement
	var pairs []TokenPair
	seenTokens := make(map[string]bool)

	for _, m := range matches {
		if len(normExcluded) > 0 && normExcluded[NormalizeCategoryKey(string(m.EntityType))] {
			continue
		}

		tokenType := TokenTypeForMatch(string(m.EntityType), m.Value)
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
	return ApplyCellExcluding(ts, colType, val, dm, nil)
}

// ApplyCellExcluding applies the semantic-token strategy to a single cell value,
// honoring excluded category keys when colType is ColFreeText (ignored for other column types).
func ApplyCellExcluding(ts *anonymizer.TokenSession, colType ColumnType, val string, dm *depmap.DepMap, excluded map[string]bool) (newVal string, changed bool) {
	return ApplyCellExcludingInContext(ts, colType, val, dm, excluded, nil)
}

// ApplyCellExcludingInContext applies the semantic-token strategy using idx for free-text person coreference.
func ApplyCellExcludingInContext(ts *anonymizer.TokenSession, colType ColumnType, val string, dm *depmap.DepMap, excluded map[string]bool, idx *detector.PersonIndex) (newVal string, changed bool) {
	if strings.TrimSpace(val) == "" || colType == ColUnknown || ts == nil {
		return val, false
	}

	if colType == ColOrgName {
		return replaceEntrepreneurNames(ts, val, dm)
	}

	// A 10-digit INN belongs only to an organization, which is not personal data;
	// 12 digits (a person, sole proprietor or self-employed) are always hidden.
	if colType == ColINN && isLegalEntityINN(val) {
		return val, false
	}
	// A 20-digit account in a card column is labelled as an account, not a card.
	if colType == ColCard && isBankAccountNumber(val) {
		colType = ColBankAccount
	}

	if colType == ColFreeText {
		res, pairs := ProcessFreeTextCellInContext(ts, val, excluded, idx)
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

// NormalizeCategoryKey normalizes a detector entity type string to its canonical uppercase
// category key, merging synonyms: BIRTHDAY -> DATE, CARD -> BANK_CARD.
func NormalizeCategoryKey(entityType string) string {
	s := strings.ToUpper(strings.TrimSpace(entityType))
	switch s {
	case string(detector.EntityBirthday):
		return string(detector.EntityDate)
	case "CARD":
		return string(detector.EntityCard)
	default:
		return s
	}
}

// addCategoryWithSynonyms adds entityType and any synonymous detector entity keys into dst.
func addCategoryWithSynonyms(dst map[string]bool, entityType string) {
	canonical := NormalizeCategoryKey(entityType)
	if canonical == "" {
		return
	}
	dst[canonical] = true
	switch canonical {
	case string(detector.EntityDate):
		dst[string(detector.EntityBirthday)] = true
	case string(detector.EntityCard):
		dst["CARD"] = true
	}
}

// FreeTextExclusions parses options["free_text_exclusions_by_sheet"] for sheetName
// into a map of 1-based column index -> normalized excluded category set.
func FreeTextExclusions(sheetName string, options map[string]interface{}) map[int]map[string]bool {
	if options == nil {
		return nil
	}
	raw, ok := options["free_text_exclusions_by_sheet"]
	if !ok || raw == nil {
		return nil
	}

	colLists := extractSheetExclusions(sheetName, raw)
	if len(colLists) == 0 {
		return nil
	}

	out := make(map[int]map[string]bool, len(colLists))
	for colIdx, cats := range colLists {
		if len(cats) == 0 {
			continue
		}
		set := make(map[string]bool, len(cats))
		for _, c := range cats {
			if nk := NormalizeCategoryKey(c); nk != "" {
				set[nk] = true
			}
		}
		if len(set) > 0 {
			out[colIdx] = set
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func extractSheetExclusions(sheetName string, raw interface{}) map[int][]string {
	switch m := raw.(type) {
	case map[string]map[int][]string:
		return m[sheetName]
	case map[string]map[string][]string:
		sheetMap, ok := m[sheetName]
		if !ok {
			return nil
		}
		out := make(map[int][]string, len(sheetMap))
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
		case map[int][]string:
			return sm
		case map[string][]string:
			out := make(map[int][]string, len(sm))
			for k, v := range sm {
				if idx, err := strconv.Atoi(strings.TrimSpace(k)); err == nil {
					out[idx] = v
				}
			}
			return out
		case map[string]interface{}:
			out := make(map[int][]string, len(sm))
			for k, v := range sm {
				idx, err := strconv.Atoi(strings.TrimSpace(k))
				if err != nil {
					continue
				}
				switch list := v.(type) {
				case []string:
					out[idx] = list
				case []interface{}:
					strs := make([]string, 0, len(list))
					for _, itm := range list {
						if s, ok := itm.(string); ok {
							strs = append(strs, s)
						}
					}
					out[idx] = strs
				}
			}
			return out
		}
	}
	return nil
}

// ApplyColumnModes applies per-sheet manual column mode overrides ("free_text", "hide", "off", "auto")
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
		case ColumnModeFreeText:
			colTypes[idx] = ColFreeText
		case ColumnModeHide:
			colTypes[idx] = ColHidden
		case ColumnModeOff:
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

// SheetNeedsPersonIndex reports whether any enabled free-text column may need FIO coreference
// (i.e. at least one enabled ColFreeText column exists and does not explicitly exclude FIO,
// and FIO is not globally disabled in options).
func SheetNeedsPersonIndex(colTypes []ColumnType, disabledMap map[int]bool, exclusions map[int]map[string]bool, options map[string]interface{}) bool {
	if options != nil && getDisabledEntityTypes(options)["FIO"] {
		return false
	}
	for i, ct := range colTypes {
		col1Based := i + 1
		if (disabledMap != nil && disabledMap[col1Based]) || ct != ColFreeText {
			continue
		}
		if exclusions != nil {
			if colExcl := exclusions[col1Based]; colExcl != nil && (colExcl["FIO"] || colExcl["fio"]) {
				continue
			}
		}
		return true
	}
	return false
}

// IndexSheetRow populates idx from a single data row's FIO, LAST_NAME, and FREE_TEXT columns.
func IndexSheetRow(idx *detector.PersonIndex, colTypes []ColumnType, disabledMap map[int]bool, row []string) {
	if idx == nil {
		return
	}
	for i, val := range row {
		if i >= len(colTypes) || (disabledMap != nil && disabledMap[i+1]) {
			continue
		}
		if strings.TrimSpace(val) == "" {
			continue
		}
		switch colTypes[i] {
		case ColFIO:
			idx.AddColumnValue(detector.EntityFIO, val)
		case ColLastName:
			idx.AddColumnValue(detector.EntityLastName, val)
		case ColFreeText:
			idx.AddText(val)
		}
	}
}

// BuildSheetPersonIndex builds a sheet-wide PersonIndex over buffered rows
// if any enabled free-text column needs it. Returns nil otherwise.
func BuildSheetPersonIndex(colTypes []ColumnType, disabledMap map[int]bool, exclusions map[int]map[string]bool, options map[string]interface{}, rows [][]string) *detector.PersonIndex {
	if !SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, options) {
		return nil
	}
	idx := detector.NewPersonIndex()
	for _, row := range rows {
		IndexSheetRow(idx, colTypes, disabledMap, row)
	}
	return idx
}

// AnonymizeLeadingRow replaces PII in a row above the table data, in place. Such rows are a
// report title or a note ("Ответственный: Сидоров П.А., тел. …"), the header itself, or a data
// row taken for the header when the table has none. They are written out with the file, so
// every cell is searched as free text, whatever its column: column settings describe the data
// below. Labels such as "ФИО" or "Телефон" contain no PII and stay as they are.
func AnonymizeLeadingRow(ts *anonymizer.TokenSession, row []string, dm *depmap.DepMap, idx *detector.PersonIndex) {
	for i, v := range row {
		if newVal, changed := anonymizeLoneNameCell(ts, v, dm); changed {
			row[i] = newVal
			continue
		}
		if newVal, changed := ApplyCellExcludingInContext(ts, ColFreeText, v, dm, nil, idx); changed {
			row[i] = newVal
		}
	}
}
