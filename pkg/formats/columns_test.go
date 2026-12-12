package formats

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
)

func TestDetectColumnType_SeparateNames(t *testing.T) {
	tests := []struct {
		header   string
		expected ColumnType
	}{
		{"Фамилия", ColLastName},
		{"фамилия сотрудника", ColLastName},
		{"Имя", ColFirstName},
		{"имя_клиента", ColFirstName},
		{"Отчество", ColPatronymic},
		{"отчество", ColPatronymic},
		{"ФИО", ColFIO},
		{"фио", ColFIO},
		{"Полное имя", ColFIO},
		{"Логин", ColEmail},
		{"login", ColEmail},
		{"Почта", ColEmail},
		{"Email", ColEmail},
		{"Телефон", ColPhone},
	}

	for _, tt := range tests {
		got := DetectColumnType(tt.header)
		if got != tt.expected {
			t.Errorf("DetectColumnType(%q) = %v; want %v", tt.header, got, tt.expected)
		}
	}
}

func TestDetectColumnTypeWithSamples_EmailLogin(t *testing.T) {
	// Custom header "Логин(вторичныйключ)" with email sample values
	header := "Логин(вторичныйключ)"
	samples := []string{
		"petr_sergeev_01@example.ru",
		"lion777@example.com",
		"olga.berezkina97@example.org",
	}

	got := DetectColumnTypeWithSamples(header, samples)
	if got != ColEmail {
		t.Fatalf("expected ColEmail for header %q with email samples, got %v", header, got)
	}
}

func TestDetectColumnType_ExclusionsAndNewTypes(t *testing.T) {
	tests := []struct {
		header   string
		expected ColumnType
	}{
		{"Имя штатной единицы", ColUnknown},
		{"Состояние сотрудника", ColUnknown}, // «Уволен», «Ежегодный отпуск»: a status, not a person
		{"Employee state", ColUnknown},
		{"Имя штатной единицы руководителя", ColUnknown},
		{"Структурное подразделение - системное имя", ColUnknown},
		{"Наименование должности", ColUnknown},
		{"Код должности", ColUnknown},
		{"Таб. №", ColEmployeeID},
		{"Табельный номер", ColEmployeeID},
		{"Грейд", ColGrade},
		{"Грейд (новый)", ColGrade},
		{"Адрес регистрации", ColAddress},
		{"Адрес расположения на назначении", ColAddress},
		{"Город (Адрес расположения на назначении)", ColAddress},
		{"Регион (Адрес расположения на назначении)", ColAddress},
		{"Ф.И.О.", ColFIO},
		{"ФИО руководителя", ColFIO},
	}

	for _, tt := range tests {
		got := DetectColumnType(tt.header)
		if got != tt.expected {
			t.Errorf("DetectColumnType(%q) = %v; want %v", tt.header, got, tt.expected)
		}
	}
}

func TestDetectColumnTypeWithSamples_AddressAndDisqualification(t *testing.T) {
	// 1. Column with generic header but address samples
	addrSamples := []string{
		"610000, Кировская обл., г. Киров, ул. Садовая, д. 5, корп. 1, кв. 12",
		"610001, Кировская обл., г. Киров, ул. Маршала И.И.Петрова, д. 7, кв. 40",
	}
	gotAddr := DetectColumnTypeWithSamples("Местонахождение", addrSamples)
	if gotAddr != ColAddress {
		t.Errorf("expected ColAddress for address samples, got %v", gotAddr)
	}

	// 2. Disqualify False Name if sample has hierarchy ID / organizational markers
	falseNameSamples := []string{
		"Руководитель направления.100001.1",
		"Руководитель группы.100002.1",
	}
	gotFalseName := DetectColumnTypeWithSamples("Имя", falseNameSamples)
	if gotFalseName != ColUnknown {
		t.Errorf("expected ColUnknown for false name samples, got %v", gotFalseName)
	}
}

