package formats

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/detector"
)

var (
	reEmailPattern    = regexp.MustCompile(`^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`)
	rePhonePattern    = regexp.MustCompile(`^(?:\+?7|8)[\s\-\.]*(?:\(\d{3}\)|\d{3})[\s\-\.]*\d{3}[\s\-\.]*\d{2}[\s\-\.]*\d{2}$`)
	reDatePattern     = regexp.MustCompile(`^\d{2}[./-]\d{2}[./-]\d{4}(?:[\sT]\d{2}:\d{2}(?::\d{2})?)?$|^\d{4}[./-]\d{2}[./-]\d{2}(?:[\sT]\d{2}:\d{2}(?::\d{2})?)?$`)
	reSNILSPattern    = regexp.MustCompile(`^\d{3}[-\s]\d{3}[-\s]\d{3}[-\s]\d{2}$`)
	rePassportPattern = regexp.MustCompile(`^\d{4}[\s\-]+(?:№\s*)?\d{6}$`)
	reBare10Digits    = regexp.MustCompile(`^\d{10}$`)
	rePostalPattern   = regexp.MustCompile(`\b\d{6}\b`)
	reFIOPattern      = regexp.MustCompile(`^[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?\s+[А-ЯЁ][а-яё]+\s+[А-ЯЁ][а-яё]+(?:ович|евич|ич|овна|евна|ична|оглы|кызы)$`)
	reMockFIOPattern  = regexp.MustCompile(`^(?i:фио|fio)\s*\d+$`)
	reDeptCodeSample  = regexp.MustCompile(`^\d{3}-\d{3}$`)
	reLatinFIOPattern = regexp.MustCompile(`^[A-Z][a-z]+(?:-[A-Z][a-z]+)?(?:\s+[A-Z][a-z]+(?:-[A-Z][a-z]+)?){1,2}$`)
)

// ColumnType defines the detected or specified PII type for a column.
type ColumnType int

const (
	ColUnknown ColumnType = iota
	ColFIO
	ColSNILS
	ColINN
	ColPassport
	ColPhone
	ColCard
	ColDate
	ColEmail
	ColLastName
	ColFirstName
	ColPatronymic
	ColAddress
	ColGrade
	ColEmployeeID
	ColFreeText
	ColOMS
	ColIDDoc
	ColOGRNIP
	ColVehicle
	ColNetID
	ColAccount
	ColSpecial
	// ColSalary is pay, bonuses and allowances, found by header only:
	// the values are plain numbers indistinguishable from any other amount.
	ColSalary
	// ColOrgName is a counterparty/organization name column: only the person's
	// name after "ИП" / "индивидуальный предприниматель" is replaced, the rest stays.
	ColOrgName
	// ColBankAccount is a 20-digit bank account (40817… personal, 423… deposit).
	ColBankAccount
	// ColHidden is set only by the user ("Скрыть целиком"): every non-empty
	// value is replaced by a token whatever the column holds.
	ColHidden
)

// Manual column modes carried in options["column_modes_by_sheet"].
const (
	ColumnModeFreeText = "free_text"
	ColumnModeHide     = "hide"
	ColumnModeOff      = "off"
)

func isNonPerson(h string) bool {
	nonPersonKeywords := []string{
		"штатн", "подразделен", "организац", "позици", "должност",
		"функци", "блок", "филиал", "департамент", "управлен",
		"отдел", "сектор", "группа", "проект", "продукт",
		"систем", "объект", "тип", "вид", "категор", "статус",
		"код", "номер", "id", "файла", "документ", "сервер",
		"папк", "учетн", "обособлен", "узел", "маркер",
		"семейств", "уровен", "количеств", "число", "состояни",
		"company", "organization", "organisation", "department",
		"position", "status", "category", "system", "device",
	}
	for _, kw := range nonPersonKeywords {
		if strings.Contains(h, kw) {
			return true
		}
	}
	return hasWord(h, "type") || hasWord(h, "code") || hasWord(h, "number") || hasWord(h, "state")
}

func hasWord(s, word string) bool {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, f := range fields {
		if f == word {
			return true
		}
	}
	return false
}

func hasAnyWord(s string, words ...string) bool {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, f := range fields {
		for _, w := range words {
			if f == w {
				return true
			}
		}
	}
	return false
}

func isCompetencySentence(h string) bool {
	if len(h) > 30 {
		markers := []string{
			"выявляет", "проявляет", "предлагает", "переосмысляет", "мотивирует",
			"поддерживает", "создает", "создаёт", "планирует", "определяет",
			"учитывает", "принимает", "сотрудничает", "развивает", "работает",
			"внедряет", "использует", "мыслит", "управляет", "лидирует", "решает",
			"влияет", "адаптирует", "достигает", "оценивает", "изучает", "выстраивает",
			"информирует", "структурирует", "приводит", "транслирует", "раскрывает", "вовлекает",
		}
		lower := strings.ToLower(h)
		for _, m := range markers {
			if strings.Contains(lower, m) {
				return true
			}
		}
	}
	return false
}

func isNumericScoreOrRating(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	if score, err := strconv.ParseFloat(strings.ReplaceAll(trimmed, ",", "."), 64); err == nil {
		return score >= 0 && score <= 100
	}
	return false
}

func isPureNumber(s string) bool {
	hasDigit := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			hasDigit = true
		} else if r != ' ' && r != '\t' && r != '-' && r != '№' && r != '(' && r != ')' && r != '+' {
			return false
		}
	}
	return hasDigit
}

func isVersionHeader(header string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(header, "\ufeff")))
	return strings.Contains(h, "верси") || strings.Contains(h, "сборк") ||
		hasAnyWord(h, "ver", "version", "build")
}

func isSpecialCategoryHeader(h string) bool {
	return (strings.Contains(h, "диагноз") && !strings.Contains(h, "диагностик")) ||
		hasWord(h, "мкб") || strings.Contains(h, "мкб-10") || strings.Contains(h, "мкб10") ||
		strings.Contains(h, "заболеван") || strings.Contains(h, "анамнез") ||
		strings.Contains(h, "инвалидн") ||
		strings.Contains(h, "группа здоровья") || strings.Contains(h, "группы здоровья") ||
		strings.Contains(h, "национальност") ||
		strings.Contains(h, "вероисповедан") ||
		hasAnyWord(h, "религия", "религии", "религию") || strings.Contains(h, "религиозн") ||
		strings.Contains(h, "судимост")
}

// DetectColumnType analyzes a column header string and returns the identified PII type.
func DetectColumnType(header string) ColumnType {
	ct := detectColumnTypeExact(header)
	if ct != ColUnknown {
		return ct
	}
	// If hierarchical header (e.g. "Группа / Имя" or "Категория / СНИЛС"),
	// fallback to evaluating the leaf column name so parent categories do not suppress entity detection.
	if idx := strings.LastIndex(header, " / "); idx != -1 {
		leaf := strings.TrimSpace(header[idx+3:])
		if leaf != "" {
			return detectColumnTypeExact(leaf)
		}
	}
	return ColUnknown
}

