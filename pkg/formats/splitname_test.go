package formats

import (
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
)

func TestSplitNameColumnsWithoutHeader(t *testing.T) {
	cases := []struct {
		header  string
		samples []string
		want    ColumnType
	}{
		{"Макарова", []string{"Иванов", "Петрова", "Смирнов", "Кузнецова", "Соколов"}, ColLastName},
		{"Екатерина", []string{"Иван", "Мария", "Пётр", "Ольга", "Сергей"}, ColFirstName},
		{"Игоревна", []string{"Иванович", "Петровна", "Сергеевич", "Олеговна", "Ильич"}, ColPatronymic},
	}
	for _, c := range cases {
		if got := DetectColumnTypeWithSamples(c.header, c.samples); got != c.want {
			t.Errorf("%q %v = %v, want %v", c.header, c.samples, got, c.want)
		}
	}
	if got := DetectColumnTypeWithSamples("Статус", []string{"Открыт", "Закрыт", "В работе", "Отменён"}); got == ColLastName || got == ColFirstName || got == ColPatronymic {
		t.Errorf("status column typed as a name part: %v", got)
	}
}

func TestAnonymizeLeadingRow_LoneNamesAndLabels(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	row := []string{"Макарова", "Игоревна", "Екатерина", "Фамилия", "Имя", "Вера", "Отчество", "Сотрудник", "Должность", "Комментарий",
		"Организация", "Оклад", "Грейд", "Город", "Телефон", "Руководитель", "Подразделение"}
	AnonymizeLeadingRow(ts, row, nil, nil)
	if !strings.HasPrefix(row[0], "[Фамилия_") || !strings.HasPrefix(row[1], "[Отчество_") || !strings.HasPrefix(row[2], "[Имя_") {
		t.Fatalf("lone names not tokenized: %v", row[:3])
	}
	for _, v := range row[3:] {
		if strings.HasPrefix(v, "[") {
			t.Errorf("label tokenized: %v", row)
			break
		}
	}
}
