package formats

import "testing"

func TestDetectCSVDelimiter(t *testing.T) {
	cases := []struct {
		name   string
		sample string
		want   rune
	}{
		{"semicolon", "ФИО;Email;Телефон\nИванов;a@b.ru;+7 903 555-12-34\n", ';'},
		{"title above table", "Отчёт составил Сидоров Пётр Алексеевич\nФИО;Email;Телефон\nИванов;a@b.ru;1\nПетров;c@d.ru;2\n", ';'},
		{"title and blank line", "Отчёт за май\n\nФИО;Email\nИванов;a@b.ru\n", ';'},
		{"title with a comma", "Отчёт, май 2026\nФИО;Сумма\nИванов;1,5\nПетров;2,5\nСидоров;3\n", ';'},
		{"tab", "Список\nФИО\tEmail\nИванов\ta@b.ru\n", '\t'},
		{"pipe", "ФИО|Email\nИванов|a@b.ru\n", '|'},
		{"comma", "name,email\nIvanov,a@b.ru\n", ','},
		{"comma with quoted semicolons", "name,comment\nIvanov,\"a;b;c\"\nPetrov,\"d;e;f\"\n", ','},
		{"quoted field over two lines", "a;b\n1;\"x,\ny,z\"\n2;w\n", ';'},
		{"stray quote in the title", "Отчёт по \"Ромашке за май\nФИО;Email\nИванов;a@b.ru\nПетров;c@d.ru\n", ';'},
		{"crlf", "Отчёт\r\nФИО;Email\r\nИванов;a@b.ru\r\n", ';'},
		{"no delimiter", "одна колонка\nещё строка\n", ','},
		{"empty", "", ','},
	}
	for _, tc := range cases {
		if got := detectCSVDelimiter(tc.sample, false); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDetectCSVDelimiterSkipsCutLine(t *testing.T) {
	// The last line is cut by the sample limit: it must not outvote complete lines.
	if got := detectCSVDelimiter("a;b\n1;2\nx,y,z,w,v", true); got != ';' {
		t.Errorf("got %q, want ';'", got)
	}
}