func detectColumnTypeExact(header string) ColumnType {
	h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(header, "\ufeff")))
	if h == "" {
		return ColUnknown
	}

	// 0. Birth certificate header contains "рождении", so classify it before date checks
	// unless the header explicitly asks for a date or validity period.
	if strings.Contains(h, "свидетельств") && strings.Contains(h, "рожден") &&
		!strings.Contains(h, "дата") && !strings.Contains(h, "date") &&
		!strings.Contains(h, "срок") {
		return ColIDDoc
	}

	// 0.2. Birthplace header contains "рожд", so classify it as Address before date checks
	// unless the header explicitly asks for a date.
	if strings.Contains(h, "место") && strings.Contains(h, "рожд") &&
		!strings.Contains(h, "дата") && !strings.Contains(h, "date") {
		return ColAddress
	}

	// 0.5. Special categories (Art. 10 152-FZ: health, nationality, religion, criminal record).
	// Checked before Date so "Врожденное заболевание" stays SPECIAL while date-qualified
	// headers ("Дата установления инвалидности", "Срок инвалидности") stay DATE.
	// Complaints ("жалобы") intentionally stay FREE_TEXT via freeTextHeaderStems.
	if !strings.Contains(h, "дата") && !strings.Contains(h, "date") &&
		!strings.Contains(h, "срок") && !strings.Contains(h, "жалоб") &&
		isSpecialCategoryHeader(h) {
		return ColSpecial
	}

	// 1. Date / Period / Validity term (checked first so that composite headers like
	// "Дата выдачи паспорта", "Срок действия карты", "Период" are classified as dates).
	if !isCompetencySentence(h) {
		if strings.Contains(h, "дата") || strings.Contains(h, "date") ||
			strings.Contains(h, "рожден") || strings.Contains(h, "рожд") ||
			strings.Contains(h, "д/р") || strings.Contains(h, "период") ||
			strings.Contains(h, "срок действия") || strings.Contains(h, "срок годности") ||
			strings.Contains(h, "сроки действия") ||
			strings.Contains(h, "окончание заполнения") || strings.Contains(h, "время заполнения") ||
			strings.Contains(h, "время прохождения") || strings.Contains(h, "время завершения") ||
			strings.Contains(h, "дата и время") || strings.Contains(h, "дата/время") ||
			hasWord(h, "timestamp") || hasWord(h, "datetime") ||
			(hasWord(h, "срок") && !strings.Contains(h, "сроки")) {
			return ColDate
		}
	}

	// 2. SNILS
	if strings.Contains(h, "снилс") || strings.Contains(h, "snils") {
		return ColSNILS
	}

	// 3. INN (Taxpayer Identification Number - matched as distinct word or phrase, never substring in words like 'инновации')
	if hasWord(h, "инн") || hasWord(h, "inn") ||
		strings.Contains(h, "идентификационный номер налогоплательщика") ||
		strings.Contains(h, "номер инн") || strings.Contains(h, "код инн") ||
		strings.Contains(h, "инн физлица") || strings.Contains(h, "инн сотрудника") ||
		strings.Contains(h, "инн клиента") || strings.Contains(h, "инн организации") {
		return ColINN
	}

	// 3.2. OGRNIP (Individual Entrepreneur registration number; 13-digit OGRN is not included)
	if strings.Contains(h, "огрнип") || strings.Contains(h, "ogrnip") {
		return ColOGRNIP
	}

	// 3.5. Other identity documents (checked before OMS and Passport so "загранпаспорт",
	// "полис ОСАГО", "полис КАСКО", "серия и номер ВУ" do not fall into Passport or OMS).
	if strings.Contains(h, "загранпаспорт") ||
		(strings.Contains(h, "заграничн") && strings.Contains(h, "паспорт")) ||
		(strings.Contains(h, "водительск") && strings.Contains(h, "удостовер")) ||
		strings.Contains(h, "вод. уд") || strings.Contains(h, "вод.уд") ||
		strings.Contains(h, "в/у") || hasWord(h, "ву") ||
		(strings.Contains(h, "свидетельств") && strings.Contains(h, "рожден")) ||
		(strings.Contains(h, "военн") && strings.Contains(h, "билет")) ||
		hasWord(h, "внж") || hasWord(h, "рвп") ||
		strings.Contains(h, "вид на жительство") ||
		strings.Contains(h, "осаго") || strings.Contains(h, "каско") {
		return ColIDDoc
	}

	// 3.6. OMS policy (checked before Passport so "серия и номер полиса ОМС" is ColOMS, not ColPassport).
	// Exclude other voluntary/unrelated insurance policies (ДМС, ОСАГО, КАСКО, жизнь, имущество) unless OMS/ЕНП is explicit.
	hasExplicitOMSCue := hasAnyWord(h, "омс", "енп") || strings.Contains(h, "полисомс")
	hasOtherPolicyType := strings.Contains(h, "осаго") || strings.Contains(h, "каско") ||
		hasWord(h, "дмс") || strings.Contains(h, "жизн") || strings.Contains(h, "имуществ") ||
		strings.Contains(h, "турист")
	if !strings.Contains(h, "осаго") && !strings.Contains(h, "каско") &&
		(hasExplicitOMSCue || (!hasOtherPolicyType && hasAnyWord(h, "полис", "полиса", "полису", "полисом", "полисе", "полисы", "полисов"))) {
		return ColOMS
	}

	// 3.7. Vehicle identifiers (license plates, VIN)
	if strings.Contains(h, "госномер") || strings.Contains(h, "гос. номер") ||
		strings.Contains(h, "гос.номер") || strings.Contains(h, "гос номер") ||
		(hasWord(h, "номер") && hasAnyWord(h, "авто", "автомобиля", "тс")) ||
		strings.Contains(h, "рег. знак") || strings.Contains(h, "рег.знак") ||
		strings.Contains(h, "регистрационный знак") || hasWord(h, "vin") {
		return ColVehicle
	}

	// 4. Passport
	if strings.Contains(h, "паспорт") || strings.Contains(h, "passport") ||
		strings.Contains(h, "серия и номер") || strings.Contains(h, "серия номер") ||
		strings.Contains(h, "дул") ||
		strings.Contains(h, "кем выдан") || strings.Contains(h, "выдавший документ") {
		return ColPassport
	}

	// 4.9. Bank account (checked before Card: "Счёт карты" is still an account).
	if isBankAccountHeader(h) {
		return ColBankAccount
	}

	// 5. Bank Card
	if strings.Contains(h, "карт") || strings.Contains(h, "card") || strings.Contains(h, "pan") {
		return ColCard
	}

	// 6. Phone
	if strings.Contains(h, "телефон") || strings.Contains(h, "phone") ||
		strings.Contains(h, "тел.") || h == "тел" ||
		strings.Contains(h, "моб") || strings.Contains(h, "сотов") {
		return ColPhone
	}

	// 7. Email / Corporate or Personal (or Login)
	if strings.Contains(h, "почт") || strings.Contains(h, "email") ||
		strings.Contains(h, "e-mail") || strings.Contains(h, "mail") ||
		strings.Contains(h, "логин") || strings.Contains(h, "login") {
		return ColEmail
	}

	// 8. Employee ID / Personnel Number (Табельный номер)
	if strings.Contains(h, "табельн") || strings.Contains(h, "таб.") ||
		strings.Contains(h, "таб №") || strings.Contains(h, "таб no") ||
		strings.Contains(h, "таб_номер") || strings.Contains(h, "employee id") ||
		strings.Contains(h, "employee_id") || strings.Contains(h, "emp id") ||
		strings.Contains(h, "персональный номер") || strings.Contains(h, "личный номер") {
		return ColEmployeeID
	}

	// 8.9. Pay: salary, bonuses, allowances (header only; values are bare amounts).
	if isSalaryHeader(h) {
		return ColSalary
	}

	// 9. Grade / Qualification level. A position's grade is the holder's grade,
	// so "Грейд должности" counts too (grades are always personal data, WRK-211).
	if isGradeHeader(h) {
		return ColGrade
	}

	// 9.5. Network Identifiers (IP, MAC — checked before Address because "IP-адрес"/"MAC-адрес" contain "адрес")
	if hasWord(h, "ip") || hasWord(h, "mac") ||
		strings.Contains(h, "ip-адрес") || strings.Contains(h, "ip адрес") ||
		strings.Contains(h, "ipv4") || strings.Contains(h, "ipv6") ||
		strings.Contains(h, "mac-адрес") || strings.Contains(h, "mac адрес") {
		return ColNetID
	}

	// 9.6. Messenger & social accounts ("логин" stays ColEmail unless sample values point to handles/plain logins)
	if hasAnyWord(h, "telegram", "tg", "телеграм", "тг", "ник", "ники", "никнейм", "никнеймы", "username", "аккаунт", "аккаунта", "аккаунты", "соцсети", "соцсеть") ||
		strings.Contains(h, "telegram") || strings.Contains(h, "телеграм") ||
		strings.Contains(h, "никнейм") || strings.Contains(h, "username") ||
		strings.Contains(h, "аккаунт") || strings.Contains(h, "соцсет") ||
		strings.Contains(h, "профиль вк") || strings.Contains(h, "профиль vk") {
		return ColAccount
	}

	// 10. Address / Location (registration, living address, city, street, region)
	if strings.Contains(h, "адрес") || strings.Contains(h, "address") ||
		strings.Contains(h, "место жительства") || strings.Contains(h, "место регистрации") ||
		strings.Contains(h, "место проживания") || strings.Contains(h, "фактический адрес") ||
		strings.Contains(h, "юридический адрес") || strings.Contains(h, "прописк") ||
		strings.Contains(h, "город") || strings.Contains(h, "населенный пункт") ||
		strings.Contains(h, "улица") || strings.Contains(h, "регион") ||
		(strings.Contains(h, "субъект") && strings.Contains(h, "рф") && !strings.Contains(h, "код")) {
		if !strings.Contains(h, "телефон") && !strings.Contains(h, "тел") &&
			!strings.Contains(h, "email") && !strings.Contains(h, "почт") &&
			!strings.Contains(h, "ip") && !strings.Contains(h, "mac") {
			return ColAddress
		}
	}

	// 11. Specific Name Components (checked before full FIO and roles)
	// Last Name / Surname
	if (strings.Contains(h, "фамили") || strings.Contains(h, "фамил.") || hasWord(h, "фам") || strings.Contains(h, "surname") ||
		strings.Contains(h, "last name") || strings.Contains(h, "lastname")) && !isNonPerson(h) {
		return ColLastName
	}

	// Patronymic
	if strings.Contains(h, "отчеств") || hasWord(h, "отч") || strings.Contains(h, "patronymic") ||
		strings.Contains(h, "middle name") {
		return ColPatronymic
	}

	// Full FIO (checked before First Name so "полное имя", "full name", "contact name" classify as ColFIO)
	if strings.Contains(h, "фио") || strings.Contains(h, "ф.и.о") || strings.Contains(h, "fio") {
		return ColFIO
	}
	if (strings.Contains(h, "полное имя") || strings.Contains(h, "full name") || strings.Contains(h, "contact name")) && !isNonPerson(h) {
		return ColFIO
	}

	// First Name
	if (h == "имя" || strings.HasPrefix(h, "имя ") || strings.HasPrefix(h, "имя_") ||
		strings.HasSuffix(h, " имя") || strings.Contains(h, "first name") ||
		strings.Contains(h, "firstname") || strings.Contains(h, "forename")) &&
		!strings.Contains(h, "полное") && !isNonPerson(h) {
		return ColFirstName
	}

	// Role/Person nouns: check they are not job titles, statuses, departments, IDs, categories, or competency sentences.
	// Note: bare "name" without qualifier stays ColUnknown here so "Product name" never triggers FIO;
	// DetectColumnTypeWithSamples promotes bare "name" to ColFIO when samples look like person names.
	leaf := headerLeafLower(header)
	hasRole := hasPersonRoleHeader(leaf)
	if hasRole {
		if !isNonPerson(leaf) && !isCompetencySentence(leaf) {
			return ColFIO
		}
		if (strings.Contains(leaf, "автор") || strings.Contains(leaf, "создател")) &&
			!strings.Contains(leaf, "номер") && !strings.Contains(leaf, "статус") &&
			!strings.Contains(leaf, "код") && !strings.Contains(leaf, "id") &&
			!strings.Contains(leaf, "дата") && !strings.Contains(leaf, "тип") &&
			!strings.Contains(leaf, "вид") && !isCompetencySentence(leaf) {
			return ColFIO
		}
	}

	return ColUnknown
}

