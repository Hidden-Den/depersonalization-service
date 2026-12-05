package detector

import (
	"slices"
	"testing"
)

func fioValues(matches []TextMatch) []string {
	var out []string
	for _, m := range matches {
		if m.EntityType == EntityFIO {
			out = append(out, m.Value)
		}
	}
	return out
}

func TestNameSurname_Declensions(t *testing.T) {
	cases := map[string]string{
		"Перезвоните Иванову Петру по номеру":     "Иванову Петру",
		"передать Анне Смирновой срочно":          "Анне Смирновой",
		"со слов Петрова Сергея, клиент жалуется": "Петрова Сергея",
		"встреча с Ивановым Петром завтра":        "Ивановым Петром",
		"Мария Кузнецова звонила":                 "Мария Кузнецова",
		"Ольге Белых передали":                    "Ольге Белых",
		"Сергей Петровский-Ковалёв подписал":      "Сергей Петровский-Ковалёв",
		"Клиент Бойко Анна":                       "Бойко Анна",
		"Гречко Сергей звонил":                    "Гречко Сергей",
	}
	for text, want := range cases {
		got := fioValues(FindTextMatches(text))
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%q: want exactly FIO [%q], got %v", text, want, got)
		}
	}
}

func TestNameSurname_FalsePositives(t *testing.T) {
	for _, text := range []string{
		"Ростелеком Москва не отвечает",
		"Пётр Первый основал город",
		"Оператор Сидорова не ответила",
		"Петру позвонили вчера",
		"Анна сказала что всё хорошо",
		"Новый Год Санкт Петербург",
		"Договор Иван подписал",
		"Стороны Анна согласовали",
		"Только Анна пришла на встречу",
		"Далеко Елена не уехала",
		"Магазин Ольги закрыт",
		"Бензин Петра",
		"Ленинградская Ольга",
		"Московская Анна",
	} {
		if got := fioValues(FindTextMatches(text)); len(got) != 0 {
			t.Errorf("%q: unexpected FIO %v", text, got)
		}
	}
}

func TestIsFirstNameForm(t *testing.T) {
	for _, w := range []string{
		"Пётр", "Петр", "Петра", "Петру", "Петром", "Петре",
		"Анна", "Анны", "Анне", "Анну", "Анной",
		"Сергей", "Сергею",
		"Мария", "Марии", "Марию",
		"Ильи", "Никите", "Любови",
	} {
		if !IsFirstNameForm(w) {
			t.Errorf("%q should be a first-name form", w)
		}
	}
	for _, w := range []string{"Москва", "Первый", "Иванов", "Клиент"} {
		if IsFirstNameForm(w) {
			t.Errorf("%q must not be a first-name form", w)
		}
	}
}

func TestIsSurnameForm(t *testing.T) {
	for _, w := range []string{
		"Иванову", "Ивановой", "Ивановым", "Смирновой",
		"Петровская", "Петровскому", "Белых", "Шевченко", "Ковальчук",
	} {
		if !IsSurnameForm(w) {
			t.Errorf("%q should be a surname form", w)
		}
	}
	for _, w := range []string{"Москва", "Первый", "Анна", "Клиент"} {
		if IsSurnameForm(w) {
			t.Errorf("%q must not be a surname form", w)
		}
	}
}
