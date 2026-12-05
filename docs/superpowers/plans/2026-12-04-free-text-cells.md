# Частичная деперсонализация ячеек (свободный текст) — план реализации

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** в табличных форматах заменять токенами только найденные ПД внутри текста ячейки (столбцы «Свободный текст»), с автоопределением, ручным выбором режима столбца в UI и распознаванием «Имя Фамилия» в падежах.

**Architecture:** новый `ColFreeText` в `pkg/formats`; ячейка такого столбца проходит через `detector.FindTextMatches`, найденные фрагменты заменяются токенами `TokenSession`, в `.depmap` пишутся пары «токен → фрагмент». Режимы столбцов из UI приходят картой `ColumnModesBySheet` и накладываются на автоопределённые типы одной функцией `ApplyColumnModes`, которую вызывают все обработчики и предпросмотр. Детектор получает словарь имён с падежами и правило «Имя Фамилия / Фамилия Имя».

**Tech Stack:** Go 1.23 (`-mod=vendor`), Wails v2, Svelte 5 (runes), Tailwind v4.

**Spec:** `docs/superpowers/specs/2026-12-04-free-text-cells-design.md`

## Global Constraints

- Только стратегия токенов. Ветки `StrategyDelete` / `StrategySynthetic` в обработчиках не трогать и не расширять; для них `ColFreeText` ведёт себя как сейчас ведёт любой тип в этих ветках.
- Формат токена не меняется: `[<TokenType>_NNNN]` (`[ФИО_0001]`, `[Тел_0002]`).
- В `.depmap` для свободного текста — только пары «токен → фрагмент», никогда весь текст ячейки.
- Строковое имя типа: `FREE_TEXT`; режимы столбца: `"auto"`, `"free_text"`, `"off"`; индексы столбцов 1-based.
- Ключ опций обработчиков: `column_modes_by_sheet` (`map[string]map[int]string`; лист `""` для CSV).
- Air-gapped: никаких внешних запросов, CDN. Go-зависимости не добавлять.
- Версия **1.20.0** синхронно: `internal/version/version.go`, `frontend/package.json`, `Makefile`.
- Проверки после каждой задачи с Go: `go test -mod=vendor ./...`; с фронтендом: `npm --prefix frontend run check` и `npm --prefix frontend run build`.
- Ветка: `feat/<linear-id>-free-text-cells` (id из Linear); микро-коммиты, PR — только в конце.

## Review Focus

1. **Многобайтные смещения.** Кириллица + эмодзи/«ё» в ячейке: замены по байтовым `Start/End` не должны рвать руны. → тест `TestProcessFreeTextCell_MultibyteOffsets` (Task 2).
2. **Одно значение дважды в ячейке и в разных строках** → один и тот же токен, одна пара в depmap. → `TestProcessFreeTextCell_RepeatedValue` (Task 2), `TestFreeTextRoundTrip_XLSX` проверяет число пар (Task 3).
3. **Повторная обработка уже обработанного файла:** токены `[ФИО_0001]` внутри текста не должны снова токенизироваться. → `TestProcessFreeTextCell_KeepsExistingTokens` (Task 2).
4. **Ложные ФИО от нового правила:** начало предложения, топонимы, организации («Ростелеком Москва», «Пётр Первый», «Анна Каренина» допустимо ловится — это ФИО по форме). → `TestNameSurname_FalsePositives` (Task 1).
5. **Ручной режим после смены листа / открытия другого файла:** режимы не должны «протекать» на другой лист или файл. → проверка `tableState.reset()` очищает `columnModesBySheet` и ключ по имени листа (Task 5, шаг ручной проверки + `svelte-check`).

---

### Task 1: Детектор — «Имя Фамилия» в падежах

**Files:**
- Create: `pkg/detector/names.go` (словарь имён + падежные формы)
- Create: `pkg/detector/names_test.go`
- Modify: `pkg/detector/text.go` (новое правило в блоке FIO, ~строки 537–543)

**Interfaces:**
- Produces: `func IsFirstNameForm(word string) bool` — слово (с заглавной, любая «е/ё») является падежной формой имени из словаря; `func IsSurnameForm(word string) bool` — слово похоже на фамилию по суффиксу; `func findNameSurnameWindows(text string, n int) [][2]int`; `func IsNameSurnameValid(s string) bool` (принимает 2 или 3 слова). Сущность — существующая `EntityFIO`.