func headerLeafLower(header string) string {
	h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(header, "\ufeff")))
	if idx := strings.LastIndex(h, " / "); idx >= 0 {
		if tail := strings.TrimSpace(h[idx+3:]); tail != "" {
			return tail
		}
	}
	return h
}

func hasPersonRoleHeader(leaf string) bool {
	if strings.Contains(leaf, "контактное лицо") || strings.Contains(leaf, "контактного лица") ||
		strings.Contains(leaf, "контактному лицу") || strings.Contains(leaf, "контактным лицом") ||
		strings.Contains(leaf, "контактном лице") ||
		strings.Contains(leaf, "физ. лицо") || strings.Contains(leaf, "физ. лица") ||
		strings.Contains(leaf, "физ. лицу") || strings.Contains(leaf, "физ. лицом") ||
		strings.Contains(leaf, "физ. лице") {
		return true
	}
	words := strings.FieldsFunc(leaf, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	enRoles := map[string]bool{
		"customer": true, "employee": true, "person": true,
		"owner": true, "assignee": true, "manager": true,
	}
	hasPersonaGuard := !strings.Contains(leaf, "персонал") && !strings.Contains(leaf, "персональн")
	for _, w := range words {
		if detector.IsPersonRoleWord(w) || enRoles[w] {
			return true
		}
		if hasPersonaGuard && (w == "персона" || w == "персоны" || w == "персоне" || w == "персону" || w == "персоной") {
			return true
		}
	}
	return false
}

// ParseColumnType converts string representation to ColumnType.
func ParseColumnType(s string) ColumnType {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "FIO", "NAME":
		return ColFIO
	case "LAST_NAME", "SURNAME":
		return ColLastName
	case "FIRST_NAME":
		return ColFirstName
	case "PATRONYMIC":
		return ColPatronymic
	case "SNILS":
		return ColSNILS
	case "INN":
		return ColINN
	case "PASSPORT":
		return ColPassport
	case "PHONE":
		return ColPhone
	case "BANK_CARD", "CARD":
		return ColCard
	case "BIRTHDAY", "DATE":
		return ColDate
	case "EMAIL", "MAIL":
		return ColEmail
	case "ADDRESS", "ADDR":
		return ColAddress
	case "GRADE":
		return ColGrade
	case "EMPLOYEE_ID", "TABEL", "TAB_NUM":
		return ColEmployeeID
	case "FREE_TEXT":
		return ColFreeText
	case "OMS":
		return ColOMS
	case "ID_DOC":
		return ColIDDoc
	case "OGRNIP":
		return ColOGRNIP
	case "VEHICLE":
		return ColVehicle
	case "NET_ID":
		return ColNetID
	case "ACCOUNT":
		return ColAccount
	case "SPECIAL":
		return ColSpecial
	case "SALARY":
		return ColSalary
	case "HIDDEN":
		return ColHidden
	case "ORG_NAME":
		return ColOrgName
	case "BANK_ACCOUNT":
		return ColBankAccount
	default:
		return ColUnknown
	}
}

