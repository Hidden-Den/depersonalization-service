package detector

import (
	"testing"
)

func TestWRK184_CommaLessAddresses(t *testing.T) {
	t.Run("spec_section_2_positives", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
			want  string
		}{
			{"nodots_full", "г Москва ул Ленина д 5 кв 7", "г Москва ул Ленина д 5 кв 7"},
			{"nospaces_after_dots", "г.Москва ул.Ленина д.5 кв.7", "г.Москва ул.Ленина д.5 кв.7"},
			{"dotted_no_commas", "г. Москва ул. Ленина д. 5 кв. 7", "г. Москва ул. Ленина д. 5 кв. 7"},
			{"full_words_no_commas", "г Москва ул Ленина дом 5 квартира 7", "г Москва ул Ленина дом 5 квартира 7"},
			{"leading_verb_trimmed", "живу ул Садовая д 10 кв 3", "ул Садовая д 10 кв 3"},
			{"ul_bare_number", "ул Ленина 5", "ул Ленина 5"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				matches := FindTextMatches(tc.input)
				var got string
				for _, m := range matches {
					if m.EntityType == EntityAddress {
						if tc.input[m.Start:m.End] != m.Value {
							t.Fatalf("%q: offsets %d..%d -> %q != %q", tc.input, m.Start, m.End, tc.input[m.Start:m.End], m.Value)
						}
						got = m.Value
						break
					}
				}
				if got != tc.want {
					t.Errorf("FindTextMatches(%q) ADDRESS = %q, want %q (all=%+v)", tc.input, got, tc.want, matches)
				}
			})
		}
	})

	t.Run("spec_section_2_negatives", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
		}{
			{"city_only_nodots", "Встреча в г Москва завтра"},
			{"street_without_house", "ул Ленина перекрыта"},
			{"street_count_unit_raza", "ул Ленина 2 раза убирали"},
			{"kv_quarter_year", "отчёт за 3 кв 2026"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				matches := FindTextMatches(tc.input)
				if hasMatchType(matches, EntityAddress) {
					t.Errorf("FindTextMatches(%q) = %+v, want no ADDRESS", tc.input, matches)
				}
			})
		}
	})

	t.Run("synthetic_positives_15plus", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
			want  string
		}{
			{"kazan_korp_kv", "г Казань ул Баумана д 12 корп 2 кв 45", "г Казань ул Баумана д 12 корп 2 кв 45"},
			{"samara_nospace_prt", "г.Самара пр-т Кирова д.18 стр.1 оф.4", "г.Самара пр-т Кирова д.18 стр.1 оф.4"},
			{"tula_per_dom", "г Тула пер Тихий дом 3", "г Тула пер Тихий дом 3"},
			{"tver_nospace_korp", "проживает г.Тверь ул.Советская д.7 корп.1 кв.19", "г.Тверь ул.Советская д.7 корп.1 кв.19"},
			{"ulitsa_bare_num", "улица Мира 14", "улица Мира 14"},
			{"ul_nospace_letter", "ул.Пушкина 22А", "ул.Пушкина 22А"},
			{"omsk_office", "г Омск ул Гагарина д 8 офис 105", "г Омск ул Гагарина д 8 офис 105"},
			{"perm_full_words", "г.Пермь ул.Мира дом 11 строение 2 квартира 33", "г.Пермь ул.Мира дом 11 строение 2 квартира 33"},
			{"delivery_slash_house", "доставка ул Лесная 9/2", "ул Лесная 9/2"},
			{"kirov_bulvar", "г.Киров б-р Октябрьский д.4 кв.12", "г.Киров б-р Октябрьский д.4 кв.12"},
			{"ufa_shosse", "г Уфа ш Космонавтов д 6 корп 3", "г Уфа ш Космонавтов д 6 корп 3"},
			{"sochi_nab_nospace", "г.Сочи наб.Приморская д.2 оф.8", "г.Сочи наб.Приморская д.2 оф.8"},
			{"ul_bare_num_kv", "ул Новая 15Б кв 4", "ул Новая 15Б кв 4"},
			{"tomsk_str", "г Томск ул Фрунзе д 20 стр 3", "г Томск ул Фрунзе д 20 стр 3"},
			{"ryazan_pl_nospace", "г.Рязань пл.Победы д.1 офис 12", "г.Рязань пл.Победы д.1 офис 12"},
			{"voronezh_korpus", "г Воронеж ул Кольцовская дом 14 корпус 2", "г Воронеж ул Кольцовская дом 14 корпус 2"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				matches := FindTextMatches(tc.input)
				if !hasMatchTypeAndValue(matches, EntityAddress, tc.want) {
					t.Errorf("FindTextMatches(%q) = %+v, want ADDRESS %q", tc.input, matches, tc.want)
				}
			})
		}
	})

	t.Run("synthetic_negatives_15plus", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
		}{
			{"ul_dnya", "ул Ленина 3 дня ремонтируют"},
			{"ulitsa_chasov", "улица Садовая 5 часов без света"},
			{"ul_km", "ул Мира 2 км от вокзала"},
			{"ul_metr", "ул Пушкина 500 м до парка"},
			{"ul_rub", "ул Новая 1500 руб за доставку"},
			{"ul_goda", "ул Советская 2025 года"},
			{"ul_let", "ул Гагарина 10 лет назад"},
			{"prt_raz", "пр-т Мира 5 раз проверяли"},
			{"pereulok_no_house", "переулок Тихий закрыт на ремонт"},
			{"city_nospace_only", "в г.Казань завтра совещание"},
			{"city_nodots_only", "в г Москва отправлен документ"},
			{"office_only", "офис 12 на третьем этаже"},
			{"kvartal_only", "квартал 4 отчётного периода"},
			{"house_without_street", "д 5 без указания улицы"},
			{"lowercase_street_word", "ул местного значения 5"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				matches := FindTextMatches(tc.input)
				if hasMatchType(matches, EntityAddress) {
					t.Errorf("FindTextMatches(%q) = %+v, want no ADDRESS", tc.input, matches)
				}
			})
		}
	})
}

