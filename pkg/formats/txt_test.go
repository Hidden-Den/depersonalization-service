package formats

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"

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

func encodeTXTTestBytes(t *testing.T, s string, enc string) []byte {
	t.Helper()
	switch enc {
	case "utf8":
		return []byte(s)
	case "utf8-bom":
		return append([]byte{0xEF, 0xBB, 0xBF}, []byte(s)...)
	case "utf16le-bom":
		out, _, err := transform.Bytes(unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder(), []byte(s))
		if err != nil {
			t.Fatalf("encode utf16le: %v", err)
		}
		return out
	case "utf16be-bom":
		out, _, err := transform.Bytes(unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder(), []byte(s))
		if err != nil {
			t.Fatalf("encode utf16be: %v", err)
		}
		return out
	case "cp1251":
		out, _, err := transform.Bytes(charmap.Windows1251.NewEncoder(), []byte(s))
		if err != nil {
			t.Fatalf("encode cp1251: %v", err)
		}
		return out
	default:
		t.Fatalf("unknown encoding %s", enc)
		return nil
	}
}

func TestTXTHandler_WRK190_EncodingsAndRoundTrip(t *testing.T) {
	const sampleText = "Клиент Иванов Иван Иванович, тел. 89161234567\nПовторный визит Иванов завтра"
	encodings := []string{"utf8", "utf8-bom", "utf16le-bom", "utf16be-bom", "cp1251"}
	dir := t.TempDir()
	h := NewTXTHandler(anonymizer.New("salt-wrk190"))

	for _, enc := range encodings {
		t.Run(enc, func(t *testing.T) {
			inPath := filepath.Join(dir, "in_"+enc+".txt")
			outPath := filepath.Join(dir, "out_"+enc+".txt")
			restPath := filepath.Join(dir, "rest_"+enc+".txt")
			if err := os.WriteFile(inPath, encodeTXTTestBytes(t, sampleText, enc), 0644); err != nil {
				t.Fatalf("write input: %v", err)
			}

			// 1. Inspect real file
			inF, err := os.Open(inPath)
			if err != nil {
				t.Fatalf("open input for inspect: %v", err)
			}
			lines, counts, _, previews, _, err := h.Inspect(inF)
			_ = inF.Close()
			if err != nil {
				t.Fatalf("Inspect(%s) failed: %v", enc, err)
			}
			if lines != 2 {
				t.Fatalf("Inspect(%s) lines = %d, want 2", enc, lines)
			}
			hasFIO, hasPhone := false, false
			for _, c := range counts {
				if c.Type == "FIO" && c.Count >= 1 {
					hasFIO = true
				}
				if c.Type == "PHONE" && c.Count >= 1 {
					hasPhone = true
				}
			}
			if !hasFIO || !hasPhone {
				t.Fatalf("Inspect(%s) missing FIO/PHONE in counts: %+v", enc, counts)
			}
			var previewText strings.Builder
			for _, p := range previews {
				for _, seg := range p.Segments {
					previewText.WriteString(seg.Text)
				}
				previewText.WriteString("\n")
			}
			if !strings.Contains(previewText.String(), "Клиент") {
				t.Fatalf("Inspect(%s) preview has garbled text: %q", enc, previewText.String())
			}

			// 2. Process real file -> UTF-8 output
			inF2, err := os.Open(inPath)
			if err != nil {
				t.Fatalf("open input for process: %v", err)
			}
			outF, err := os.Create(outPath)
			if err != nil {
				_ = inF2.Close()
				t.Fatalf("create output: %v", err)
			}
			dm := depmap.New("in.txt")
			procErr := h.Process(context.Background(), inF2, outF, map[string]interface{}{"depmap": dm})
			_ = inF2.Close()
			_ = outF.Close()
			if procErr != nil {
				t.Fatalf("Process(%s) failed: %v", enc, procErr)
			}

			outBytes, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatalf("read output: %v", err)
			}
			if !utf8.Valid(outBytes) {
				t.Fatalf("Process(%s) output is not valid UTF-8", enc)
			}
			outStr := string(outBytes)
			if strings.Contains(outStr, "Иванов") || strings.Contains(outStr, "89161234567") {
				t.Fatalf("Process(%s) leaked PII into output: %q", enc, outStr)
			}
			if !strings.Contains(outStr, "Клиент") {
				t.Fatalf("Process(%s) output is not readable UTF-8 Russian: %q", enc, outStr)
			}

			// 3. Restore real file -> UTF-8 original text
			anonF, err := os.Open(outPath)
			if err != nil {
				t.Fatalf("open anon output: %v", err)
			}
			restF, err := os.Create(restPath)
			if err != nil {
				_ = anonF.Close()
				t.Fatalf("create restored: %v", err)
			}
			cnt, restErr := RestoreTXT(context.Background(), anonF, restF, dm)
			_ = anonF.Close()
			_ = restF.Close()
			if restErr != nil {
				t.Fatalf("RestoreTXT(%s) failed: %v", enc, restErr)
			}
			if cnt < 2 {
				t.Fatalf("RestoreTXT(%s) restored count = %d, want >= 2", enc, cnt)
			}
			restBytes, err := os.ReadFile(restPath)
			if err != nil {
				t.Fatalf("read restored: %v", err)
			}
			if !utf8.Valid(restBytes) || string(restBytes) != sampleText {
				t.Fatalf("RestoreTXT(%s) mismatch: got %q, want %q", enc, string(restBytes), sampleText)
			}
		})
	}

	t.Run("undetectable_binary_returns_error", func(t *testing.T) {
		binPath := filepath.Join(dir, "binary.txt")
		// Contains NUL bytes and undefined CP1251 byte 0x98 without UTF-16 BOM
		raw := []byte{0x00, 0x98, 0x01, 0x02, 0xFF, 0x98, 0x00, 0x80}
		if err := os.WriteFile(binPath, raw, 0644); err != nil {
			t.Fatalf("write binary: %v", err)
		}

		f1, err := os.Open(binPath)
		if err != nil {
			t.Fatalf("open binary: %v", err)
		}
		_, _, _, _, _, inspErr := h.Inspect(f1)
		_ = f1.Close()
		if inspErr == nil {
			t.Fatalf("expected Inspect error on undetectable binary file, got nil")
		}

		f2, err := os.Open(binPath)
		if err != nil {
			t.Fatalf("open binary: %v", err)
		}
		var out bytes.Buffer
		procErr := h.Process(context.Background(), f2, &out, nil)
		_ = f2.Close()
		if procErr == nil {
			t.Fatalf("expected Process error on undetectable binary file, got nil")
		}
	})
}
