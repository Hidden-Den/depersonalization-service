package inspector

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Columns under neutral headers that are empty in the first 300 data rows are still typed
// from what follows: e-mails become an e-mail column, notes with names get a hint.
func TestInspectCSV_ColumnFilledLate(t *testing.T) {
	var b strings.Builder
	b.WriteString("Номер;Поле1;Поле2\n")
	for i := 1; i <= 2000; i++ {
		mail, note := "", ""
		if i > 300 {
			mail = fmt.Sprintf("user%d@example.test", i)
			note = fmt.Sprintf("Заявка %d закрыта", i)
			if i%50 == 0 {
				note = "Перезвонить Смирновой Анне Петровне завтра"
			}
		}
		fmt.Fprintf(&b, "%d;%s;%s\n", i, mail, note)
	}
	path := filepath.Join(t.TempDir(), "late.csv")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := New().Inspect(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	typed := false
	for _, e := range fi.Entities {
		if e.ColumnIndex == 2 && e.Type == "EMAIL" {
			typed = true
		}
	}
	if !typed {
		t.Fatalf("Поле1 not typed as EMAIL: %+v", fi.Entities)
	}
	if len(fi.TextHints) != 1 || fi.TextHints[0].ColumnIndex != 3 {
		t.Fatalf("TextHints = %+v, want one for column 3", fi.TextHints)
	}
}