func TestDetectColumnTypeWithSamples_AuthorRecordAndDWH(t *testing.T) {
	// 1. "Автор записи" with corporate emails and index row
	authorSamples := []string{
		"21",
		"IVANOVA.ANNA@CORP.EXAMPLE.RU",
		"PETROVA.MARIA@CORP.EXAMPLE.RU",
		"IVANOVA.ANNA@CORP.EXAMPLE.RU",
		"OLGA.SIDOROVA",
		"SMIRNOVA.ELENA@CORP.EXAMPLE.RU",
		"IVANOVA.ANNA@CORP.EXAMPLE.RU",
	}
	gotAuthor := DetectColumnTypeWithSamples("Автор записи", authorSamples)
	if gotAuthor != ColEmail {
		t.Errorf("expected ColEmail for 'Автор записи' with emails, got %v", gotAuthor)
	}

	// 2. Arbitrary SQL / DWH technical column names with structured PII
	dwhEmail := DetectColumnTypeWithSamples("usr_account_alias_v1", []string{
		"admin@corp.example.ru",
		"user.dev@test.org",
		"support@service.ru",
	})
	if dwhEmail != ColEmail {
		t.Errorf("expected ColEmail for DWH column, got %v", dwhEmail)
	}

	dwhPhone := DetectColumnTypeWithSamples("fld_val_99", []string{
		"+7 999 123-45-67",
		"8 (926) 000-11-22",
		"+79031112233",
	})
	if dwhPhone != ColPhone {
		t.Errorf("expected ColPhone for DWH column, got %v", dwhPhone)
	}

	dwhSNILS := DetectColumnTypeWithSamples("col_doc_num", []string{
		"112-233-445 95",
		"001-001-001 30",
		"123-456-789 01",
	})
	if dwhSNILS != ColSNILS {
		t.Errorf("expected ColSNILS for DWH column, got %v", dwhSNILS)
	}

	dwhFIO := DetectColumnTypeWithSamples("Инициатор (куратор) ГПХ", []string{
		"Зайцева Анастасия Ивановна",
		"Волков Роман Михайлович",
		"Соловьева Мария Романовна",
	})
	if dwhFIO != ColFIO {
		t.Errorf("expected ColFIO for 'Инициатор (куратор) ГПХ', got %v", dwhFIO)
	}
}

func TestApplyCell_SemanticTokens(t *testing.T) {
	ts := anonymizer.NewTokenSession("salt")

	cases := []struct {
		colType ColumnType
		val     string
		want    string
	}{
		{ColFIO, "Иванов Иван", "[ФИО_0001]"},
		{ColPassport, "4508 123456", "[Паспорт_0001]"},
		{ColEmployeeID, "824988", "[Табель_0001]"},
	}
	for _, c := range cases {
		got, changed := ApplyCell(ts, c.colType, c.val, nil)
		if !changed || got != c.want {
			t.Fatalf("ApplyCell(%v, %q) = %q, %v; want %q, true", c.colType, c.val, got, changed, c.want)
		}
	}

	if got, changed := ApplyCell(ts, ColFIO, "", nil); changed || got != "" {
		t.Fatalf("expected empty cell untouched, got %q", got)
	}
	if got, changed := ApplyCell(ts, ColUnknown, "Simple Text", nil); changed || got != "Simple Text" {
		t.Fatalf("expected untouched text for ColUnknown, got %q", got)
	}
}