// String returns the string representation of a ColumnType.
func (c ColumnType) String() string {
	switch c {
	case ColFIO:
		return "FIO"
	case ColLastName:
		return "LAST_NAME"
	case ColFirstName:
		return "FIRST_NAME"
	case ColPatronymic:
		return "PATRONYMIC"
	case ColSNILS:
		return "SNILS"
	case ColINN:
		return "INN"
	case ColPassport:
		return "PASSPORT"
	case ColPhone:
		return "PHONE"
	case ColCard:
		return "BANK_CARD"
	case ColDate:
		return "DATE"
	case ColEmail:
		return "EMAIL"
	case ColAddress:
		return "ADDRESS"
	case ColGrade:
		return "GRADE"
	case ColEmployeeID:
		return "EMPLOYEE_ID"
	case ColFreeText:
		return "FREE_TEXT"
	case ColOMS:
		return "OMS"
	case ColIDDoc:
		return "ID_DOC"
	case ColOGRNIP:
		return "OGRNIP"
	case ColVehicle:
		return "VEHICLE"
	case ColNetID:
		return "NET_ID"
	case ColAccount:
		return "ACCOUNT"
	case ColSpecial:
		return "SPECIAL"
	case ColSalary:
		return "SALARY"
	case ColHidden:
		return "HIDDEN"
	case ColOrgName:
		return "ORG_NAME"
	case ColBankAccount:
		return "BANK_ACCOUNT"
	default:
		return "UNKNOWN"
	}
}

func isSampleObviouslyNotPersonName(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	// Pure numeric or decimal score is never a person name
	isNum := true
	hasDigits := false
	for _, r := range trimmed {
		if unicode.IsDigit(r) {
			hasDigits = true
		} else if r != '.' && r != ',' && r != '%' && r != '-' && !unicode.IsSpace(r) {
			isNum = false
			break
		}
	}
	if hasDigits && isNum {
		return true
	}

	// Check for path or hierarchy characters
	if strings.ContainsAny(trimmed, `\/|>{}[]`) {
		return true
	}
	lower := strings.ToLower(trimmed)
	words := strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	orgExactMarkers := map[string]bool{
		"пао": true, "ооо": true, "зао": true, "ао": true, "оао": true,
		"филиал": true, "отдел": true, "департамент": true, "управление": true,
		"группа": true, "бюро": true, "служба": true, "участок": true,
		"цех": true, "дирекция": true, "сегмент": true, "блок": true,
		"сектор": true, "направление": true, "проект": true, "подразделение": true,
		"руководитель": true, "специалист": true, "инженер": true, "менеджер": true, "директор": true,
	}
	orgStemMarkers := []string{"структурн", "штатн", "должност"}
	statusStemMarkers := []string{
		"действу", "актив", "закрыт", "завершен", "согласован",
		"отклонен", "черновик", "архив", "аннулирован", "расторгнут",
	}
	for _, w := range words {
		if orgExactMarkers[w] {
			return true
		}
		for _, stem := range orgStemMarkers {
			if strings.HasPrefix(w, stem) {
				return true
			}
		}
		for _, stem := range statusStemMarkers {
			if strings.HasPrefix(w, stem) {
				return true
			}
		}
	}
	// Check for system IDs with numbers and dots (e.g. "100001.1", "01000.0001")
	if strings.Contains(trimmed, ".") {
		for _, r := range trimmed {
			if unicode.IsDigit(r) {
				return true
			}
		}
	}
	// Check length - Russian first name is rarely > 30 chars; FIO rarely > 60 chars
	if len([]rune(trimmed)) > 60 {
		return true
	}
	return false
}

func isAddressSample(v string) bool {
	lower := strings.ToLower(v)
	markers := []string{"ул.", "улица", "пр-кт", "проспект", "пер.", "переулок", "д.", "дом ", "кв.", "квартира", "корп.", "стр.", "шоссе", "б-р"}
	found := 0
	for _, m := range markers {
		if strings.Contains(lower, m) {
			found++
		}
	}
	if found >= 2 {
		return true
	}
	if found >= 1 && (strings.Contains(lower, "обл") || strings.Contains(lower, "г.") || strings.Contains(lower, "город")) {
		return true
	}
	// If 6-digit postal code, require at least one marker or city/region or federation keyword
	if rePostalPattern.MatchString(v) && (found >= 1 || strings.Contains(lower, "обл") || strings.Contains(lower, "г.") || strings.Contains(lower, "город") || strings.Contains(lower, "россия") || strings.Contains(lower, "федерация")) {
		return true
	}
	return false
}

func isFIOCellSample(v string) bool {
	if reFIOPattern.MatchString(v) || reMockFIOPattern.MatchString(v) {
		return true
	}
	if isSampleObviouslyNotPersonName(v) {
		return false
	}
	if detector.IsNameSurnameValid(v) || detector.IsNamePatronymicValid(v) {
		return true
	}
	matches := detector.FindTextMatches(v)
	return len(matches) == 1 && matches[0].EntityType == detector.EntityFIO &&
		matches[0].Start == 0 && matches[0].End == len(v)
}

