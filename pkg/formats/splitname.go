package formats

import (
	"strings"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// splitNameMinSamples is the fewest non-empty values to type a lone-name column by content.
const splitNameMinSamples = 3

// detectSplitNameColumn types a column whose values are single surnames, given
// names or patronymics. It covers split FIO in a table with no header row, where
// the first data row was taken for the header and says nothing about the column.
func detectSplitNameColumn(samples []string) ColumnType {
	var n, pat, first, sur int
	for _, s := range samples {
		w := strings.TrimSpace(s)
		if w == "" {
			continue
		}
		n++
		if strings.ContainsAny(w, " \t") {
			continue
		}
		switch splitNameKind(w) {
		case ColPatronymic:
			pat++
		case ColFirstName:
			first++
		case ColLastName:
			sur++
		}
	}
	if n < splitNameMinSamples {
		return ColUnknown
	}
	switch {
	case pat*10 >= n*7:
		return ColPatronymic
	case first*10 >= n*7:
		return ColFirstName
	case sur*10 >= n*6:
		return ColLastName
	}
	return ColUnknown
}

// splitNameKind classifies one word as a patronymic, given name or surname.
func splitNameKind(w string) ColumnType {
	switch {
	case detector.IsPatronymicForm(w):
		return ColPatronymic
	case detector.IsFirstNameForm(w):
		return ColFirstName
	case detector.IsDictSurnameForm(w) || detector.IsSurnameForm(w):
		return ColLastName
	}
	return ColUnknown
}

// anonymizeLoneNameCell tokenizes a leading-row cell that is a single surname or
// patronymic, or a given name that is not also an ordinary word: the first data
// row of a split-FIO table with no header.
func anonymizeLoneNameCell(ts *anonymizer.TokenSession, v string, dm *depmap.DepMap) (string, bool) {
	w := strings.TrimSpace(v)
	if w == "" || strings.ContainsAny(w, " \t") {
		return v, false
	}
	var tt anonymizer.TokenType
	switch splitNameKind(w) {
	case ColPatronymic:
		tt = anonymizer.TokenPatronymic
	case ColLastName:
		tt = anonymizer.TokenLastName
	case ColFirstName:
		if !detector.IsUnambiguousFirstNameForm(w) {
			return v, false
		}
		tt = anonymizer.TokenFirstName
	default:
		return v, false
	}
	token := ts.GenerateToken(tt, w)
	if dm != nil {
		dm.Put(token, w)
	}
	return token, true
}