func TestDetectColumnType_ParticipantAndCompetencies(t *testing.T) {
	// 1. Participant header
	if got := DetectColumnType("Участник"); got != ColFIO {
		t.Errorf("expected ColFIO for 'Участник', got %v", got)
	}
	if got := DetectColumnType("Участник тестирования"); got != ColFIO {
		t.Errorf("expected ColFIO for 'Участник тестирования', got %v", got)
	}
	if got := DetectColumnTypeWithSamples("Участник", []string{"ФИО1", "ФИО2", "ФИО3"}); got != ColFIO {
		t.Errorf("expected ColFIO for 'Участник' with 'ФИО1' samples, got %v", got)
	}

	// 2. Innovation headers must NOT be classified as INN
	if got := DetectColumnType("Создаёт инновационные решения"); got == ColINN {
		t.Errorf("expected NOT ColINN for 'Создаёт инновационные решения', got %v", got)
	}
	if got := DetectColumnType("Инноватор"); got == ColINN {
		t.Errorf("expected NOT ColINN for 'Инноватор', got %v", got)
	}
	if got := DetectColumnTypeWithSamples("Создаёт инновационные решения", []string{"8", "4", "3", "9"}); got != ColUnknown {
		t.Errorf("expected ColUnknown for 'Создаёт инновационные решения' with score samples, got %v", got)
	}

	// 3. True INN headers
	if got := DetectColumnType("ИНН"); got != ColINN {
		t.Errorf("expected ColINN for 'ИНН', got %v", got)
	}
	if got := DetectColumnType("ИНН сотрудника"); got != ColINN {
		t.Errorf("expected ColINN for 'ИНН сотрудника', got %v", got)
	}
	if got := DetectColumnType("Номер ИНН"); got != ColINN {
		t.Errorf("expected ColINN for 'Номер ИНН', got %v", got)
	}

	// 4. Competency statements with 'сроки' must NOT be classified as Date when containing numeric ratings
	compHeader := "Планирует действия, определяет приоритеты и учитывает сроки"
	if got := DetectColumnType(compHeader); got == ColDate {
		t.Errorf("expected NOT ColDate for competency header, got %v", got)
	}
	if got := DetectColumnTypeWithSamples(compHeader, []string{"2.5", "1", "3.5", "2"}); got != ColUnknown {
		t.Errorf("expected ColUnknown for competency with ratings, got %v", got)
	}

	// 5. True Date and DateTime headers
	if got := DetectColumnType("Срок действия карты"); got != ColDate {
		t.Errorf("expected ColDate for 'Срок действия карты', got %v", got)
	}
	if got := DetectColumnType("Окончание заполнения"); got != ColDate {
		t.Errorf("expected ColDate for 'Окончание заполнения', got %v", got)
	}
	if got := DetectColumnTypeWithSamples("Окончание заполнения", []string{"24.03.2026 05:31:55", "24.03.2026 06:43:23"}); got != ColDate {
		t.Errorf("expected ColDate for 'Окончание заполнения' with timestamps, got %v", got)
	}

	// 6. Hierarchical parent categories should not suppress leaf PII
	if got := DetectColumnType("Группа / Имя"); got != ColFirstName {
		t.Errorf("expected ColFirstName for 'Группа / Имя', got %v", got)
	}
	if got := DetectColumnType("Отдел / Сотрудник"); got != ColFIO {
		t.Errorf("expected ColFIO for 'Отдел / Сотрудник', got %v", got)
	}

	// 7. Generic "Персонал" and "Персональные данные" must NOT be ColFIO
	if got := DetectColumnType("Персонал"); got == ColFIO {
		t.Errorf("expected NOT ColFIO for 'Персонал', got %v", got)
	}
	if got := DetectColumnType("Персональные данные"); got == ColFIO {
		t.Errorf("expected NOT ColFIO for 'Персональные данные', got %v", got)
	}
	if got := DetectColumnType("Персона"); got != ColFIO {
		t.Errorf("expected ColFIO for standalone 'Персона', got %v", got)
	}

	// 8. Date with unformatted Excel serials (e.g. 45292) must not be disqualified as numeric score
	if got := DetectColumnTypeWithSamples("Дата рождения", []string{"45292", "45293"}); got != ColDate {
		t.Errorf("expected ColDate for date header with serials, got %v", got)
	}
}

func TestWRK162_TablesAndFallbackPass(t *testing.T) {
	tests := []struct {
		name    string
		header  string
		samples []string
		want    ColumnType
	}{
		{"role_responsible_initials", "Ответственный", []string{"Петров И.С.", "Сидорова А.А."}, ColFIO},
		{"role_executor_twoword", "Исполнитель", []string{"Петров Иван", "Сидорова Анна"}, ColFIO},
		{"role_manager_with_fio", "Менеджер", []string{"Волков Дмитрий", "Орлова Мария"}, ColFIO},
		{"role_manager_single_surname", "Менеджер", []string{"Волков", "Орлова"}, ColFIO},
		{"role_manager_disqualified_nonperson", "Менеджер", []string{"Менеджер по продажам", "Руководитель отдела"}, ColUnknown},
		{"role_guard_responsibility_zone", "Зона ответственности", []string{"Москва", "Тверь"}, ColUnknown},
		{"role_en_name_persons", "Name", []string{"Ivan Petrov", "Anna Smirnova"}, ColFIO},
		{"role_en_name_3words", "Name", []string{"John Fitzgerald Kennedy", "Mary Jane Watson"}, ColFIO},
		{"role_en_name_empty_safe", "Name", nil, ColUnknown},
		{"role_en_product_name", "Product name", []string{"Чайник Bosch", "Утюг Philips"}, ColUnknown},
		{"role_en_full_name", "Full name", []string{"Ivan Petrov", "Anna Smirnova"}, ColFIO},
		{"role_en_contact_name", "Contact name", []string{"Dmitry Sokolov", "Elena Morozova"}, ColFIO},
		{"role_en_customer", "Customer", []string{"ООО Ромашка"}, ColUnknown},
		{"role_en_customer_header_only", "Customer", nil, ColFIO},
		{"role_en_employee", "Employee", nil, ColFIO},
		{"role_en_person", "Person", nil, ColFIO},
		{"role_en_owner", "Owner", nil, ColFIO},
		{"role_en_assignee", "Assignee", []string{"Petr Sidorov", "Olga Orlova"}, ColFIO},
		{"generic_caps_fio", "col1", []string{"ИВАНОВ ИВАН ИВАНОВИЧ", "ПЕТРОВА АННА СЕРГЕЕВНА"}, ColFIO},
		{"generic_mixed_caps_fio", "col1b", []string{"ИВАНОВ Иван Иванович", "ПЕТРОВА Анна Сергеевна"}, ColFIO},
		{"generic_twoword_fio", "col2", []string{"Иванов Иван", "Петрова Анна"}, ColFIO},
		{"generic_initials_after", "col3", []string{"Петров И.С.", "Иванова Е.А."}, ColFIO},
		{"generic_initials_before", "col3b", []string{"И.С. Петров", "Е.А. Иванова"}, ColFIO},
		{"generic_name_patronymic", "col4", []string{"Анна Сергеевна", "Иван Петрович"}, ColFIO},
		{"generic_turkic_fio", "col5", []string{"Мамедов Рашид Али оглы", "Алиева Лейла Гасан кызы"}, ColFIO},
		{"fallback_contacts_mixed", "Контакты", []string{"тел. +7 (900) 000-00-01", "ivan@example.ru"}, ColFreeText},
		{"fallback_single_cat_birthyear", "Поле_Д", []string{"1985 г.р.", "1990 г. р."}, ColDate},
		{"fallback_single_cat_city_phone", "Поле_Т", []string{"(495) 123-45-67", "(8352) 12-34-56"}, ColPhone},
		{"fallback_single_cat_village_addr", "Поле_А", []string{"с. Ивановка, ул. Новая, д. 5", "д. Березовка, ул. Садовая, д. 12"}, ColAddress},
		{"fallback_prose_left_to_user", "Запись", []string{"Доставить клиенту Иванов Иван завтра", "Получатель Петрова Анна ждёт звонка"}, ColUnknown},
		{"passport_issued_by", "Кем выдан", []string{"ОУФМС России по г. Москве"}, ColPassport},
		{"passport_issuing_org", "Орган, выдавший документ", []string{"ГУ МВД России по Московской области"}, ColPassport},
		{"passport_dept_code_ok", "Код подразделения", []string{"770-001", "500-112"}, ColPassport},
		{"passport_dept_code_org", "Код подразделения", []string{"D-12", "ОТД-5"}, ColUnknown},
		{"status_nonpii", "Статус", []string{"Активен", "Закрыт"}, ColUnknown},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectColumnTypeWithSamples(tc.header, tc.samples)
			if got != tc.want {
				t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v; want %v", tc.header, tc.samples, got, tc.want)
			}
		})
	}
}

