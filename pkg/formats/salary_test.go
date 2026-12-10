package formats

import "testing"

func TestDetectColumnType_Salary(t *testing.T) {
	salary := []string{
		"Оклад", "Должностной оклад", "Зарплата", "З/п", "ЗП, руб.", "Заработная плата",
		"Начислено", "Сумма начисления", "К выплате", "Премия", "Годовой бонус",
		"Материальное вознаграждение", "Надбавка за стаж", "Доплата", "Тарифная ставка",
		"ФОТ", "Доход за год", "Компенсация", "Отпускные", "Материальная помощь",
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
		"Количество", "Итого", "Дата выплаты", "Зарплатная карта",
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
