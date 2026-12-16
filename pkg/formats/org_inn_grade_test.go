package formats

import (
	"testing"

	"dep_service/pkg/detector"
)

func repeatTo(n int, vals ...string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = vals[i%len(vals)]
	}
	return out
}

// A column titled ИНН is an ИНН column, never a passport one, whatever the check digits.
func TestINNHeaderColumn(t *testing.T) {
	cases := []struct {
		header string
		vals   []string
		want   ColumnType
	}{
		{"ИНН", []string{"7704876543", "7710982341"}, ColINN}, // check digit wrong: was PASSPORT
		{"ИНН организации", []string{"7704876543", "7814987650"}, ColINN},
		{"ИНН организации", []string{"7707083893", "5123456787"}, ColINN}, // valid check digit
		{"ИНН", []string{"500100732259", "770200445579"}, ColINN},
		{"ИНН контрагента", []string{"7707083893", "500100732259"}, ColINN},
		{"ИНН", []string{"", "7707083893"}, ColINN},
		// Not an ИНН header: a ten-digit number is still a passport.
		{"Документ", []string{"4510 123456", "4014 382910"}, ColPassport},
	}
	for _, c := range cases {
		if got := DetectColumnTypeWithSamples(c.header, repeatTo(30, c.vals...)); got != c.want {
			t.Errorf("%q %v = %v, want %v", c.header, c.vals, got, c.want)
		}
	}
	// An empty ИНН column keeps its header type.
	if got := DetectColumnTypeWithSamples("ИНН", nil); got != ColINN {
		t.Errorf("empty ИНН column = %v, want INN", got)
	}
}

// «грейд 15» in text is hidden like the grade column; a number without the label is not.
func TestGradeInText(t *testing.T) {
	cases := []struct {
		text string
		want string // "" when nothing is found
	}{
		{"Сотруднику присвоен грейд 15 с 1 января.", "15"},
		{"Грейд: G7, оклад по вилке.", "G7"},
		{"грейд должности — 12+", "12+"},
		{"Перевести на грейд E-3.", "E-3"},
		{"Ему дали восьмой грейд.", "восьмой"},
		{"Восьмой грейд с марта.", "Восьмой"},
		{"Переведён на 8 грейд.", "8"},
		{"8-й грейд по сетке.", "8-й"},
		{"8ой грейд по сетке.", "8ой"},
		{"Специалист 12 грейда.", "12"},
		{"На двадцать первом грейде остался.", "двадцать первом"},
		{"Сотрудник третьего грейда.", "третьего"},
		{"Грейд восьмой, оклад по вилке.", "восьмой"},
		{"Всего 15 грейдов в сетке.", ""},
		{"Пятница грейд не меняет.", ""},
		{"Версия 1.8 грейд.", ""},
		{"Обсудили грейды от 12 до 15.", ""},
		{"Грейдер 15 на объекте.", ""},
		{"Грейд 2026 года утверждён.", ""},
		{"В отделе 15 человек.", ""},
	}
	for _, c := range cases {
		var got string
		for _, m := range FindDocumentTextMatches(c.text, nil, detector.NewPersonIndex()) {
			if m.EntityType == detector.EntityGrade {
				got = m.Value
			}
		}
		if got != c.want {
			t.Errorf("%q: grade %q, want %q", c.text, got, c.want)
		}
	}
}

// «Должность /профессия (разряд, категория)» from a 1C staffing table holds job
// titles: a grade only when a value carries the rank.
func TestJobTitleRankHeader(t *testing.T) {
	const h = "Должность /профессия (разряд, категория)"
	cases := []struct {
		header string
		vals   []string
		want   ColumnType
	}{
		{h, []string{"Руководитель группы", "Ведущий специалист", "Начальник отдела"}, ColUnknown},
		{h, []string{"Программист 1С", "Ведущий специалист"}, ColUnknown},
		{h, []string{"Ведущий специалист", "Слесарь 4 разряда"}, ColGrade},
		{h, []string{"Инженер II категории", "Начальник отдела"}, ColGrade},
		{"Профессия", []string{"Токарь", "Слесарь"}, ColUnknown},
		// Explicit grade headers stay grades whatever the values.
		{"Грейд должности", []string{"Ведущий", "Старший"}, ColGrade},
		{"Разряд должности", []string{"Руководитель группы"}, ColGrade},
		{"Разряд", []string{"Руководитель группы"}, ColGrade},
		// Rank columns that mention the job title keep any rank value hidden.
		{"Разряд по должности", []string{"4-й", "5-й", "высший"}, ColGrade},
		{"Разряд (профессия)", []string{"четвёртый"}, ColGrade},
		{"Должность / Разряд", []string{"5р", "высший"}, ColGrade},
		{h, []string{"Ведущий специалист", "Слесарь, 4-й"}, ColGrade},
		{h, []string{"Ведущий специалист", "Токарь 5р"}, ColGrade},
	}
	for _, c := range cases {
		if got := DetectColumnTypeWithSamples(c.header, repeatTo(30, c.vals...)); got != c.want {
			t.Errorf("%q %v = %v, want %v", c.header, c.vals, got, c.want)
		}
	}
	if got := DetectColumnTypeWithSamples(h, nil); got != ColGrade {
		t.Errorf("empty job-title rank column = %v, want GRADE", got)
	}
}