func TestWRK162_ExplicitOverrideWinsOverFallback(t *testing.T) {
	headers := []string{"Контакты", "Исполнитель", "Поле"}
	sampleRows := [][]string{
		{"тел. +7 (900) 000-00-01", "Петров Иван", "1985 г.р."},
		{"ivan@example.ru", "Сидорова Анна", "1990 г. р."},
	}
	opts := map[string]interface{}{
		"columns": map[string]string{
			"Контакты":    "UNKNOWN",
			"Исполнитель": "NONE",
			"Поле":        "FREE_TEXT",
		},
	}
	got := ResolveColumnTypesWithSamples(headers, sampleRows, opts)
	want := []ColumnType{ColUnknown, ColUnknown, ColFreeText}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("col %d (%q): got %v, want %v", i, headers[i], got[i], want[i])
		}
	}
}

func TestCubicReviewFixes_TablesAndFallback(t *testing.T) {
	tests := []struct {
		name    string
		header  string
		samples []string
		want    ColumnType
	}{
		{"adj_medical_tenure_not_fio", "Врачебный стаж", []string{"5 лет", "10 лет"}, ColUnknown},
		{"adj_driver_tenure_not_fio", "Водительский стаж", []string{"3 года", "7 лет"}, ColUnknown},
		{"latin_name_products_not_fio", "Name", []string{"Apple Watch", "Samsung Galaxy"}, ColUnknown},
		{
			"sparse_3_of_8_left_to_user",
			"Заметки",
			[]string{"нет", "в работе", "закрыт", "отклонен", "ожидание", "+7 (900) 000-00-01", "+7 (900) 000-00-02", "+7 (900) 000-00-03"},
			ColUnknown,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
				t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v; want %v", tc.header, tc.samples, got, tc.want)
			}
		})
	}
}

