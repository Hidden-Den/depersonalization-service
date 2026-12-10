package formats

import (
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
)

func TestFreeText_HomoglyphAndUnderscoreNames(t *testing.T) {
	cases := map[string]string{
		"Нoвиков Константин Викторович":              "Нoвиков", // Latin "o"
		"Пeтрова Анна Сергеевна звонила":             "Пeтрова", // Latin "e"
		"Морозов_Иван_Петрович":                      "Морозов",
		"Отчёт Смирнова_Ольга_Игоревна":              "Смирнова",
		"Кузнецов_ведущий_аналитик":                  "Кузнецов",
		"Слава Олеговна Тарасова подала заявление.":  "Олеговна",
		"Вера Сергеевна Воробьёва подала заявление.": "Вера",
	}
	for in, leaked := range cases {
		ts := anonymizer.NewTokenSession("s")
		got, pairs := ProcessFreeTextCell(ts, in)
		if strings.Contains(got, leaked) {
			t.Errorf("%q -> %q, %q left", in, got, leaked)
		}
		// Every original fragment is restorable byte for byte.
		restored := got
		for _, p := range pairs {
			restored = strings.ReplaceAll(restored, p.Token, p.Original)
		}
		if restored != in {
			t.Errorf("restore %q -> %q", in, restored)
		}
	}
	// E-mails with underscores and plain Latin text are untouched by the second pass.
	ts := anonymizer.NewTokenSession("s")
	for _, keep := range []string{"Server_name and pac_man config", "Поле_Ник", "Поле_ОГРНИП", "Отключено_ОМС"} {
		if got, _ := ProcessFreeTextCell(ts, keep); got != keep {
			t.Errorf("%q changed: %q", keep, got)
		}
	}
}

func TestFreeText_ObfuscatedEmails(t *testing.T) {
	for _, in := range []string{
		"Пишите на ivan.petrov [at] example.test.",
		"Пишите на ivan.petrov_at_example.test.",
		"Пишите на ivan (at) mail [dot] ru",
		"Пишите на ivan_at_mail_dot_ru",
	} {
		ts := anonymizer.NewTokenSession("s")
		got, pairs := ProcessFreeTextCell(ts, in)
		if !strings.Contains(got, "[Email_") || strings.Contains(got, "ivan") {
			t.Errorf("%q -> %q", in, got)
		}
		restored := got
		for _, p := range pairs {
			restored = strings.ReplaceAll(restored, p.Token, p.Original)
		}
		if restored != in {
			t.Errorf("restore %q -> %q", in, restored)
		}
	}
	// Issued tokens already in the text are still skipped.
	ts := anonymizer.NewTokenSession("s")
	if got, _ := ProcessFreeTextCell(ts, "Звонил [ФИО_0001], см. [Грейд_8782]"); got != "Звонил [ФИО_0001], см. [Грейд_8782]" {
		t.Errorf("tokens changed: %q", got)
	}
}
