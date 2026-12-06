package formats

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
)

func TestTXTHandler_Process_Tokens(t *testing.T) {
	anon := anonymizer.New("salt")
	h := NewTXTHandler(anon)

	input := "Сотрудник Иванов Иван Иванович имеет паспорт 4508 123456 и телефон +7 916 123-45-67."
	dm := depmap.New("test.txt")
	opts := map[string]interface{}{
		"strategy": domain.StrategySemanticTokens,
		"salt":     "salt",
		"depmap":   dm,
	}

	var out bytes.Buffer
	err := h.Process(context.Background(), strings.NewReader(input), &out, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	res := out.String()
	if !strings.Contains(res, "[ФИО_0001]") {
		t.Fatalf("expected [ФИО_0001] in output, got: %s", res)
	}
	if !strings.Contains(res, "[Паспорт_0001]") {
		t.Fatalf("expected [Паспорт_0001] in output, got: %s", res)
	}
	if dm.RecordsCount < 2 {
		t.Fatalf("expected at least 2 records in depmap, got %d", dm.RecordsCount)
	}
}

func TestRestoreTXT(t *testing.T) {
	dm := depmap.New("test.txt")
	dm.Put("[ФИО_0001]", "Иванов Иван Иванович")
	dm.Put("[Паспорт_0001]", "4508 123456")

	input := "Вывод нейросети: Данные принадлежат [ФИО_0001], документ [Паспорт_0001]."
	var out bytes.Buffer

	count, err := RestoreTXT(context.Background(), strings.NewReader(input), &out, dm)
	if err != nil {
		t.Fatalf("RestoreTXT failed: %v", err)
	}
	if count != 2 {
		t.Errorf("expected 2 replacements, got %d", count)
	}

	expected := "Вывод нейросети: Данные принадлежат Иванов Иван Иванович, документ 4508 123456."
	if out.String() != expected {
		t.Errorf("expected %q, got %q", expected, out.String())
	}
}

func TestTXTHandler_Inspect(t *testing.T) {
	anon := anonymizer.New("salt")
	h := NewTXTHandler(anon)

	input := "Сотрудник Иванов Иван Иванович имеет паспорт 4508 123456.\nВторая строка без данных."
	lineCount, entitiesCounts, snippets, paragraphPreviews, documentBlocks, err := h.Inspect(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}

	if lineCount != 2 {
		t.Errorf("expected 2 lines, got %d", lineCount)
	}
	if len(entitiesCounts) < 2 {
		t.Errorf("expected at least 2 entity types, got %d", len(entitiesCounts))
	}
	if len(snippets) < 2 {
		t.Errorf("expected at least 2 snippets, got %d", len(snippets))
	}
	if len(paragraphPreviews) != 2 {
		t.Errorf("expected 2 paragraph previews, got %d", len(paragraphPreviews))
	}
	if len(documentBlocks) != 2 {
		t.Errorf("expected 2 document blocks, got %d", len(documentBlocks))
	}
}

func TestTXTHandler_DisabledEntities(t *testing.T) {
	h := NewTXTHandler(anonymizer.New("salt"))
	input := "Иванов Иван Иванович, телефон +7 (916) 234-56-78, почта test@example.com"

	// Control run with no disabled_entities must tokenize the phone number.
	ctrlDM := depmap.New("ctrl.txt")
	var ctrlOut bytes.Buffer
	if err := h.Process(context.Background(), strings.NewReader(input), &ctrlOut, map[string]interface{}{
		"depmap": ctrlDM,
	}); err != nil {
		t.Fatalf("control Process failed: %v", err)
	}
	if strings.Contains(ctrlOut.String(), "+7 (916) 234-56-78") {
		t.Fatalf("control precondition failed: PHONE was not tokenized, got %q", ctrlOut.String())
	}

	dm := depmap.New("test.txt")
	var out bytes.Buffer
	err := h.Process(context.Background(), strings.NewReader(input), &out, map[string]interface{}{
		"depmap":            dm,
		"disabled_entities": []string{"PHONE"},
	})
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	res := out.String()
	if !strings.Contains(res, "+7 (916) 234-56-78") {
		t.Errorf("expected disabled PHONE to stay intact, got %q", res)
	}
	if strings.Contains(res, "test@example.com") || strings.Contains(res, "Иванов") {
		t.Errorf("expected FIO and email to be tokenized, got %q", res)
	}
	for _, orig := range dm.Mapping {
		if strings.Contains(orig, "234-56-78") {
			t.Errorf("disabled PHONE should not be recorded in depmap, got %q", orig)
		}
	}
}

func TestTXTHandler_LongLineRoundTrip(t *testing.T) {
	h := NewTXTHandler(anonymizer.New("salt"))
	longLine := strings.Repeat("абвг ", 20000) + "test@example.com"
	dm := depmap.New("long.txt")
	var anonOut bytes.Buffer
	if err := h.Process(context.Background(), strings.NewReader(longLine), &anonOut, map[string]interface{}{
		"depmap": dm,
	}); err != nil {
		t.Fatalf("Process failed on >64KB line: %v", err)
	}
	if strings.Contains(anonOut.String(), "test@example.com") {
		t.Fatalf("email was not tokenized on long line")
	}
	var restOut bytes.Buffer
	count, err := RestoreTXT(context.Background(), strings.NewReader(anonOut.String()), &restOut, dm)
	if err != nil {
		t.Fatalf("RestoreTXT failed on >64KB line: %v", err)
	}
	if count != 1 || restOut.String() != longLine {
		t.Fatalf("expected round-trip match (count=%d), len=%d vs %d", count, restOut.Len(), len(longLine))
	}
}

func TestTXTHandler_WRK164_OMSIDDocRoundTripAndDisable(t *testing.T) {
	h := NewTXTHandler(anonymizer.New("salt-wrk164"))
	input := "полис ОМС 7754310891000465, загранпаспорт 75 1234567, ВУ 77 12 345678"
	dm := depmap.New("docs.txt")

	var anonOut bytes.Buffer
	if err := h.Process(context.Background(), strings.NewReader(input), &anonOut, map[string]interface{}{
		"depmap": dm,
	}); err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	gotAnon := anonOut.String()
	if !strings.Contains(gotAnon, "[ОМС_0001]") || !strings.Contains(gotAnon, "[Документ_0001]") || !strings.Contains(gotAnon, "[Документ_0002]") {
		t.Fatalf("expected [ОМС_0001] and [Документ_0001/0002], got %q", gotAnon)
	}

	var restOut bytes.Buffer
	cnt, err := RestoreTXT(context.Background(), strings.NewReader(gotAnon), &restOut, dm)
	if err != nil {
		t.Fatalf("RestoreTXT failed: %v", err)
	}
	if cnt != 3 || restOut.String() != input {
		t.Fatalf("expected full roundtrip (cnt=%d), got %q, want %q", cnt, restOut.String(), input)
	}

	// Disable OMS -> OMS stays open, ID_DOC still tokenized.
	var disOut bytes.Buffer
	dmDis := depmap.New("docs-dis.txt")
	if err := h.Process(context.Background(), strings.NewReader(input), &disOut, map[string]interface{}{
		"depmap":            dmDis,
		"disabled_entities": []string{"OMS"},
	}); err != nil {
		t.Fatalf("Process disabled failed: %v", err)
	}
	if !strings.Contains(disOut.String(), "7754310891000465") || !strings.Contains(disOut.String(), "[Документ_0001]") {
		t.Fatalf("expected OMS intact and ID_DOC tokenized, got %q", disOut.String())
	}
}