- [ ] **Step 1: Написать падающие тесты** в `names_test.go`:

```go
func TestNameSurname_Declensions(t *testing.T) {
	cases := map[string]string{
		"Перезвоните Иванову Петру по номеру":   "Иванову Петру",
		"передать Анне Смирновой срочно":         "Анне Смирновой",
		"со слов Петрова Сергея, клиент жалуется": "Петрова Сергея",
		"встреча с Ивановым Петром завтра":       "Ивановым Петром",
		"Мария Кузнецова звонила":                "Мария Кузнецова",
		"Ольге Белых передали":                   "Ольге Белых",
		"Сергей Петровский-Ковалёв подписал":     "Сергей Петровский-Ковалёв",
	}
	for text, want := range cases {
		got := fioValues(FindTextMatches(text))
		if !slices.Contains(got, want) { t.Errorf("%q: want FIO %q, got %v", text, want, got) }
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
	} {
		if got := fioValues(FindTextMatches(text)); len(got) != 0 { t.Errorf("%q: unexpected FIO %v", text, got) }
	}
}

func TestIsFirstNameForm(t *testing.T) {
	for _, w := range []string{"Пётр", "Петр", "Петра", "Петру", "Петром", "Петре", "Анна", "Анны", "Анне", "Анну", "Анной", "Сергей", "Сергею", "Мария", "Марии", "Марию", "Ильи", "Никите", "Любови"} {
		if !IsFirstNameForm(w) { t.Errorf("%q should be a first-name form", w) }
	}
	for _, w := range []string{"Москва", "Первый", "Иванов", "Клиент"} {
		if IsFirstNameForm(w) { t.Errorf("%q must not be a first-name form", w) }
	}
}
```

`fioValues` — локальный хелпер теста: значения матчей с `EntityType == EntityFIO`.

- [ ] **Step 2: Запустить — должны упасть**

Run: `go test -mod=vendor ./pkg/detector -run 'NameSurname|FirstNameForm' -v`
Expected: FAIL (`undefined: IsFirstNameForm`).

- [ ] **Step 3: Реализовать `names.go`**

- Словарь ~400–600 распространённых русских имён (мужских и женских, включая уменьшительные полные формы вроде «Любовь», «Илья», «Никита»). Хранить именительный падеж; падежные формы генерировать при `init()` в `map[string]struct{}` (ключ — нижний регистр, «ё»→«е»):
  - мужские на согласный: `+а, +у, +ом, +е` (Пётр → Петра/Петру/Петром/Петре — беглая «ё/е»: для «Пётр» добавить явное исключение);
  - на `-й`: `-я, -ю, -ем, -е` (Сергей, Андрей, Николай, Алексей, Евгений → `-ии` в предложном не нужно);
  - на `-ий`: `-ия, -ию, -ием, -ии` (Валерий, Юрий, Дмитрий — Дмитрия…);
  - на `-а/-я` (жен. и Илья/Никита/Кузьма): `-ы/-и, -е, -у/-ю, -ой/-ей` (Анна, Ольга → Ольги, Мария → Марии/Марию/Марией, Илья → Ильи/Илье/Илью/Ильёй);
  - на `-ь` (Любовь, Игорь): Любовь → Любови/Любовью; Игорь → Игоря/Игорю/Игорем/Игоре.
- `IsSurnameForm(w)`: слово с заглавной (допускается дефис: обе части с заглавной), длина ≥ 3, нижний регистр оканчивается на одну из основ `ов, ев, ёв, ин, ын, ский, цкий, ской, ых, их, ко, ук, юк, енко, ман` + допустимое падежное окончание из `"" , а, у, ым, ом, е, ой, ою, у, ы, ого, ому, им, ая, ую, ий, ее` — достаточно проверить, что после отрезания окончания остаётся основа с этим суффиксом. Не фамилия, если слово в стоп-списке (`москва, россия, ростелеком, сбербанк, петербург, санкт, первый, второй, новый, великий` и т. п. — список в файле, легко расширяемый).
- Слово-кандидат: `[А-ЯЁ][а-яё]+(?:-[А-ЯЁ][а-яё]+)?`.
- `IsNameSurnameValid(s)`: 2 слова — (имя, фамилия) или (фамилия, имя); 3 слова — «Фамилия Имя Отчество» или «Имя Отчество Фамилия», где отчество проверяется по окончаниям из `ReFIOPatronymic` (падежные формы). Одиночные слова не принимаются.