func TestWRK185_RareSurnameDoubleNameLowercase(t *testing.T) {
	t.Run("spec_section_3_positives", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
			want  string
		}{
			{"rare_surname", "звонила Анна Штольц", "Анна Штольц"},
			{"double_given_name", "Анна-Мария Иванова пришла", "Анна-Мария Иванова"},
			{"lowercase_full_fio", "иванов иван иванович звонил", "иванов иван иванович"},
			{"lowercase_inflected_fio", "спросить у ахметзяновой гульнары ильдаровны", "ахметзяновой гульнары ильдаровны"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				matches := FindTextMatches(tc.input)
				if !hasMatchTypeAndValue(matches, EntityFIO, tc.want) {
					t.Errorf("FindTextMatches(%q) = %+v, want FIO %q", tc.input, matches, tc.want)
				}
			})
		}
	})

	t.Run("spec_section_3_negatives", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
		}{
			{"ambiguous_vera_nadezhda", "Вера в успех и надежда на лучшее"},
			{"ambiguous_roman_book", "Роман Война и мир"},
			{"role_generalny_director", "Генеральный Директор подписал приказ"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				matches := FindTextMatches(tc.input)
				if hasMatchType(matches, EntityFIO) {
					t.Errorf("FindTextMatches(%q) = %+v, want no FIO", tc.input, matches)
				}
			})
		}
	})

	t.Run("synthetic_positives_15plus", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
			want  string
		}{
			{"rare_keller_first_last", "приходил Максим Келлер вчера", "Максим Келлер"},
			{"rare_keller_last_first", "Келлер Максим подписал акт", "Келлер Максим"},
			{"rare_bauer_genitive", "передать для Ольги Бауэр документы", "Ольги Бауэр"},
			{"rare_weber", "согласовано с Дмитрием Вебером или Дмитрий Вебер", "Дмитрий Вебер"},
			{"rare_kruger", "Елена Крюгер отправила письмо", "Елена Крюгер"},
			{"rare_shultz_last_first", "Шульц Андрей уточнил детали", "Шульц Андрей"},
			{"rare_muller", "Татьяна Мюллер ответила на запрос", "Татьяна Мюллер"},
			{"rare_lange", "Никита Ланге приехал в офис", "Никита Ланге"},
			{"double_name_moro", "Пётр-Павел Моро оформил заявку", "Пётр-Павел Моро"},
			{"double_name_mariya_vik", "Мария-Виктория Смирнова согласовала", "Мария-Виктория Смирнова"},
			{"double_name_full_pat", "Петрова Анна-Мария Сергеевна принята", "Петрова Анна-Мария Сергеевна"},
			{"double_name_genitive", "справка для Анны-Марии Волковой готова", "Анны-Марии Волковой"},
			{"double_name_elena_mariya", "Елена-Мария Петрова звонила", "Елена-Мария Петрова"},
			{"lowercase_sergey_kuznetsov", "сергей александрович кузнецов ответил", "сергей александрович кузнецов"},
			{"lowercase_elena_pat", "позвонить елене викторовне завтра", "елене викторовне"},
			{"lowercase_petrov_dative", "передать петрову алексею николаевичу", "петрову алексею николаевичу"},
			{"lowercase_smirnova_dative", "отправлено марии сергеевне смирновой", "марии сергеевне смирновой"},
			{"lowercase_olga_petrovna", "ольга петровна звонила утром", "ольга петровна"},
			{"lowercase_ambiguous_pat_ichna", "любовь никитична звонила", "любовь никитична"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				matches := FindTextMatches(tc.input)
				if !hasMatchTypeAndValue(matches, EntityFIO, tc.want) {
					t.Errorf("FindTextMatches(%q) = %+v, want FIO %q", tc.input, matches, tc.want)
				}
			})
		}
	})

	t.Run("synthetic_negatives_15plus", func(t *testing.T) {
		cases := []struct {
			name  string
			input string
		}{
			{"ambiguous_vera_pobeda", "Вера Победа вдохновляет людей"},
			{"ambiguous_nadezhda_future", "Надежда Будущего в наших руках"},
			{"ambiguous_lyubov_zemnaya", "Любовь Земная в стихах"},
			{"ambiguous_roman_master", "Роман Мастер и Маргарита"},
			{"ambiguous_roza_chaynaya", "Роза Чайная на столе"},
			{"geo_anna_moskva", "Анна Москва посетила"},
			{"org_ivan_gazprom", "Иван Газпром выбрал"},
			{"org_olga_sberbank", "Ольга Сбербанк открыла счёт"},
			{"org_dmitry_yandex", "Дмитрий Яндекс использует"},
			{"org_elena_rostelekom", "Елена Ростелеком подключила"},
			{"org_sergey_ministry", "Сергей Министерство посетил"},
			{"org_anna_ozon", "Анна Озон выбрала для заказа"},
			{"org_kirill_vtb", "Кирилл ВТБ выбрал"},
			{"geo_natalya_peterburg", "Наталья Петербург любит"},
			{"stop_alexey_russia", "Алексей Россия победит"},
			{"stop_tatyana_dept", "Татьяна Департамент возглавила"},
			{"verb_ivan_proshu", "Иван Прошу ответить"},
			{"lowercase_no_pat_ivan_petrov", "иван петров звонил сегодня"},
			{"lowercase_no_pat_anna_ivanova", "анна иванова пришла вовремя"},
			{"lowercase_false_pat_kirpich", "иван кирпич принес на стройку"},
			{"lowercase_false_pat_otlichna", "вера отлична от сомнения"},
			{"hyphen_non_name", "Анна-Директор подписала документ"},
			{"verb_prishla_anna", "Пришла Анна в офис"},
			{"double_name_plus_first_name", "Анна-Мария Иван приехали"},
			{"lowercase_adj_ichna", "анна органична в роли"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				matches := FindTextMatches(tc.input)
				if hasMatchType(matches, EntityFIO) {
					t.Errorf("FindTextMatches(%q) = %+v, want no FIO", tc.input, matches)
				}
			})
		}
	})

	t.Run("person_index_lowercase_coref", func(t *testing.T) {
		idx := NewPersonIndex()
		idx.AddText("иванов иван иванович звонил")
		if idx.Len() == 0 {
			t.Fatalf("expected PersonIndex to index lowercase FIO anchor")
		}
		matches := FindTextMatchesInContext("перезвонить иванову по заявке", nil, idx)
		if !hasMatchTypeAndValue(matches, EntityFIO, "иванову") {
			t.Errorf("expected lowercase coreference match 'иванову', got %+v", matches)
		}
		addrMatches := FindTextMatchesInContext("улица иванова перекрыта", nil, idx)
		if hasMatchType(addrMatches, EntityFIO) {
			t.Errorf("expected no FIO after full street prefix 'улица иванова', got %+v", addrMatches)
		}
	})
}