var latinPersonFirstNames = map[string]bool{
	"ivan": true, "anna": true, "petr": true, "peter": true, "olga": true, "dmitry": true,
	"dmitri": true, "elena": true, "helen": true, "sergey": true, "sergei": true,
	"alex": true, "alexander": true, "alexandra": true, "alexey": true, "aleksey": true,
	"maria": true, "mary": true, "marie": true, "mikhail": true, "michael": true,
	"andrey": true, "andrei": true, "andrew": true, "nikolay": true, "nikolai": true,
	"nicholas": true, "vladimir": true, "pavel": true, "paul": true, "roman": true,
	"evgeny": true, "evgeniy": true, "eugene": true, "maxim": true, "maksim": true,
	"denis": true, "artem": true, "igor": true, "oleg": true, "anton": true,
	"viktor": true, "victor": true, "kirill": true, "konstantin": true, "vasily": true,
	"yury": true, "yuri": true, "boris": true, "stanislav": true, "ilya": true,
	"nikita": true, "vadim": true, "ruslan": true, "timur": true, "marat": true,
	"ekaterina": true, "katherine": true, "catherine": true, "kate": true,
	"tatiana": true, "tatyana": true, "svetlana": true, "natalya": true, "natalia": true,
	"natalie": true, "irina": true, "marina": true, "yulia": true, "julia": true,
	"anastasia": true, "daria": true, "darya": true, "ksenia": true, "valeria": true,
	"alina": true, "veronika": true, "polina": true, "nadezhda": true, "lyudmila": true,
	"galina": true, "valentina": true, "larisa": true, "oksana": true, "oxana": true,
	"john": true, "james": true, "robert": true, "william": true, "david": true,
	"richard": true, "joseph": true, "thomas": true, "charles": true, "daniel": true,
	"matthew": true, "anthony": true, "mark": true, "joshua": true, "kevin": true,
	"brian": true, "edward": true, "timothy": true, "jason": true, "jeffrey": true,
	"ryan": true, "jacob": true, "eric": true, "stephen": true, "justin": true,
	"benjamin": true, "samuel": true, "frank": true, "patrick": true, "jack": true,
	"henry": true, "adam": true, "nathan": true, "george": true, "harry": true,
	"oliver": true, "jennifer": true, "linda": true, "elizabeth": true, "sarah": true,
	"karen": true, "lisa": true, "sandra": true, "ashley": true, "emily": true,
	"laura": true, "emma": true, "olivia": true, "sophia": true, "sophie": true,
	"rachel": true, "victoria": true, "jane": true, "claire": true, "lucy": true,
	"chloe": true, "hannah": true, "grace": true, "isabella": true, "charlotte": true,
	"alsu": true, "aydar": true, "rustem": true, "leisan": true, "nurlan": true, "elchin": true,
}

var latinNonPersonWords = map[string]bool{
	"apple": true, "watch": true, "samsung": true, "galaxy": true, "sony": true,
	"bosch": true, "philips": true, "xiaomi": true, "iphone": true, "ipad": true,
	"macbook": true, "pro": true, "max": true, "ultra": true, "plus": true,
	"mini": true, "air": true, "book": true, "pad": true, "box": true,
	"card": true, "bank": true, "pay": true, "inc": true, "llc": true,
	"ltd": true, "corp": true, "group": true, "systems": true, "solutions": true,
	"studio": true, "tech": true, "shop": true, "store": true, "service": true,
	"cloud": true, "server": true, "street": true, "avenue": true, "road": true,
	"city": true, "product": true, "project": true, "item": true, "model": true,
	"version": true, "edition": true, "series": true, "new": true, "york": true,
	"london": true, "paris": true, "moscow": true, "red": true, "blue": true,
	"green": true, "black": true, "white": true,
}

var latinSurnameSuffixes = []string{
	"ov", "ova", "ev", "eva", "in", "ina", "sky", "skaya", "yuk", "chuk",
	"enko", "vich", "ovna", "evich", "idze", "shvili", "yan", "oglu", "kyzy", "gyzy",
}

func isLatinPersonName(v string) bool {
	if isSampleObviouslyNotPersonName(v) || !reLatinFIOPattern.MatchString(v) {
		return false
	}
	words := strings.Fields(v)
	hasEvidence := false
	for _, w := range words {
		low := strings.ToLower(w)
		if latinNonPersonWords[low] {
			return false
		}
		if latinPersonFirstNames[low] {
			hasEvidence = true
			continue
		}
		if len(low) >= 4 {
			for _, suf := range latinSurnameSuffixes {
				if strings.HasSuffix(low, suf) {
					hasEvidence = true
					break
				}
			}
		}
	}
	return hasEvidence
}

func samplesContainCompetingPII(samples []string, primary detector.EntityType) bool {
	for _, s := range samples {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		matches := detector.FindTextMatches(v)
		if len(matches) == 0 {
			continue
		}
		hasPrimary := false
		for _, m := range matches {
			if normalizeEntityCategory(m.EntityType) == primary {
				hasPrimary = true
				break
			}
		}
		if !hasPrimary {
			return true
		}
	}
	return false
}

func hasSignificantCompetingPII(samples []string, primary detector.EntityType, nonEmpty int) bool {
	competing := make(map[detector.EntityType]int)
	for _, s := range samples {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		matches := detector.FindTextMatches(v)
		if len(matches) == 0 {
			continue
		}
		seenInCell := make(map[detector.EntityType]bool)
		for _, m := range matches {
			cat := normalizeEntityCategory(m.EntityType)
			if cat != primary && !seenInCell[cat] {
				seenInCell[cat] = true
				competing[cat]++
				if competing[cat]*5 >= nonEmpty {
					return true
				}
			}
		}
	}
	return false
}

func matchesColumnThreshold(count, nonEmpty int, samples []string, category detector.EntityType) bool {
	if count == 0 || nonEmpty == 0 {
		return false
	}
	if count >= 3 {
		if count < nonEmpty && hasSignificantCompetingPII(samples, category, nonEmpty) {
			return false
		}
		return true
	}
	if count*2 < nonEmpty {
		return false
	}
	if count < nonEmpty && samplesContainCompetingPII(samples, category) {
		return false
	}
	return true
}

func hasMatchingSampleRatio(samples []string, matchFn func(string) bool) bool {
	nonEmpty := 0
	matched := 0
	for _, s := range samples {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		nonEmpty++
		if matchFn(v) {
			matched++
		}
	}
	return nonEmpty > 0 && matched > 0 && (matched*2 >= nonEmpty || matched >= 3)
}

// DetectColumnTypeWithSamples checks sample cell values (data-first) and header string to classify the column.
func DetectColumnTypeWithSamples(header string, samples []string) ColumnType {
	return detectColumnType(header, samples, newSampleScan(samples))
}