- [ ] **Step 4: Подключить правило** в `FindTextMatchesWithOptions` после `ReFIOInitials2` (строка ~543) как **слабое** правило (`weak = true … weak = false`), чтобы не перекрывать уже найденные ФИО/адреса:

```go
weak = true
addIndexMatches(findNameSurnameWindows(text, 3), EntityFIO, IsNameSurnameValid)
addIndexMatches(findNameSurnameWindows(text, 2), EntityFIO, IsNameSurnameValid)
weak = false
```

Сначала 3-словная (полное ФИО в падеже), затем 2-словная; `weak` не даст им пересечься с уже найденным.
Внимание: Go-регулярки не находят пересекающиеся совпадения — «Клиент Иванову Петру» даст пару «Клиент Иванову» (невалидна), и «Иванову Петру» пропадёт. Поэтому для 2-словного правила не использовать `addRegexMatches` по одному проходу: написать `findNameSurnameWindows(text string, n int) [][2]int` — находит все слова по `ReNameSurname`-шаблону одного слова, и для каждой позиции отдаёт окно из n подряд идущих слов, разделённых только пробелами (скользящее окно). `addIndexMatches` — небольшой рефакторинг `addRegexMatches`: общий хвост (trim, boundary, weak, validate, append) выносится в функцию, принимающую готовые `[start,end]`. Регулярки `ReNameSurname/ReNameSurname3` тогда не нужны — убрать их из Interfaces.

- [ ] **Step 5: Прогнать тесты детектора целиком**

Run: `go test -mod=vendor ./pkg/detector/... -v`
Expected: PASS, включая существующие `text_test.go`, `coverage_test.go`.

- [ ] **Step 6: Прогнать тесты форматов (DOCX/ODT/TXT/PDF используют детектор)**

Run: `go test -mod=vendor ./pkg/formats/...`
Expected: PASS. Если упал тест из-за нового легитимного ФИО в фикстуре — обновить ожидание и указать это в сообщении коммита.

- [ ] **Step 7: Коммит**

```bash
git add pkg/detector/names.go pkg/detector/names_test.go pkg/detector/text.go
git commit -m "feat(detector): recognize name+surname pairs in any grammatical case"
```

---

### Task 2: Тип `ColFreeText`, обработка ячейки, автоопределение, режимы

**Files:**
- Modify: `pkg/formats/columns.go`
- Create: `pkg/formats/freetext.go`
- Create: `pkg/formats/freetext_test.go`

**Interfaces:**
- Consumes: `detector.FindTextMatches(text string) []detector.TextMatch` (Task 1 улучшает), `EntityTypeToTokenType`, `(*anonymizer.TokenSession).GenerateToken`, `(*depmap.DepMap).Put(token, original string)`.
- Produces:
  - `const ColFreeText ColumnType` (после `ColEmployeeID`), `String()` → `"FREE_TEXT"`, `ParseColumnType("FREE_TEXT") == ColFreeText`.
  - `type TokenPair struct{ Token, Original string }`
  - `func ProcessFreeTextCell(ts *anonymizer.TokenSession, val string) (string, []TokenPair)`
  - `func ApplyCell(ts *anonymizer.TokenSession, colType ColumnType, val string, dm *depmap.DepMap) (newVal string, changed bool)` — путь стратегии токенов: обычный тип → `ts.GenerateToken` + `dm.Put(token, val)`; `ColFreeText` → `ProcessFreeTextCell` + `dm.Put` по каждой паре; `ColUnknown`/пусто → `(val, false)`. `dm` может быть `nil`.
  - `func ApplyColumnModes(sheetName string, colTypes []ColumnType, options map[string]interface{})` — читает `options["column_modes_by_sheet"]` (`map[string]map[int]string`; терпеть `map[string]interface{}` из JSON, как это делает разбор `disabled_columns_by_sheet`), `free_text` → `colTypes[i-1] = ColFreeText`, `off` → `ColUnknown`; индексы вне диапазона игнорируются.
  - `func IsFreeTextHeader(header string) bool`