func TestWRK164_NewCategoriesAndHeaders(t *testing.T) {
	// Existing ColumnType numeric values must stay stable because settings may persist them.
	if ColUnknown != 0 || ColFreeText != 15 {
		t.Fatalf("existing ColumnType iota values shifted: ColUnknown=%d, ColFreeText=%d", ColUnknown, ColFreeText)
	}

	newTypes := []struct {
		ct    ColumnType
		code  string
		token anonymizer.TokenType
	}{
		{ColOMS, "OMS", anonymizer.TokenOMS},
		{ColIDDoc, "ID_DOC", anonymizer.TokenIDDoc},
		{ColOGRNIP, "OGRNIP", anonymizer.TokenOGRNIP},
		{ColVehicle, "VEHICLE", anonymizer.TokenVehicle},
		{ColNetID, "NET_ID", anonymizer.TokenNetID},
		{ColAccount, "ACCOUNT", anonymizer.TokenAccount},
		{ColSpecial, "SPECIAL", anonymizer.TokenSpecial},
	}
	for _, tc := range newTypes {
		if tc.ct.String() != tc.code {
			t.Errorf("%d.String() = %q, want %q", tc.ct, tc.ct.String(), tc.code)
		}
		if got := ParseColumnType(tc.code); got != tc.ct {
			t.Errorf("ParseColumnType(%q) = %v, want %v", tc.code, got, tc.ct)
		}
		tok, ok := ColumnTypeToTokenType(tc.ct)
		if !ok || tok != tc.token {
			t.Errorf("ColumnTypeToTokenType(%v) = (%q, %v), want (%q, true)", tc.ct, tok, ok, tc.token)
		}
		if got := EntityTypeToTokenType(tc.code); got != tc.token {
			t.Errorf("EntityTypeToTokenType(%q) = %q, want %q", tc.code, got, tc.token)
		}
	}

	headerTests := []struct {
		header  string
		samples []string
		want    ColumnType
	}{
		{"Полис ОМС", []string{"7754310891000465"}, ColOMS},
		{"Полис", []string{"7754310891000465"}, ColOMS},
		{"ЕНП", []string{"7754310891000465"}, ColOMS},
		{"Номер полиса", []string{"7754310891000465"}, ColOMS},
		{"Серия и номер полиса ОМС", nil, ColOMS},
		{"Загранпаспорт", []string{"75 1234567"}, ColIDDoc},
		{"Заграничный паспорт", []string{"75 1234567"}, ColIDDoc},
		{"ВУ", []string{"77 12 345678"}, ColIDDoc},
		{"Водительское удостоверение", []string{"77 АБ 123456"}, ColIDDoc},
		{"Свидетельство о рождении", []string{"IV-МЮ № 123456"}, ColIDDoc},
		{"Военный билет", []string{"АБ 1234567"}, ColIDDoc},
		{"ВНЖ", []string{"82 1234567"}, ColIDDoc},
		{"Вид на жительство", []string{"82 1234567"}, ColIDDoc},
		{"Полис ОСАГО", []string{"XXX 1234567890"}, ColIDDoc},
		{"Полис КАСКО", []string{"КАС-123456"}, ColIDDoc},
		{"Паспорт", []string{"4510 123456"}, ColPassport},
		{"Дата выдачи свидетельства о рождении", []string{"01.02.2010"}, ColDate},
		{"Дата выдачи ВУ", []string{"15.03.2020"}, ColDate},
		{"Срок действия полиса ОМС", []string{"31.12.2030"}, ColDate},
		{"Вуз", []string{"МГУ"}, ColUnknown},
		{"Документ", []string{"II-АБ 654321", "IV-МЮ № 123456"}, ColIDDoc},
	}
	for _, tc := range headerTests {
		if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
			t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v, want %v", tc.header, tc.samples, got, tc.want)
		}
	}
}

func TestWRK165_OGRNIPAndVehicleHeaders(t *testing.T) {
	tests := []struct {
		header  string
		samples []string
		want    ColumnType
	}{
		{"ОГРНИП", []string{"319774600123453"}, ColOGRNIP},
		{"ОГРНИП", nil, ColOGRNIP},
		{"Рег_номер", []string{"319774600123453", "320508100987653"}, ColOGRNIP},
		{"Смешанный_ОГРНИП", []string{"319774600123453", "не указан"}, ColOGRNIP},
		{"ОГРН", []string{"1027700132195"}, ColUnknown},
		{"Госномер", []string{"А123ВС 777"}, ColVehicle},
		{"Гос. номер", []string{"А123ВС 77"}, ColVehicle},
		{"Гос.номер", nil, ColVehicle},
		{"Номер авто", []string{"a123bc77"}, ColVehicle},
		{"Номер ТС", nil, ColVehicle},
		{"Рег. знак", nil, ColVehicle},
		{"Регистрационный знак", nil, ColVehicle},
		{"VIN", []string{"XTA210990Y2765432"}, ColVehicle},
		{"VIN-код", nil, ColVehicle},
		{"Транспорт", []string{"А123ВС 777", "Е456КХ 77"}, ColVehicle},
		{"Дата выдачи гос. номера", []string{"01.02.2020"}, ColDate},
		{"Номер автора", []string{"12"}, ColUnknown},
		{"Хэш", []string{"9F86D081884C7D659A2FEAA0C55AD015"}, ColUnknown},
	}
	for _, tc := range tests {
		if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
			t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v, want %v", tc.header, tc.samples, got, tc.want)
		}
	}
}