// detectColumnType is DetectColumnTypeWithSamples with the detector pass over the samples
// shared through scan, so the caller can reuse it for the free-text hint.
// innHeaderColumnType keeps a column whose header names an ИНН and whose values are mostly
// bare ten- or twelve-digit numbers ColINN, whatever their check digits: a ten-digit number
// with a wrong check digit fits a passport's 4+6 digits and used to make it ColPassport.
// Organizations' ИНН in such a column are hidden too (WRK-171), unlike in text. ok is false
// when the header is not an ИНН or the values are something else ("7707083893/770701001"):
// the usual rules decide then.
func innHeaderColumnType(header string, samples []string) (ct ColumnType, ok bool) {
	if DetectColumnType(header) != ColINN {
		return ColUnknown, false
	}
	n10, n12, nonEmpty := 0, 0, 0
	for _, s := range samples {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		nonEmpty++
		if !isPureNumber(v) {
			continue
		}
		switch len(detector.CleanDigits(v)) {
		case 10:
			n10++
		case 12:
			n12++
		}
	}
	if nonEmpty == 0 || (n10+n12)*2 <= nonEmpty {
		return ColUnknown, false
	}
	return ColINN, true
}

func detectColumnType(header string, samples []string, scan *sampleScan) ColumnType {
	// Open-text columns (comments, complaints, notes) are left untouched by default:
	// typing them by their samples would replace whole comments with one token.
	// The user can switch such a column to free-text search in the preview.
	if IsFreeTextHeader(header) {
		// A column of whole names or phones under "Текст" is still typed by content,
		// exactly as under a neutral header; prose stays untouched until the user
		// switches on free-text search.
		if !mostlyWholeValues(samples) {
			return ColUnknown
		}
		if ct := detectColumnType("", samples, scan); ct != ColUnknown && ct != ColFreeText {
			return ct
		}
		return ColUnknown
	}

	// A column titled ИНН holds taxpayer numbers, never passports.
	if ct, ok := innHeaderColumnType(header, samples); ok {
		return ct
	}

	// 1. Data-First Analysis: inspect data samples for high-confidence structured PII patterns
	// (Email, Phone, SNILS, INN-12, Passport, Address, Date, Russian Full FIO).
	// When strong patterns match the sample data, data takes priority over arbitrary header names
	// (supporting SQL query aliases, DWH columns, custom ERP/CRM headers, etc.).
	if len(samples) > 0 {
		skipIPv4DataFirst := isVersionHeader(header)

		emailCount := 0
		phoneCount := 0
		dateCount := 0
		snilsCount := 0
		passportCount := 0
		innCount := 0
		ogrnipCount := 0
		vehicleCount := 0
		netIDCount := 0
		accountCount := 0
		fioCount := 0
		addressCount := 0
		nonEmpty := 0

		for _, s := range samples {
			v := strings.TrimSpace(s)
			if v == "" {
				continue
			}
			nonEmpty++
			if reEmailPattern.MatchString(v) {
				emailCount++
			}
			isBare11ValidSNILS := len(v) == 11 && isPureNumber(v) && detector.ValidateSNILS(v) &&
				!strings.HasPrefix(v, "79") && !strings.HasPrefix(v, "89")
			if rePhonePattern.MatchString(v) && !isBare11ValidSNILS {
				phoneCount++
			}
			if reDatePattern.MatchString(v) {
				dateCount++
			}
			pure := isPureNumber(v)
			digits := ""
			if pure {
				digits = detector.CleanDigits(v)
			}
			if reSNILSPattern.MatchString(v) || (pure && len(digits) == 11 && detector.ValidateSNILS(v)) {
				snilsCount++
			}
			if reBare10Digits.MatchString(v) {
				if detector.ValidateINN10(v) {
					innCount++
				}
				if detector.ValidatePassportSeries(v[:4]) {
					passportCount++
				}
			} else if pure && rePassportPattern.MatchString(v) && len(digits) == 10 && detector.ValidatePassportSeries(digits[:4]) {
				passportCount++
			}
			if pure && detector.ValidateINN12(v) {
				innCount++
			}
			if pure && detector.ValidateOGRNIP(v) {
				ogrnipCount++
			}
			if detector.IsVehiclePlate(v) {
				vehicleCount++
			}
			if !skipIPv4DataFirst && detector.IsNetIDSample(v) {
				netIDCount++
			}
			if detector.IsAccountSample(v) {
				accountCount++
			}
			if isFIOCellSample(v) {
				fioCount++
			}
			if isAddressSample(v) {
				addressCount++
			}
		}

		if nonEmpty > 0 {
			if matchesColumnThreshold(emailCount, nonEmpty, samples, detector.EntityEmail) {
				return ColEmail
			}
			if matchesColumnThreshold(phoneCount, nonEmpty, samples, detector.EntityPhone) {
				return ColPhone
			}
			if matchesColumnThreshold(snilsCount, nonEmpty, samples, detector.EntitySNILS) {
				return ColSNILS
			}
			innOK := matchesColumnThreshold(innCount, nonEmpty, samples, detector.EntityINN)
			passOK := matchesColumnThreshold(passportCount, nonEmpty, samples, detector.EntityPassport)
			if innOK && passOK {
				if passportCount > innCount {
					return ColPassport
				}
				if innCount > passportCount {
					return ColINN
				}
				switch DetectColumnType(header) {
				case ColPassport:
					return ColPassport
				case ColPhone:
					return ColPhone
				}
				return ColINN
			}
			if innOK {
				return ColINN
			}
			if matchesColumnThreshold(ogrnipCount, nonEmpty, samples, detector.EntityOGRNIP) {
				return ColOGRNIP
			}
			if passOK {
				return ColPassport
			}
			if matchesColumnThreshold(vehicleCount, nonEmpty, samples, detector.EntityVehicle) {
				return ColVehicle
			}
			if matchesColumnThreshold(netIDCount, nonEmpty, samples, detector.EntityNetID) {
				return ColNetID
			}
			if matchesColumnThreshold(accountCount, nonEmpty, samples, detector.EntityAccount) {
				return ColAccount
			}
			if matchesColumnThreshold(fioCount, nonEmpty, samples, detector.EntityFIO) {
				return ColFIO
			}
			if matchesColumnThreshold(addressCount, nonEmpty, samples, detector.EntityAddress) {
				return ColAddress
			}
			if matchesColumnThreshold(dateCount, nonEmpty, samples, detector.EntityDate) {
				return ColDate
			}
		}
	}

	// 2. Header-Based Analysis: If data samples didn't match structured patterns (e.g. single-word names,
	// employee IDs, grades, or empty samples), analyze the column header.
	ct := DetectColumnType(header)

	// Reclassify "Логин"/"Login" from ColEmail to ColAccount when non-empty samples contain no emails
	// and instead look like @handles or simple usernames. Empty samples stay ColEmail.
	if ct == ColEmail && len(samples) > 0 {
		hLower := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(header, "\ufeff")))
		if strings.Contains(hLower, "логин") || strings.Contains(hLower, "login") {
			nonEmpty := 0
			emailSampleCount := 0
			simpleLoginCount := 0
			for _, s := range samples {
				v := strings.TrimSpace(s)
				if v == "" {
					continue
				}
				nonEmpty++
				if reEmailPattern.MatchString(v) {
					emailSampleCount++
				} else if detector.IsSimpleLoginSample(v) {
					simpleLoginCount++
				}
			}
			if nonEmpty > 0 && emailSampleCount == 0 && simpleLoginCount*2 >= nonEmpty {
				ct = ColAccount
			}
		}
	}

	// If header heuristic identified a person name (First/Last/Patronymic/FIO), validate against samples.
	// Columns like "Имя штатной единицы" or "Имя структурного подразделения" contain digits or org words.
	if ct == ColFirstName || ct == ColLastName || ct == ColPatronymic || ct == ColFIO {
		invalidCount := 0
		nonEmpty := 0
		for _, s := range samples {
			v := strings.TrimSpace(s)
			if v == "" {
				continue
			}
			nonEmpty++
			if isSampleObviouslyNotPersonName(v) {
				invalidCount++
			}
		}
		if nonEmpty > 0 && invalidCount*2 > nonEmpty {
			ct = ColUnknown
		}
	}

	// Disqualify false positive INN if samples are present and non-empty,
	// but none of them are 10-12 digit numbers (e.g. single-digit test scores "8", "4", "9").
	if ct == ColINN && len(samples) > 0 {
		nonEmpty := 0
		validINNCount := 0
		for _, s := range samples {
			v := strings.TrimSpace(s)
			if v == "" {
				continue
			}
			nonEmpty++
			if isPureNumber(v) {
				digits := detector.CleanDigits(v)
				if (len(digits) == 10 || len(digits) == 12) && (detector.ValidateINN12(v) || len(digits) == 10) {
					validINNCount++
				}
			}
		}
		if nonEmpty > 0 && validINNCount == 0 {
			ct = ColUnknown
		}
	}

	// Disqualify false positive Date if samples are present and non-empty,
	// but all non-empty samples are short numeric scores (e.g. "2.5", "1", "3.5") or text that fails date parsing.
	if ct == ColDate && len(samples) > 0 {
		nonEmpty := 0
		numericScoreCount := 0
		validDateCount := 0
		for _, s := range samples {
			v := strings.TrimSpace(s)
			if v == "" {
				continue
			}
			nonEmpty++
			if reDatePattern.MatchString(v) {
				validDateCount++
			} else if isNumericScoreOrRating(v) {
				numericScoreCount++
			}
		}
		if nonEmpty > 0 && validDateCount == 0 && numericScoreCount == nonEmpty {
			ct = ColUnknown
		}
	}

	// «Должность /профессия (разряд, категория)» holds job titles; it is a grade
	// column only when the titles carry the rank («Слесарь 4 разряда»).
	if ct == ColGrade && isJobTitleRankHeader(strings.ToLower(strings.TrimSpace(header))) &&
		!keepJobTitleGrade(samples) {
		ct = ColUnknown
	}

	if ct == ColUnknown {
		leaf := headerLeafLower(header)
		if (strings.Contains(strings.ToLower(header), "код подразделения") || strings.Contains(leaf, "код подразделения")) &&
			hasMatchingSampleRatio(samples, reDeptCodeSample.MatchString) {
			return ColPassport
		}
		if leaf == "name" && hasMatchingSampleRatio(samples, func(v string) bool {
			return isFIOCellSample(v) || isLatinPersonName(v)
		}) {
			return ColFIO
		}
		if sn := detectSplitNameColumn(append([]string{header}, samples...)); sn != ColUnknown {
			return sn
		}
		if !isVersionHeader(header) {
			if fb := detectFallbackColumnType(scan); fb != ColUnknown {
				return fb
			}
		}
		if isOrgNameHeader(leaf) || hasAnySample(samples, containsEntrepreneurName) {
			return ColOrgName
		}
	}

	return ct
}

