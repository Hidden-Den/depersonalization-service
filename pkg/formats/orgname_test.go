package formats

import (
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
)

func TestOrgNameColumn_MasksOnlyEntrepreneurs(t *testing.T) {
	if got := DetectColumnTypeWithSamples("Контрагент", []string{"ООО «Ромашка»"}); got != ColOrgName {
		t.Fatalf("Контрагент = %v, want ORG_NAME", got)
	}
	if got := DetectColumnTypeWithSamples("Поле 4", []string{"ООО «Ромашка»", "АО «Вектор»", "ПАО «Север»", "ООО «Лютик»", "ИП Иванов Иван Иванович"}); got != ColOrgName {
		t.Fatalf("content with ИП = %v, want ORG_NAME", got)
	}
	ts := anonymizer.NewTokenSession("s")
	keep := []string{"ООО «Ромашка»", "АО ИПОТЕКА", "Типография", "ПАО Сбербанк"}
	for _, v := range keep {
		if got, changed := ApplyCell(ts, ColOrgName, v, nil); changed || got != v {
			t.Errorf("%q changed to %q", v, got)
		}
	}
	mask := map[string]string{
		"ИП Иванов Иван Иванович":                    "Иванов",
		"ИП «Петров П.П.»":                           "Петров",
		"Индивидуальный предприниматель Сидорова А.": "Сидорова",
		"ип Кузнецов Олег":                           "Кузнецов",
		"Глава КФХ Смирнов Пётр Ильич":               "Смирнов",
	}
	for v, surname := range mask {
		got, changed := ApplyCell(ts, ColOrgName, v, nil)
		if !changed || strings.Contains(got, surname) || !strings.Contains(got, "[ФИО_") {
			t.Errorf("%q -> %q, want the name tokenized", v, got)
		}
	}
}

func TestINNColumn_KeepsLegalEntityINN(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	if got, changed := ApplyCell(ts, ColINN, "7707083893", nil); changed || got != "7707083893" {
		t.Errorf("legal-entity INN changed to %q", got)
	}
	if got, changed := ApplyCell(ts, ColINN, "500100732259", nil); !changed || got == "500100732259" {
		t.Errorf("personal INN kept: %q", got)
	}
	if got, changed := ApplyCell(ts, ColINN, "7707083890", nil); !changed {
		t.Errorf("10 digits with a bad check digit should stay hidden, got %q", got)
	}
}

func TestBankAccount(t *testing.T) {
	for _, h := range []string{"Расчётный счёт", "Лицевой счет", "Р/с", "Банковский счёт", "Счёт для зачисления зарплаты"} {
		if got := DetectColumnType(h); got != ColBankAccount {
			t.Errorf("DetectColumnType(%q) = %v, want BANK_ACCOUNT", h, got)
		}
	}
	for _, h := range []string{"Номер счёта", "Счёт", "Счёт-фактура"} {
		if got := DetectColumnType(h); got == ColBankAccount {
			t.Errorf("DetectColumnType(%q) = BANK_ACCOUNT", h)
		}
	}
	ts := anonymizer.NewTokenSession("s")
	if got, _ := ApplyCell(ts, ColCard, "40817810099910004312", nil); !strings.HasPrefix(got, "[Счёт_") {
		t.Errorf("account in card column = %q", got)
	}
	if got, _ := ApplyCell(ts, ColCard, "4111 1111 1111 1111", nil); !strings.HasPrefix(got, "[Карта_") {
		t.Errorf("card = %q", got)
	}
}