func TestWRK166_NetIDAndAccountHeaders(t *testing.T) {
	tests := []struct {
		header  string
		samples []string
		want    ColumnType
	}{
		{"IP", []string{"192.168.10.25"}, ColNetID},
		{"IP-адрес", []string{"192.168.10.25"}, ColNetID},
		{"IP адрес", nil, ColNetID},
		{"MAC", []string{"00:1A:2B:3C:4D:5E"}, ColNetID},
		{"MAC-адрес", nil, ColNetID},
		{"Узел", []string{"192.168.10.25", "10.0.0.1/24"}, ColNetID},
		{"Оборудование", []string{"00:1A:2B:3C:4D:5E", "001A.2B3C.4D5E"}, ColNetID},
		{"IPv6_host", []string{"2001:db8::1", "fe80::1%eth0"}, ColNetID},
		{"Версия ПО", []string{"1.2.3.4", "2.0.1.5"}, ColUnknown},
		{"ZIP code", []string{"101000"}, ColUnknown},
		{"MacBook", []string{"Pro 14"}, ColUnknown},
		{"Telegram", []string{"@ivan_petrov88"}, ColAccount},
		{"Телеграм", nil, ColAccount},
		{"Ник", nil, ColAccount},
		{"Никнейм", nil, ColAccount},
		{"Username", []string{"ivan_petrov"}, ColAccount},
		{"Аккаунт", nil, ColAccount},
		{"Профиль ВК", []string{"https://vk.com/id123456"}, ColAccount},
		{"Соцсети", nil, ColAccount},
		{"Участник", []string{"Иванов Иван"}, ColFIO},
		{"Связь", []string{"@ivan_petrov88", "@anna_k99"}, ColAccount},
		{"Мессенджер", []string{"t.me/ivan_petrov88", "нет"}, ColAccount},
		{"Логин", nil, ColEmail},
		{"Логин", []string{"ivan@example.ru", "anna@example.com"}, ColEmail},
		{"Логин", []string{"@ivan_petrov88", "@anna_k99"}, ColAccount},
		{"Логин", []string{"ivan_petrov88", "anna_k99"}, ColAccount},
		{"Адрес", []string{"г. Москва, ул. Ленина, д. 1"}, ColAddress},
	}
	for _, tc := range tests {
		if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
			t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v, want %v", tc.header, tc.samples, got, tc.want)
		}
	}
}

func TestWRK167_SpecialHeaders(t *testing.T) {
	tests := []struct {
		header  string
		samples []string
		want    ColumnType
	}{
		{"Диагноз", []string{"J45.0", "I10"}, ColSpecial},
		{"МКБ", []string{"J45.0"}, ColSpecial},
		{"Код МКБ", []string{"F32"}, ColSpecial},
		{"МКБ-10", nil, ColSpecial},
		{"Заболевание", []string{"бронхиальная астма"}, ColSpecial},
		{"Врожденное заболевание", []string{"нет"}, ColSpecial},
		{"Анамнез", []string{"отягощен"}, ColSpecial},
		{"Инвалидность", []string{"нет"}, ColSpecial},
		{"Группа инвалидности", []string{"II"}, ColSpecial},
		{"Группа здоровья", []string{"II"}, ColSpecial},
		{"Национальность", []string{"русский"}, ColSpecial},
		{"Вероисповедание", []string{"православие"}, ColSpecial},
		{"Религия", []string{"ислам"}, ColSpecial},
		{"Судимость", []string{"не имеется"}, ColSpecial},
		{"Сведения о судимости", []string{"отсутствуют"}, ColSpecial},
		{"Дата установления инвалидности", []string{"01.03.2022"}, ColDate},
		{"Срок инвалидности", []string{"31.12.2028"}, ColDate},
		{"Жалобы клиента", []string{"Клиент просит уточнить статус заказа по договору"}, ColUnknown},
		{"Медицинские показания", []string{"отсутствуют"}, ColUnknown},
		{"Диагностика оборудования", []string{"пройдена"}, ColUnknown},
		{"Национальный проект", []string{"Цифровая экономика"}, ColUnknown},
	}
	for _, tc := range tests {
		if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
			t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v, want %v", tc.header, tc.samples, got, tc.want)
		}
	}
}