- [ ] **Step 1: Падающие тесты** в `freetext_test.go`:

```go
func TestProcessFreeTextCell_ReplacesOnlyPII(t *testing.T) {
	ts := anonymizer.NewTokenSession("s")
	got, pairs := ProcessFreeTextCell(ts, "Перезвоните Иванову Петру по номеру 8-916-123-45-67")
	want := "Перезвоните [ФИО_0001] по номеру [Тел_0001]"
	if got != want { t.Fatalf("got %q want %q", got, want) }
	if len(pairs) != 2 || pairs[0].Original == "" { t.Fatalf("pairs %v", pairs) }
}
func TestProcessFreeTextCell_NoPII(t *testing.T)            // текст без ПД → без изменений, pairs пуст
func TestProcessFreeTextCell_RepeatedValue(t *testing.T)    // "Иванов Пётр Сергеевич ... Иванов Пётр Сергеевич" → оба места один токен; уникальных пар 1
func TestProcessFreeTextCell_MultibyteOffsets(t *testing.T) // "Ёлка 🎄, тел. +7 916 123-45-67 — ок" → utf8.ValidString(result) и "🎄" сохранён
func TestProcessFreeTextCell_Multiline(t *testing.T)        // "строка1\nemail a@b.ru\nстрока3" → переводы строк сохранены
func TestProcessFreeTextCell_KeepsExistingTokens(t *testing.T) // "уже [ФИО_0001] и [Тел_0002]" → без изменений
func TestApplyCell_FreeTextWritesPairsOnly(t *testing.T) {
	dm := depmap.New("tokens") // сигнатура — по pkg/depmap
	ts := anonymizer.NewTokenSession("s")
	val := "Клиент Иванов Пётр Сергеевич, email ivanov@mail.ru"
	newVal, changed := ApplyCell(ts, ColFreeText, val, dm)
	// changed == true; в dm ровно 2 записи; ни одно значение в dm не равно val
}
func TestApplyColumnModes(t *testing.T) // free_text/off/вне диапазона/другой лист не влияет/JSON-форма map[string]interface{}
func TestDetect_FreeTextHeaderBeatsSamples(t *testing.T) {
	samples := []string{"Иванов Иван Иванович", "Петров Пётр Петрович просил перезвонить"}
	if got := DetectColumnTypeWithSamples("Комментарий", samples); got != ColFreeText { t.Fatalf("got %v", got) }
	if got := DetectColumnTypeWithSamples("ФИО", samples[:1]); got != ColFIO { t.Fatalf("got %v", got) }
}
func TestDetect_FreeTextByContent(t *testing.T)     // заголовок "Поле 7", ≥60% значений из ≥4 слов, в одном есть телефон → ColFreeText
func TestDetect_LongTextWithoutPII(t *testing.T)    // "Должность"/длинные фразы без ПД → не ColFreeText
func TestIsFreeTextHeader(t *testing.T)             // "Комментарий", "Описание обращения", "Примечание", "Суть жалобы", "Comment", "Доп. информация" → true; "ФИО", "Телефон", "Должность" → false
```

- [ ] **Step 2: Запустить — должны упасть**

Run: `go test -mod=vendor ./pkg/formats -run 'FreeText|ApplyCell|ApplyColumnModes|Detect_FreeText|Detect_LongText' -v`
Expected: FAIL (`undefined: ColFreeText`).

- [ ] **Step 3: Реализовать в `freetext.go` и `columns.go`**

