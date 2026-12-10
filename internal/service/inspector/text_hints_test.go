package inspector

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A CSV whose comment column mentions a person only in data row 150: the column stays
// untyped and the file info carries a hint for it.
func TestInspectCSV_TextHintBeyondRow40(t *testing.T) {
	var b strings.Builder
	b.WriteString("Номер;Примечание\n")
	for i := 1; i <= 300; i++ {
		comment := fmt.Sprintf("Заявка %d закрыта без замечаний", i)
		if i == 150 {
			comment = "Перезвонить Смирновой Анне Петровне завтра"
		}
		fmt.Fprintf(&b, "%d;%s\n", i, comment)
	}
	path := filepath.Join(t.TempDir(), "hints.csv")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := New().Inspect(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(fi.TextHints) != 1 {
		t.Fatalf("TextHints = %+v, want one", fi.TextHints)
	}
	h := fi.TextHints[0]
	if h.ColumnIndex != 2 || h.Cells != 1 || h.Sampled != 199 || len(h.Categories) == 0 || h.Categories[0] != "FIO" {
		t.Fatalf("hint = %+v", h)
	}
	for _, e := range fi.Entities {
		if e.ColumnIndex == 2 {
			t.Fatalf("comment column typed as %s", e.Type)
		}
	}
}