func TestCubicReviewFixes_ColumnsM8(t *testing.T) {
	tests := []struct {
		header  string
		samples []string
		want    ColumnType
	}{
		{"Полис ДМС", []string{"123456789"}, ColUnknown},
		{"Полис страхования жизни", nil, ColUnknown},
		{"Полис ОМС", []string{"7754310891000465"}, ColOMS},
		{"Рег_код", []string{"319 7746 0012 3453", "320-5081-009876-53"}, ColOGRNIP},
		{"Поле_араб", []string{"319774600123453٠"}, ColUnknown},
		{"Поле_контакта", []string{"@100000000074"}, ColAccount},
		{"Поле_смешанное", []string{"@100000000074", "@ivan_petrov88"}, ColAccount},
		{"Короткие_метки", []string{"@ab", "@xy"}, ColUnknown},
		{"Логин", []string{"--", ".."}, ColEmail},
	}
	for _, tc := range tests {
		if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
			t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v, want %v", tc.header, tc.samples, got, tc.want)
		}
	}
}

func TestWRK171_ColumnTypesAndMixed(t *testing.T) {
	tests := []struct {
		name    string
		header  string
		samples []string
		want    ColumnType
	}{
		{"phone_7_no_plus", "Контакт", []string{"79000000001", "79000000002"}, ColPhone},
		{"phone_7_dotted", "Контакт", []string{"7.900.000.00.01", "8.900.000.00.02"}, ColPhone},
		{"birthplace_address", "Место рождения", []string{"г. Москва", "г. Тула"}, ColAddress},
		{"birth_cert_id_doc", "Свидетельство о рождении", []string{"IV-МЮ 123456"}, ColIDDoc},
		{"mixed_inn_and_phone_text", "Данные", []string{"ИНН 500100732259", "тел 89000000001"}, ColFreeText},
		{"mixed_with_prose_left_to_user", "Данные", []string{"ИНН 500100732259", "тел 89000000001", "договор", "оплата", "акт"}, ColUnknown},
		{"mixed_3_email_3_phone", "Контакты", []string{"a@example.ru", "b@example.ru", "c@example.ru", "79000000001", "79000000002", "79000000003"}, ColFreeText},
		{"inn10_org_header", "ИНН организации", []string{"7707083893", "7700000016"}, ColINN},
		{"inn10_bare_no_header", "col", []string{"7707083893", "7700000016"}, ColINN},
		{"passport10_bare_valid_series", "col", []string{"4510123456", "4511654321"}, ColPassport},
		{"digits10_invalid_both", "col", []string{"1234567890", "0099123456"}, ColUnknown},
		{"snils11_valid_checksum", "col", []string{"11223344595"}, ColSNILS},
		{"snils11_invalid_checksum", "col", []string{"12345678901"}, ColUnknown},
		{"snils_formatted_no_checksum", "col", []string{"123-456-789 01"}, ColSNILS},
		{"snils11_starts_with_7_valid", "col", []string{"70000000063"}, ColSNILS},
		{"phone_header_tiebreak_10_digits", "Телефон", []string{"9010000006", "9010000013", "9010000020"}, ColPhone},
		{"inn_header_synthetic_10_digits", "ИНН", []string{"1234567890", "0987654321"}, ColINN},
		{"passport_formatted", "Паспорт", []string{"4510 123456", "45 11 654321"}, ColPassport},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
				t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v; want %v", tc.header, tc.samples, got, tc.want)
			}
		})
	}
}