- `ProcessFreeTextCell`: матчи `FindTextMatches(val)`; отбросить матчи, пересекающиеся с существующими токенами (`reBracketedTokenInText` из `formats.go`); заменять с конца по `Start/End`; тип токена `EntityTypeToTokenType(string(m.EntityType))`; оригинал — `m.Value`. Пары — уникальные по токену, в порядке появления.
- `IsFreeTextHeader`: нижний регистр, слова через `strings.FieldsFunc` (как `hasWord`), слово начинается с одной из основ: `коммент, описан, примечан, пояснен, обращен, сообщен, жалоб, текст, суть, заметк, comment, descr, note, remark, message`; плюс подстрока `доп. информ` / `доп информ` / `дополнительн информ`. Для иерархических заголовков (`A / B`) проверять лист (как `DetectColumnType`).
- `DetectColumnTypeWithSamples`: в самом начале, **до** data-first анализа: `if IsFreeTextHeader(header) { return ColFreeText }`. В самом конце, перед возвратом `ColUnknown`: если ≥ 60 % непустых образцов содержат ≥ 4 слов и хотя бы в одном `FindTextMatches` не пуст → `ColFreeText`. Константы: `freeTextMinWords = 4`, `freeTextMinShare = 0.6`.
- `ColumnTypeToTokenType(ColFreeText)` → `("", false)` — существующий `default` уже так делает; добавить явный case для читаемости не нужно.

- [ ] **Step 4: Тесты проходят**

Run: `go test -mod=vendor ./pkg/formats/... -v`
Expected: PASS, включая существующие тесты детекции столбцов (`columns_test.go`, `dgph_test.go`). Если существующий тест ожидал `ColFIO` для столбца с заголовком из списка свободного текста — это и есть исправляемый баг; обновить ожидание с комментарием.

- [ ] **Step 5: Коммит**

```bash
git add pkg/formats/freetext.go pkg/formats/freetext_test.go pkg/formats/columns.go
git commit -m "feat(formats): add FREE_TEXT column type with in-cell token replacement"
```

---

### Task 3: Обработчики таблиц, опция процессора, round-trip восстановления

**Files:**
- Modify: `internal/domain/options.go` (поле `ColumnModesBySheet`)
- Modify: `internal/service/processor/processor.go:287-297` (ключ `column_modes_by_sheet`)
- Modify: `pkg/formats/excel_handler.go`, `xlsb_handler.go`, `xls_handler.go`, `ods_handler.go` (оба пути: ~254 и ~977), `csv_handler.go` (4 места)
- Create: `pkg/formats/freetext_roundtrip_test.go`

**Interfaces:**
- Consumes: `ApplyCell`, `ApplyColumnModes` (Task 2).
- Produces: `domain.ProcessOptions.ColumnModesBySheet map[string]map[int]string` с json-тегом `columnModesBySheet,omitempty`.

- [ ] **Step 1: Падающие round-trip тесты** в `freetext_roundtrip_test.go` для XLSX, ODS, CSV (XLS/XLSB — через существующие фикстуры, если есть генератор; иначе только юнит на `ApplyColumnModes` уже покрыт):

```go
func TestFreeTextRoundTrip_XLSX(t *testing.T) {
	// таблица: "ФИО" | "Комментарий" | "Поле"
	// строка: "Иванов Пётр Сергеевич" | "Перезвоните Иванову Петру, тел. 8-916-123-45-67" | "без ПД"
	// Process со strategy=tokens и depmap → ячейка комментария == "Перезвоните [ФИО_000N], тел. [Тел_000M]"
	// столбец "Поле" не изменён
	// RestoreExcel тем же depmap → все ячейки побайтно равны исходным
}
func TestFreeTextRoundTrip_CSV(t *testing.T)   // то же для CSV + RestoreCSV
func TestFreeTextRoundTrip_ODS(t *testing.T)   // то же для ODS + RestoreODS
func TestManualFreeTextMode_XLSX(t *testing.T) // заголовок "Поле 9" (не определяется) + column_modes_by_sheet{"Sheet1":{3:"free_text"}} → ПД внутри заменены
func TestManualOffMode_XLSX(t *testing.T)      // column_modes_by_sheet{"Sheet1":{2:"off"}} → "Комментарий" не изменён
```

Хелперы создания XLSX/ODS/CSV в тестах — переиспользовать существующие из `excel_test.go`, `ods_test.go`, `csv_test.go`.

- [ ] **Step 2: Запустить — должны упасть**

Run: `go test -mod=vendor ./pkg/formats -run 'FreeTextRoundTrip|ManualFreeText|ManualOff' -v`
Expected: FAIL (ячейка комментария целиком заменена токеном ФИО или не изменена).

- [ ] **Step 3: Интеграция в обработчики**

