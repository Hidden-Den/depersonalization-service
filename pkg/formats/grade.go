package formats

import (
	"regexp"
	"strings"
)

// isGradeHeader recognises grade and pay-band columns. Grades are always
// personal data here: a regrading makes the grade identify the employee.
func isGradeHeader(h string) bool {
	if isCompetencySentence(h) {
		return false
	}
	return isExplicitGradeHeader(h) || hasWord(h, "разряд")
}

// isExplicitGradeHeader is isGradeHeader without the bare word «разряд», which
// also qualifies job titles: «Должность /профессия (разряд, категория)».
func isExplicitGradeHeader(h string) bool {
	if strings.Contains(h, "грейд") || hasWord(h, "grade") || hasWord(h, "грейда") ||
		strings.HasPrefix(h, "grade") || strings.Contains(h, "job grade") {
		return true
	}
	if strings.Contains(h, "квалификационный разряд") || strings.Contains(h, "квалификационный уровень") ||
		strings.Contains(h, "квалификационная категория") || strings.Contains(h, "тарифный разряд") ||
		strings.Contains(h, "должностной разряд") || strings.Contains(h, "разряд должности") ||
		strings.Contains(h, "уровень должности") || strings.Contains(h, "должностной уровень") ||
		strings.Contains(h, "уровень позиции") || strings.Contains(h, "job level") ||
		strings.Contains(h, "pay band") || strings.Contains(h, "salary band") ||
		hasWord(h, "band") || hasWord(h, "бэнд") || hasWord(h, "бенд") {
		return true
	}
	return false
}

// isJobTitleRankHeader tells a job-title column whose header only mentions the
// rank, as in the 1C staffing table «Должность /профессия (разряд, категория)».
// The header leaf must start with the job title: «Разряд по должности» and
// «Должность / Разряд» are rank columns. Such a column is a grade only when its
// values carry the rank.
func isJobTitleRankHeader(leaf string) bool {
	if isExplicitGradeHeader(leaf) {
		return false
	}
	leaf = strings.TrimLeft(leaf, " \t\"«'(")
	return strings.HasPrefix(leaf, "должност") || strings.HasPrefix(leaf, "професси") ||
		strings.HasPrefix(leaf, "специальност")
}

var rankWords = map[string]bool{"i": true, "ii": true, "iii": true, "iv": true, "v": true, "vi": true}

// reRankNumber is a bare rank number in a title: «4», «4-й», «5р», «3-го».
var reRankNumber = regexp.MustCompile(`^\d{1,2}(-?(й|го|ой|ий|ого)|р\.?)?$`)

// hasRankValue reports whether a job-title cell states a rank: «Слесарь 4 разряда»,
// «Инженер II категории», «Слесарь, 4-й», «5». A digit inside a word does not:
// «Программист 1С».
func hasRankValue(v string) bool {
	v = strings.ToLower(v)
	if isPureNumber(v) || strings.Contains(v, "разряд") ||
		strings.Contains(v, "категори") || strings.Contains(v, "класс") {
		return true
	}
	for _, w := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '(' || r == ')' || r == ';' }) {
		if rankWords[w] || reRankNumber.MatchString(w) {
			return true
		}
	}
	return false
}

// keepJobTitleGrade decides a grade column found by a job-title header: grades are
// always hidden, so one ranked value, or no values at all, keeps the column a grade.
func keepJobTitleGrade(samples []string) bool {
	nonEmpty := 0
	for _, s := range samples {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		nonEmpty++
		if hasRankValue(v) {
			return true
		}
	}
	return nonEmpty == 0
}
