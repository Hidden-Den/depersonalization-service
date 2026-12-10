package formats

import "strings"

// isGradeHeader recognises grade and pay-band columns. Grades are always
// personal data here: a regrading makes the grade identify the employee.
func isGradeHeader(h string) bool {
	if isCompetencySentence(h) {
		return false
	}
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
	return hasWord(h, "разряд")
}