// ResolveColumnTypesWithSamples determines ColumnTypes considering headers, sample rows, and options overrides.
func ResolveColumnTypesWithSamples(headers []string, sampleRows [][]string, options map[string]interface{}) []ColumnType {
	colTypes, _ := resolveColumnTypes(headers, sampleRows, options, false)
	return colTypes
}

// ResolveColumnTypesAndHints is ResolveColumnTypesWithSamples that also returns a free-text
// hint for every column left ColUnknown whose sample cells hold PII (see ColumnTextHint).
// Columns are checked in parallel; a column typed by the user through options gets no hint.
func ResolveColumnTypesAndHints(headers []string, sampleRows [][]string, options map[string]interface{}) ([]ColumnType, []ColumnTextHint) {
	return resolveColumnTypes(headers, sampleRows, options, true)
}

// resolveColumnTypes types the columns in parallel; withHints adds the free-text hints,
// which cost a detector pass over open-text columns and are needed only when a file is opened.
func resolveColumnTypes(headers []string, sampleRows [][]string, options map[string]interface{}, withHints bool) ([]ColumnType, []ColumnTextHint) {
	colTypes := make([]ColumnType, len(headers))
	hints := make([]*ColumnTextHint, len(headers))

	var colMapByName map[string]string
	if options != nil {
		if m, ok := options["columns"].(map[string]string); ok {
			colMapByName = m
		} else if m, ok := options["columns"].(map[string]interface{}); ok {
			colMapByName = make(map[string]string, len(m))
			for k, v := range m {
				if vs, ok := v.(string); ok {
					colMapByName[k] = vs
				}
			}
		}
	}

	forEachColumn(len(headers), func(i int) {
		rawH := headers[i]
		h := strings.TrimPrefix(rawH, "\ufeff")
		if colMapByName != nil {
			cleanLower := strings.ToLower(strings.TrimSpace(h))
			for _, key := range []string{h, rawH, cleanLower} {
				if typeStr, ok := colMapByName[key]; ok {
					colTypes[i] = ParseColumnType(typeStr)
					return
				}
			}
		}
		samples := columnSamples(sampleRows, i)
		scan := newSampleScan(samples)
		colTypes[i] = detectColumnType(h, samples, scan)
		if withHints && colTypes[i] == ColUnknown && len(samples) > 0 {
			if hint, ok := scan.textHint(); ok {
				hint.ColumnIndex = i + 1
				hints[i] = &hint
			}
		}
	})

	var out []ColumnTextHint
	for _, h := range hints {
		if h != nil {
			out = append(out, *h)
		}
	}
	return colTypes, out
}