В каждом обработчике сразу после `colTypes := ResolveColumnTypesWithSamples(...)`: `ApplyColumnModes(sheetName, colTypes, options)` (для CSV `sheetName = ""`).
В каждом месте вызова `ProcessCellWithStrategy` в ветке данных:

```go
var newVal string
changed := false
if strategy == domain.StrategySemanticTokens {
	newVal, changed = ApplyCell(ts, colType, v, depMap) // пишет пары в depMap сам
} else {
	newVal = ProcessCellWithStrategy(h.Anon, ts, colType, v, strategy, dateRange)
	changed = colType != ColUnknown && strings.TrimSpace(v) != ""
}
```

Существующий блок записи в depmap: `AddTargetHeader` — при `changed`; `depMap.Put(newVal, v)` — **удалить для ветки токенов** (его делает `ApplyCell`), оставить для синтетики; `PutCell` для удаления не трогать. Логика перемешивания строк (`shouldShuffle`, `pendingDataRows`) не меняется.

- [ ] **Step 4: Опция в домене и процессоре**

`ProcessOptions.ColumnModesBySheet map[string]map[int]string \`json:"columnModesBySheet,omitempty"\``; в `processor.go` в карту `options` добавить `"column_modes_by_sheet": opts.ColumnModesBySheet`.

- [ ] **Step 5: Все тесты Go**

Run: `go test -mod=vendor ./...`
Expected: PASS.

- [ ] **Step 6: Коммит**

```bash
git add internal/domain/options.go internal/service/processor/processor.go pkg/formats/
git commit -m "feat(formats): process free-text columns in all table handlers"
```

---

### Task 4: Inspector, предпросмотр, API десктопа

**Files:**
- Modify: `internal/service/inspector/inspector.go` (`columnTypeDetails`, места `ProcessCellWithStrategy` ~220/252/374/593)
- Modify: `internal/service/preview/preview.go`
- Modify: `internal/desktop/app.go`
- Test: `internal/service/inspector/inspector_test.go` (или существующий тестовый файл пакета), `internal/service/preview/preview_test.go`, `internal/desktop/app_test.go`

**Interfaces:**
- Consumes: `ColFreeText`, `ApplyCell`, `ApplyColumnModes`.
- Produces:
  - `EntityInfo{Type: "FREE_TEXT", Description: "Свободный текст: заменяются только найденные ПДн", Action: "Токены внутри текста"}`.
  - `func (s *PreviewService) GetSheetRowsWithModes(ctx context.Context, path, sheetName string, offset, limit int, salt string, disabledCols, freeTextCols []int, mode string) ([]domain.PreviewRow, error)`; существующий `GetSheetRows` делегирует ему с `freeTextCols = nil`.
  - `func (a *DesktopApp) GetSheetRowsWithModes(path, sheetName string, offset, limit int, salt string, disabledCols, freeTextCols []int, mode string) ([]domain.PreviewRow, error)`.

- [ ] **Step 1: Падающие тесты**

```go
func TestInspect_FreeTextColumnEntity(t *testing.T)   // XLSX с "Комментарий" → в Sheets[0].Entities есть Type "FREE_TEXT"; в PreviewRows.After ячейка содержит токен и исходный не-ПД текст
func TestPreview_FreeTextColsManual(t *testing.T)     // GetSheetRowsWithModes с freeTextCols=[3] → After[2] частично токенизирован
func TestDesktop_GetSheetRowsWithModes(t *testing.T)  // smoke: CSV, freeTextCols, mode "tokens" → без ошибки, токен в ячейке
```

- [ ] **Step 2: Запустить — упасть**

Run: `go test -mod=vendor ./internal/... -run 'FreeText|WithModes' -v`
Expected: FAIL.

- [ ] **Step 3: Реализовать**

- `columnTypeDetails(formats.ColFreeText)` → значения из Interfaces.
- В inspector и preview: в ветке токенов использовать `formats.ApplyCell(ts, ct, val, nil)` вместо `ProcessCellWithStrategy` (для не-токенов — как было).
- В preview: в `getXLSXRowsForSheet`, `getCSVRows`, `paginateSampleRows` (и далее через XLS/XLSB/ODS) пробросить `freeTextCols`; после `ResolveColumnTypesWithSamples` построить `map[string]interface{}{"column_modes_by_sheet": map[string]map[int]string{sheetName: {col: "free_text"}}}` и вызвать `formats.ApplyColumnModes`. Сигнатуры внутренних функций расширить параметром `freeTextCols []int`.