func TestWRK191_MixedPersonAndOrgColumns(t *testing.T) {
	t.Run("spec_section_7_table", func(t *testing.T) {
		tests := []struct {
			name    string
			header  string
			samples []string
			want    ColumnType
		}{
			{"klient_mixed", "Клиент", []string{"Иванов", "Петров", "ООО Ромашка"}, ColFIO},
			{"familiya_blok", "Фамилия", []string{"Блок", "Иванов", "Чехов"}, ColLastName},
			{"familiya_paolini", "Фамилия", []string{"Паолини", "Иванов"}, ColLastName},
			{"fio_lowercase_with_digit", "ФИО", []string{"иванов иван", "петров петр", "12"}, ColFIO},
			{"klient_all_orgs", "Клиент", []string{"ООО Ромашка", "АО Вектор", "ПАО Завод"}, ColUnknown},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
					t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v; want %v", tc.header, tc.samples, got, tc.want)
				}
			})
		}
	})

	t.Run("synthetic_positives_15plus", func(t *testing.T) {
		tests := []struct {
			name    string
			header  string
			samples []string
			want    ColumnType
		}{
			{"fio_with_one_ooo", "ФИО", []string{"Иванов Иван", "Петров Петр", "Сидоров Сидор", "ООО Весна"}, ColFIO},
			{"fio_with_one_ao", "Сотрудник", []string{"Козлов А.А.", "Смирнова Е.В.", "АО Север"}, ColFIO},
			{"klient_2_of_3_people", "Клиент", []string{"Орлов", "Соколов", "ЗАО Альфа"}, ColFIO},
			{"lastname_tsekhanovsky", "Фамилия", []string{"Цеховой", "Иванов", "Петров"}, ColLastName},
			{"lastname_otdelov", "Фамилия", []string{"Отделов", "Кузнецов"}, ColLastName},
			{"lastname_direktorova", "Фамилия", []string{"Директорова", "Новикова"}, ColLastName},
			{"lastname_blokov", "Фамилия", []string{"Блоков", "Волков"}, ColLastName},
			{"lastname_naumov", "Фамилия", []string{"Наумов", "Павлов"}, ColLastName},
			{"firstname_paolo", "Имя", []string{"Паоло", "Иван", "Мария"}, ColFirstName},
			{"firstname_with_1_dash", "Имя", []string{"Анна", "Олег", "-"}, ColFirstName},
			{"patronymic_with_1_unknown", "Отчество", []string{"Иванович", "Петровна", "н/д", "Сергеевич"}, ColPatronymic},
			{"fio_2_people_2_empty_1_org", "Контактное лицо", []string{"Морозов И.", "", "Лебедева А.", "", "ООО Луч"}, ColFIO},
			{"fio_3_people_2_orgs", "Заявитель", []string{"Иванов И.", "Петров П.", "Сидоров С.", "ООО А", "АО Б"}, ColFIO},
			{"lastname_3_people_2_numbers", "Фамилия", []string{"Белов", "Чернов", "Громов", "1", "2"}, ColLastName},
			{"firstname_with_slash_noise_minority", "Имя", []string{"Елена", "Дмитрий", "Андрей", "А/Б"}, ColFirstName},
			{"klient_tie_50_pct_stays_fio", "Клиент", []string{"ООО Ромашка", "АО Вектор", "Иванов", "Петров"}, ColFIO},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != tc.want {
					t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v; want %v", tc.header, tc.samples, got, tc.want)
				}
			})
		}
	})

	t.Run("synthetic_negatives_10plus", func(t *testing.T) {
		tests := []struct {
			name    string
			header  string
			samples []string
		}{
			{"name_shtat_unit", "Имя штатной единицы", []string{"Штатный специалист 1", "Штатная единица 2"}},
			{"name_struct_podr", "Имя структурного подразделения", []string{"Структурное подразделение А", "Отдел кадров"}},
			{"name_dolzhnost", "Имя должности", []string{"Должностной оклад", "Ведущий инженер"}},
			{"klient_majority_orgs", "Клиент", []string{"ООО Ромашка", "АО Вектор", "Иванов"}},
			{"klient_strict_majority_orgs_3_of_5", "Клиент", []string{"ООО Ромашка", "АО Вектор", "ПАО Завод", "Иванов", "Петров"}},
			{"fio_majority_numbers", "ФИО", []string{"101", "102", "103", "Иванов"}},
			{"lastname_all_departments", "Фамилия", []string{"Отдел продаж", "Цех № 2", "Блок Б"}},
			{"firstname_all_statuses", "Имя", []string{"Действует", "Закрыт", "Архив"}},
			{"patronymic_all_positions", "Отчество", []string{"Руководитель", "Менеджер", "Директор"}},
			{"fio_majority_slash_ids", "ФИО", []string{"A/1", "B/2", "C/3", "Сидоров"}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := DetectColumnTypeWithSamples(tc.header, tc.samples); got != ColUnknown {
					t.Errorf("DetectColumnTypeWithSamples(%q, %v) = %v; want UNKNOWN", tc.header, tc.samples, got)
				}
			})
		}
	})

	t.Run("csv_end_to_end_replaces_all_cells_including_org", func(t *testing.T) {
		csvInput := "Клиент,Сумма\nИванов Иван,1000\nПетров Петр,2000\nООО Ромашка,3000\n"
		h := NewCSVHandler(anonymizer.New("salt-wrk191"))
		dm := depmap.New("clients.csv")
		var out bytes.Buffer
		if err := h.Process(context.Background(), strings.NewReader(csvInput), &out, map[string]interface{}{"depmap": dm}); err != nil {
			t.Fatalf("CSV Process failed: %v", err)
		}
		got := out.String()
		if strings.Contains(got, "Иванов") || strings.Contains(got, "Петров") || strings.Contains(got, "ООО Ромашка") {
			t.Fatalf("expected all cells in Клиент column (including ООО Ромашка) to be replaced, got:\n%s", got)
		}
	})
}
