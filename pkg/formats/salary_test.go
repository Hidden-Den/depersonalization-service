package formats

import "testing"

func TestDetectColumnType_Salary(t *testing.T) {
	salary := []string{
		"Оклад", "Должностной оклад", "Зарплата", "З/п", "ЗП, руб.", "Заработная плата",
		"Начислено", "Сумма начисления", "К выплате", "Премия", "Годовой бонус",
		"Материальное вознаграждение", "Надбавка за стаж", "Доплата", "Тарифная ставка",
		"ФОТ", "Удержано", "Удержания", "Доход за год", "Компенсация", "Отпускные", "Материальная помощь",
		"Salary", "Base salary", "Annual bonus", "Compensation",
	}
	for _, h := range salary {
		if got := DetectColumnType(h); got != ColSalary {
			t.Errorf("DetectColumnType(%q) = %v, want SALARY", h, got)
		}
	}
	notSalary := []string{
		"Вид начисления", "Код дохода", "Тип премии", "Статья начисления", "Способ оплаты",
		"Статус оплаты", "Премиум-подписка", "Доходность", "Ставка НДС", "Сумма заказа",
		"Количество", "Итого", "Дата выплаты", "Зарплатная карта", "Удержание клиентов",
	}
	for _, h := range notSalary {
		if got := DetectColumnType(h); got == ColSalary {
			t.Errorf("DetectColumnType(%q) = SALARY, want something else", h)
		}
	}
}

func TestApplyColumnModes_Hide(t *testing.T) {
	colTypes := []ColumnType{ColUnknown, ColFIO, ColUnknown}
	ApplyColumnModes("Лист1", colTypes, map[string]interface{}{
		"column_modes_by_sheet": map[string]map[int]string{"Лист1": {1: "hide", 3: "free_text"}},
	})
	if colTypes[0] != ColHidden || colTypes[1] != ColFIO || colTypes[2] != ColFreeText {
		t.Fatalf("modes not applied: %v", colTypes)
	}
}

func TestDetectColumnType_GradeVariants(t *testing.T) {
	for _, h := range []string{
		"Грейд", "Грейд должности", "Grade", "Job grade", "Уровень должности", "Должностной уровень",
		"Разряд", "Тарифный разряд", "Квалификационная категория", "Band", "Pay band", "Job level",
	} {
		if got := DetectColumnType(h); got != ColGrade {
			t.Errorf("DetectColumnType(%q) = %v, want GRADE", h, got)
		}
	}
	for _, h := range []string{"Upgrade", "Уровень английского", "Должность"} {
		if got := DetectColumnType(h); got == ColGrade {
			t.Errorf("DetectColumnType(%q) = GRADE", h)
		}
	}
}

func TestDetectColumnType_ShortSplitFIO(t *testing.T) {
	cases := map[string]ColumnType{"Фам.": ColLastName, "Фамил.": ColLastName, "Отч.": ColPatronymic, "Имя": ColFirstName}
	for h, want := range cases {
		if got := DetectColumnType(h); got != want {
			t.Errorf("DetectColumnType(%q) = %v, want %v", h, got, want)
		}
	}
}