- [ ] **Step 4: Тесты**

Run: `go test -mod=vendor ./...`
Expected: PASS.

- [ ] **Step 5: Сгенерировать привязки Wails** (если проект использует `frontend/wailsjs`): `wails generate module`. Если привязки не используются (фронтенд вызывает через `bind()` в `frontend/src/lib/api/wails.ts`) — пропустить.

- [ ] **Step 6: Коммит**

```bash
git add internal/
git commit -m "feat(preview): show free-text columns in inspector and preview, accept manual modes"
```

---

### Task 5: UI — режим столбца, подсветка токенов, передача в обработку

**Files:**
- Modify: `frontend/src/lib/types/domain.ts` (`ProcessOptions.columnModesBySheet`, `ColumnMode`)
- Modify: `frontend/src/lib/api/wails.ts` (`GetSheetRowsWithModes`)
- Modify: `frontend/src/lib/stores/tableState.svelte.ts`
- Create: `frontend/src/lib/components/depersonalize/ColumnModeMenu.svelte`
- Create: `frontend/src/lib/utils/tokens.ts`
- Modify: `frontend/src/lib/components/depersonalize/TableView.svelte`
- Modify: `frontend/src/lib/components/depersonalize/EntityGrid.svelte`
- Modify: `frontend/src/lib/components/depersonalize/SaveDialogModal.svelte`

**Interfaces:**
- Consumes: `GetSheetRowsWithModes` (Task 4), `EntityInfo.type === 'FREE_TEXT'`.
- Produces:
  - `export type ColumnMode = 'auto' | 'free_text' | 'off';`
  - `tableState.columnModesBySheet: Record<string, Record<number, ColumnMode>>`; методы `setColumnMode(sheet: string, col: number, mode: ColumnMode)`, `getColumnMode(sheet: string, col: number): ColumnMode`, `freeTextCols(sheet: string): number[]`; `reset()` очищает карту.
  - `splitTokens(text: string): { text: string; isToken: boolean }[]` в `utils/tokens.ts` (регулярка `/\[[\p{L}\p{N}_]+\]/gu`).

- [ ] **Step 1: Состояние и типы**

- `setColumnMode(..., 'off')` дополнительно добавляет столбец в `disabledColumnsBySheet`; любой другой режим — удаляет оттуда (один источник правды для выключения — `disabledColumnsBySheet`, как сейчас; `columnModesBySheet` хранит только `free_text`). `getColumnMode` возвращает `'off'`, если столбец в `disabledColumnsBySheet`.
- Существующий `toggleColumn` продолжает работать (карточки EntityGrid).

- [ ] **Step 2: `ColumnModeMenu.svelte`**

Пропсы: `sheetName: string`, `col: number`, `detectedType: string | null` (тип из `entities`, `null` если не найден). Кнопка-бейдж в стиле текущего «ПДн» (`text-[10px] px-1.5 py-0.5 rounded font-mono border`):
- `ПДн` (зелёный) — авто, обычный тип; `Текст` (зелёный) — свободный текст (авто `FREE_TEXT` или вручную); зачёркнутый серый — выключен; приглушённый `+` — у столбца без ПД.

По клику — popover (нативный `popover`/`<details>` или абсолютный блок; закрытие по клику вне и Esc) с пунктами:
- «Не обрабатывать» → `off`;
- «Заменять ячейку целиком · {TYPE_NAMES[detectedType]}» — только если `detectedType` есть и не `FREE_TEXT` → `auto`;
- «Искать ПДн в тексте» → `free_text` (если `detectedType === 'FREE_TEXT'` — это `auto`).
Текущий пункт отмечен галочкой. Без пояснительных скобок в тексте (minimal-app-design).

- [ ] **Step 3: `TableView.svelte`**

