package desktop_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
)

// textCase is one cell of the synthetic workbook: the text written and the fragments of
// personal data that must not survive processing. A case with no fragments is neutral
// text that must come out unchanged.
type textCase struct {
	text string
	pii  []string
}

type textPerson struct{ sur, name, pat string }

var textPeople = []textPerson{
	{"Морозов", "Игорь", "Дмитриевич"}, {"Смирнова", "Ольга", "Игоревна"},
	{"Кузнецов", "Андрей", "Петрович"}, {"Лебедева", "Анна", "Сергеевна"},
	{"Новиков", "Константин", "Викторович"}, {"Попова", "Мария", "Алексеевна"},
	{"Соколов", "Дмитрий", "Николаевич"}, {"Волкова", "Елена", "Андреевна"},
	{"Фёдоров", "Михаил", "Олегович"}, {"Тарасова", "Наталья", "Павловна"},
}

var textNeutral = []string{
	"Оценка по шкале 15 баллов слишком грубая.",
	"Офис далеко от метро.",
	"Нравится гибкий график, но мало обучения.",
	"Процесс согласования занимает 3 недели.",
	"Хотелось бы больше удалённых дней.",
	"Вера в продукт падает после реорганизации.",
	"Надежда на премию в конце года.",
}

// toLatinHomoglyph swaps the first Cyrillic "о", "е" or "а" after the first letter for
// its Latin look-alike, as a hand-typed or OCR-ed name may have it.
func toLatinHomoglyph(s string) string {
	r := []rune(s)
	for i := 1; i < len(r); i++ {
		switch r[i] {
		case 'о':
			r[i] = 'o'
			return string(r)
		case 'е':
			r[i] = 'e'
			return string(r)
		case 'а':
			r[i] = 'a'
			return string(r)
		}
	}
	return s
}

// commentCases builds a "Примечание" column: prose with personal data inside, the way
// HR exports have it, mixed with neutral remarks.
func commentCases() []textCase {
	var cs []textCase
	for i, p := range textPeople {
		fio := p.sur + " " + p.name + " " + p.pat
		email := fmt.Sprintf("user%d", i)
		phone := fmt.Sprintf("+7916%07d", 1234500+i)
		cs = append(cs,
			textCase{fmt.Sprintf("Перезвонил %s, тел. %s, почта %s@corp.test.", fio, phone, email), []string{p.sur, p.pat, phone, email}},
			textCase{fmt.Sprintf("%s %s в отпуске до конца месяца.", p.name, p.sur), []string{p.sur}},
			textCase{fmt.Sprintf("Пишите на %s [at] example.test.", email+".box"), []string{email + ".box"}},
			textCase{fmt.Sprintf("Пишите на %s_at_example.test.", email+".mail"), []string{email + ".mail"}},
			textCase{fmt.Sprintf("Карточка %s в архиве.", toLatinHomoglyph(p.sur)+" "+p.name+" "+p.pat), []string{toLatinHomoglyph(p.sur), p.pat}},
			textCase{fmt.Sprintf("Слава %s %s подала заявление.", p.pat, p.sur), []string{p.pat, p.sur}},
			textCase{textNeutral[i%len(textNeutral)], nil},
		)
	}
	return cs
}

// messyCases builds a column titled "Текст" that holds nothing but names in all the
// ways people type them: such a column is typed by content, not left as prose.
func messyCases() []textCase {
	var cs []textCase
	for i, p := range textPeople {
		var v string
		switch i % 5 {
		case 0:
			v = strings.ToUpper(p.sur + " " + p.name + " " + p.pat)
		case 1:
			v = strings.ToLower(p.sur + " " + p.name + " " + p.pat)
		case 2:
			v = toLatinHomoglyph(p.sur) + " " + p.name + " " + p.pat
		case 3:
			v = p.sur + "  " + p.name + "   " + p.pat + " "
		default:
			v = p.sur + " " + string([]rune(p.name)[0]) + "." + string([]rune(p.pat)[0]) + "."
		}
		cs = append(cs, textCase{v, []string{strings.Fields(v)[0]}})
	}
	return cs
}