// ColumnTypeToTokenType maps ColumnType to anonymizer.TokenType for semantic tokens.
func ColumnTypeToTokenType(ct ColumnType) (anonymizer.TokenType, bool) {
	switch ct {
	case ColFIO:
		return anonymizer.TokenFIO, true
	case ColLastName:
		return anonymizer.TokenLastName, true
	case ColFirstName:
		return anonymizer.TokenFirstName, true
	case ColPatronymic:
		return anonymizer.TokenPatronymic, true
	case ColPassport:
		return anonymizer.TokenPassport, true
	case ColSNILS:
		return anonymizer.TokenSNILS, true
	case ColINN:
		return anonymizer.TokenINN, true
	case ColPhone:
		return anonymizer.TokenPhone, true
	case ColEmail:
		return anonymizer.TokenEmail, true
	case ColAddress:
		return anonymizer.TokenAddress, true
	case ColCard:
		return anonymizer.TokenCard, true
	case ColDate:
		return anonymizer.TokenDate, true
	case ColGrade:
		return anonymizer.TokenGrade, true
	case ColEmployeeID:
		return anonymizer.TokenEmployeeID, true
	case ColOMS:
		return anonymizer.TokenOMS, true
	case ColIDDoc:
		return anonymizer.TokenIDDoc, true
	case ColOGRNIP:
		return anonymizer.TokenOGRNIP, true
	case ColVehicle:
		return anonymizer.TokenVehicle, true
	case ColNetID:
		return anonymizer.TokenNetID, true
	case ColAccount:
		return anonymizer.TokenAccount, true
	case ColSpecial:
		return anonymizer.TokenSpecial, true
	case ColSalary:
		return anonymizer.TokenSalary, true
	case ColHidden:
		return anonymizer.TokenHidden, true
	case ColBankAccount:
		return anonymizer.TokenBankAcct, true
	default:
		return "", false
	}
}

// EntityTypeToTokenType maps detector entity type strings to anonymizer.TokenType.
func EntityTypeToTokenType(entityType string) anonymizer.TokenType {
	switch strings.ToUpper(strings.TrimSpace(entityType)) {
	case string(detector.EntityFIO), "NAME":
		return anonymizer.TokenFIO
	case string(detector.EntityLastName):
		return anonymizer.TokenLastName
	case string(detector.EntityFirstName):
		return anonymizer.TokenFirstName
	case string(detector.EntityPatronymic):
		return anonymizer.TokenPatronymic
	case string(detector.EntityPassport):
		return anonymizer.TokenPassport
	case string(detector.EntityPhone):
		return anonymizer.TokenPhone
	case string(detector.EntitySNILS):
		return anonymizer.TokenSNILS
	case string(detector.EntityINN):
		return anonymizer.TokenINN
	case string(detector.EntityCard), "CARD":
		return anonymizer.TokenCard
	case string(detector.EntityEmail):
		return anonymizer.TokenEmail
	case string(detector.EntityBirthday), string(detector.EntityDate):
		return anonymizer.TokenDate
	case string(detector.EntityAddress):
		return anonymizer.TokenAddress
	case string(detector.EntityEmployeeID), "TABEL":
		return anonymizer.TokenEmployeeID
	case string(detector.EntityGrade):
		return anonymizer.TokenGrade
	case string(detector.EntityOMS):
		return anonymizer.TokenOMS
	case string(detector.EntityIDDoc):
		return anonymizer.TokenIDDoc
	case string(detector.EntityOGRNIP):
		return anonymizer.TokenOGRNIP
	case string(detector.EntityVehicle):
		return anonymizer.TokenVehicle
	case string(detector.EntityNetID):
		return anonymizer.TokenNetID
	case string(detector.EntityAccount):
		return anonymizer.TokenAccount
	case string(detector.EntitySpecial):
		return anonymizer.TokenSpecial
	default:
		return anonymizer.TokenFIO
	}
}

// TokenTypeForMatch returns the token type of a fragment found in text. A 20-digit
// number found as a card is a bank account and gets the account token.
func TokenTypeForMatch(entityType, value string) anonymizer.TokenType {
	if strings.EqualFold(entityType, string(detector.EntityCard)) && len(detector.CleanDigits(value)) == 20 {
		return anonymizer.TokenBankAcct
	}
	return EntityTypeToTokenType(entityType)
}

func entityTypeToTokenType(entityType string) anonymizer.TokenType {
	return EntityTypeToTokenType(entityType)
}

// BuildDisabledMap creates a set of 1-based disabled column indices from options,
// taking into account sheet-specific overrides in disabled_columns_by_sheet.
func BuildDisabledMap(sheetName string, options map[string]interface{}) map[int]bool {
	disabledMap := make(map[int]bool)
	if options == nil {
		return disabledMap
	}

	hasSheetSpecific := false
	if bySheet, ok := options["disabled_columns_by_sheet"].(map[string][]int); ok && len(bySheet) > 0 {
		if dList, found := bySheet[sheetName]; found {
			hasSheetSpecific = true
			for _, colIdx := range dList {
				disabledMap[colIdx] = true
			}
		}
	} else if bySheetIntf, ok := options["disabled_columns_by_sheet"].(map[string]interface{}); ok && len(bySheetIntf) > 0 {
		if sheetVal, found := bySheetIntf[sheetName]; found {
			hasSheetSpecific = true
			if dList, ok := sheetVal.([]int); ok {
				for _, colIdx := range dList {
					disabledMap[colIdx] = true
				}
			} else if dInterface, ok := sheetVal.([]interface{}); ok {
				for _, itm := range dInterface {
					if n, ok := itm.(int); ok {
						disabledMap[n] = true
					} else if f, ok := itm.(float64); ok {
						disabledMap[int(f)] = true
					}
				}
			}
		}
	}

	if !hasSheetSpecific {
		if dList, ok := options["disabled_columns"].([]int); ok {
			for _, colIdx := range dList {
				disabledMap[colIdx] = true
			}
		} else if dInterface, ok := options["disabled_columns"].([]interface{}); ok {
			for _, itm := range dInterface {
				if n, ok := itm.(int); ok {
					disabledMap[n] = true
				} else if f, ok := itm.(float64); ok {
					disabledMap[int(f)] = true
				}
			}
		}
	}

	return disabledMap
}

// wholeValueMinShare is the share of non-empty cells that must each be one whole PII
// value before a column under an open-text header is typed by content.
const wholeValueMinShare = 0.8

// mostlyWholeValues reports a column where nearly every cell is a single whole PII
// value (a name, a phone), not text that mentions one.
func mostlyWholeValues(samples []string) bool {
	nonEmpty, whole := 0, 0
	for _, s := range samples {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		nonEmpty++
		if isFIOCellSample(v) {
			whole++
			continue
		}
		if m := detector.FindTextMatches(v); len(m) == 1 && nonSpaceRuneCount(m[0].Value)*5 >= nonSpaceRuneCount(v)*4 {
			whole++
		}
	}
	return nonEmpty >= 3 && float64(whole) >= wholeValueMinShare*float64(nonEmpty)
}