- Заменить кнопку `ПДн` в `<th>` на `<ColumnModeMenu>` для **всех** столбцов.
- `isPii` в ячейке: столбец в `entities` **или** `getColumnMode === 'free_text'`.
- Вызовы `GetSheetRows` → `GetSheetRowsWithModes(..., disabledCols, tableState.freeTextCols(sheetName), strat)`; `$effect` перезагружает первые строки при изменении `columnModesBySheet` (по аналогии с `lastObservedStrategy`).
- Рендер ячейки в режиме «после» для столбца свободного текста: `{#each splitTokens(value) as seg}` — токены `font-medium text-emerald-800 bg-emerald-100/70 rounded px-0.5`, остальное обычным цветом `text-[#57534E]`; фон ячейки не заливать целиком.

- [ ] **Step 4: `EntityGrid.svelte`**

`TYPE_NAMES.FREE_TEXT = 'Свободный текст'`. Столбцы с ручным `free_text`, которых нет в `entities`, показывать дополнительными карточками (имя столбца из `headers`, бейдж «Свободный текст», подпись «вручную»); выключение такой карточки = `setColumnMode(..., 'auto')`.

- [ ] **Step 5: `SaveDialogModal.svelte`**

В `ProcessFileWithOptions({...})` добавить `columnModesBySheet` из `tableState` — только листы/столбцы с `free_text` (ключи-числа сериализуются как строки JSON — Go `map[int]string` их принимает).

- [ ] **Step 6: Проверки**

Run: `npm --prefix frontend run check` → 0 errors; `npm --prefix frontend run build` → успешно.

- [ ] **Step 7: Ручная проверка в приложении** (`wails dev` или собранный бинарник, файл `пример выгрузки1.xlsx`/подготовленный XLSX с «Комментарий»):
  1. «Комментарий» показан как «Текст», в предпросмотре подсвечены только токены.
  2. Столбец без ПД → меню → «Искать ПДн в тексте» → предпросмотр обновился.
  3. Переключить лист, вернуться → режимы на месте; открыть другой файл → режимы сброшены.
  4. Сохранить с ключом → открыть результат: ячейки как в предпросмотре; восстановить по ключу → исходный текст.

- [ ] **Step 8: Коммит**

```bash
git add frontend/src
git commit -m "feat(ui): column mode menu and in-cell token highlighting for free-text columns"
```

---

### Task 6: Документация, версия, сборка

**Files:**
- Modify: `CHANGELOG.md`, `docs/USER_GUIDE.md`, `docs/ARCHITECTURE.md`, `README.md`
- Modify: `internal/version/version.go`, `frontend/package.json`, `Makefile` → `1.20.0`

- [ ] **Step 1:** `CHANGELOG.md` — раздел `## [1.20.0] - <дата>`:
  - `### Добавлено`: столбцы «Свободный текст» с заменой только найденных ПДн; автоопределение по заголовку и содержимому; меню режима столбца в шапке таблицы; распознавание «Имя Фамилия» в падежах (во всех форматах); подсветка токенов внутри ячейки.
  - `### Изменено`: столбцы «Комментарий/Описание/Примечание…» больше не заменяются целиком как ФИО.
- [ ] **Step 2:** `USER_GUIDE.md` — раздел «Свободный текст в таблицах»: что это, пример до/после, три режима меню, ограничения (одиночная фамилия, редкие имена). `ARCHITECTURE.md` — `ColFreeText`, `ProcessFreeTextCell`/`ApplyCell`/`ApplyColumnModes`, контракт `columnModesBySheet`, `GetSheetRowsWithModes`, правило детектора «Имя Фамилия» (`findNameSurnameWindows`), хранение в depmap только пар. `README.md` — строка в ключевых возможностях, бейдж версии.
- [ ] **Step 3:** Бамп версии в трёх местах.
- [ ] **Step 4:** Полный pre-flight:

```bash
go test -mod=vendor ./...
```
```bash
npm --prefix frontend run check
```
```bash
npm --prefix frontend run build
```
Expected: всё зелёное.

- [ ] **Step 5:** Сборка: `make build-macos`, `make build-windows` (и `make build-altlinux` при наличии Docker) → свежие файлы в `bin/`.
- [ ] **Step 6: Коммит**

```bash
git add CHANGELOG.md docs/ README.md internal/version/version.go frontend/package.json Makefile
git commit -m "docs: free-text columns, bump version to 1.20.0"
```