func writeTextWorkbook(t *testing.T, path string, sheets map[string][]textCase, headers map[string][]string) {
	t.Helper()
	f := excelize.NewFile()
	first := true
	for name, cases := range sheets {
		if first {
			_ = f.SetSheetName("Sheet1", name)
			first = false
		} else if _, err := f.NewSheet(name); err != nil {
			t.Fatal(err)
		}
		h := headers[name]
		_ = f.SetSheetRow(name, "A1", &h)
		for i, c := range cases {
			row := []interface{}{c.text}
			if len(h) == 2 {
				row = []interface{}{fmt.Sprint(i + 1), c.text}
			}
			cell, _ := excelize.CoordinatesToCellName(1, i+2)
			_ = f.SetSheetRow(name, cell, &row)
		}
	}
	if err := f.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}

func readColumn(t *testing.T, path, sheet string, col int) []string {
	t.Helper()
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	rows, err := f.GetRows(sheet)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows[1:] {
		v := ""
		if col < len(r) {
			v = r[col]
		}
		out = append(out, v)
	}
	return out
}

// Text columns end to end: a comments column with free-text search on loses every
// fragment of personal data and keeps neutral remarks; with it off the column is left
// as is (no whole-cell date tokens); a "Текст" column of names is masked by content;
// the key restores everything.
func TestTextColumns_SyntheticWorkbook(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.xlsx")
	sheets := map[string][]textCase{"comments": commentCases(), "messy": messyCases()}
	headers := map[string][]string{"comments": {"id", "Примечание"}, "messy": {"Текст"}}
	writeTextWorkbook(t, in, sheets, headers)
	app := newTestApp()

	// Free-text search off: the comments column is left alone.
	auto := filepath.Join(dir, "auto.xlsx")
	if _, err := app.ProcessFileWithOptions(domain.ProcessOptions{InputPath: in, OutputPath: auto}); err != nil {
		t.Fatal(err)
	}
	for i, got := range readColumn(t, auto, "comments", 1) {
		if want := sheets["comments"][i].text; got != want {
			t.Errorf("auto comments[%d] = %q, want unchanged %q", i, got, want)
		}
	}
	for i, got := range readColumn(t, auto, "messy", 0) {
		for _, frag := range sheets["messy"][i].pii {
			if strings.Contains(got, frag) {
				t.Errorf("messy[%d] %q -> %q: %q left", i, sheets["messy"][i].text, got, frag)
			}
		}
	}

	// Free-text search on.
	out := filepath.Join(dir, "out.xlsx")
	key := filepath.Join(dir, "out.depmap")
	if _, err := app.ProcessFileWithOptions(domain.ProcessOptions{
		InputPath: in, OutputPath: out,
		ColumnModesBySheet: map[string]map[int]string{"comments": {2: "free_text"}},
		CreateKey:          true, KeyPassword: "Test-pass-123!", KeyPath: key,
	}); err != nil {
		t.Fatal(err)
	}
	for i, got := range readColumn(t, out, "comments", 1) {
		c := sheets["comments"][i]
		if len(c.pii) == 0 && got != c.text {
			t.Errorf("neutral comments[%d] = %q, want %q", i, got, c.text)
		}
		for _, frag := range c.pii {
			if strings.Contains(got, frag) {
				t.Errorf("comments[%d] %q -> %q: %q left", i, c.text, got, frag)
			}
		}
	}

	restored := filepath.Join(dir, "restored.xlsx")
	if _, err := app.RestoreFileTo(out, key, "Test-pass-123!", restored); err != nil {
		t.Fatal(err)
	}
	for name, cases := range sheets {
		col := len(headers[name]) - 1
		for i, got := range readColumn(t, restored, name, col) {
			if got != cases[i].text {
				t.Errorf("restored %s[%d] = %q, want %q", name, i, got, cases[i].text)
			}
		}
	}
}
