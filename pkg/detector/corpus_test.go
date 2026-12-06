package detector_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"dep_service/pkg/detector"
)

var (
	update      = flag.Bool("update", false, "rewrite baseline")
	forceUpdate = flag.Bool("force", false, "allow lowering baseline metrics during -update")
)

const (
	textCorpusPath      = "testdata/corpus/text.jsonl"
	corpusBaselinePath  = "testdata/corpus/baseline.json"
	corpusMetricEpsilon = 1e-9
)

type corpusExpect struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type textCorpusEntry struct {
	ID     string         `json:"id"`
	Text   string         `json:"text"`
	Expect []corpusExpect `json:"expect"`
	Forbid []string       `json:"forbid,omitempty"`
}

type typeMetric struct {
	Precision float64 `json:"precision"`
	Recall    float64 `json:"recall"`
	TP        int     `json:"tp"`
	FP        int     `json:"fp"`
	FN        int     `json:"fn"`
}

type corpusBaseline struct {
	Text       map[string]typeMetric `json:"text"`
	PassingIDs []string              `json:"text_passing_ids,omitempty"`
	ForbidIDs  []string              `json:"text_forbid_ids,omitempty"`
	Columns    json.RawMessage       `json:"columns,omitempty"`
}

func loadTextCorpus(t *testing.T, path string) []textCorpusEntry {
	t.Helper()

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var entries []textCorpusEntry
	seenIDs := make(map[string]bool)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry textCorpusEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("%s:%d: invalid JSON: %v", path, lineNum, err)
		}
		if entry.ID == "" {
			t.Fatalf("%s:%d: empty id", path, lineNum)
		}
		if seenIDs[entry.ID] {
			t.Fatalf("%s:%d: duplicate id %q", path, lineNum, entry.ID)
		}
		seenIDs[entry.ID] = true
		entries = append(entries, entry)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return entries
}

func TestCorpusMetrics(t *testing.T) {
	entries := loadTextCorpus(t, textCorpusPath)
	if len(entries) < 150 {
		t.Fatalf("expected at least 150 text corpus entries, got %d", len(entries))
	}

	type counts struct {
		tp, fp, fn int
	}
	byType := make(map[string]*counts)
	getCounts := func(typ string) *counts {
		c, ok := byType[typ]
		if !ok {
			c = &counts{}
			byType[typ] = c
		}
		return c
	}

	var details []string
	passingSet := make(map[string]bool, len(entries))
	forbidHitDetails := make(map[string]string)

	for _, tc := range entries {
		matches := detector.FindTextMatches(tc.Text)
		matchedExpect := make([]bool, len(tc.Expect))
		matchedActual := make([]bool, len(matches))
		casePassed := true

		for i, m := range matches {
			if m.Start < 0 || m.End > len(tc.Text) || m.Start >= m.End {
				t.Errorf("[%s] invalid offsets %d..%d for len %d (%s %q)",
					tc.ID, m.Start, m.End, len(tc.Text), m.EntityType, m.Value)
				casePassed = false
				continue
			}
			if tc.Text[m.Start:m.End] != m.Value {
				t.Errorf("[%s] offset slice mismatch: text[%d:%d]=%q, want %q",
					tc.ID, m.Start, m.End, tc.Text[m.Start:m.End], m.Value)
				casePassed = false
			}

			for j, exp := range tc.Expect {
				if !matchedExpect[j] && string(m.EntityType) == exp.Type && m.Value == exp.Value {
					matchedExpect[j] = true
					matchedActual[i] = true
					getCounts(exp.Type).tp++
					break
				}
			}
		}

		for j, exp := range tc.Expect {
			if !matchedExpect[j] {
				casePassed = false
				getCounts(exp.Type).fn++
				details = append(details, fmt.Sprintf("FN [%s] %s %q", tc.ID, exp.Type, exp.Value))
			}
		}

		for i, m := range matches {
			if !matchedActual[i] {
				casePassed = false
				typ := string(m.EntityType)
				getCounts(typ).fp++
				forbidTag := ""
				for _, fb := range tc.Forbid {
					if m.Value == fb || strings.Contains(m.Value, fb) || strings.Contains(fb, m.Value) {
						forbidTag = fmt.Sprintf(" (forbid %q)", fb)
						if m.Value == fb {
							forbidHitDetails[tc.ID] = fmt.Sprintf("%s %q", typ, m.Value)
						}
						break
					}
				}
				details = append(details, fmt.Sprintf("FP [%s] %s %q%s", tc.ID, typ, m.Value, forbidTag))
			}
		}

		if casePassed {
			passingSet[tc.ID] = true
		}
	}

	passingIDs := make([]string, 0, len(passingSet))
	for id := range passingSet {
		passingIDs = append(passingIDs, id)
	}
	sort.Strings(passingIDs)

	forbidIDs := make([]string, 0, len(forbidHitDetails))
	for id := range forbidHitDetails {
		forbidIDs = append(forbidIDs, id)
	}
	sort.Strings(forbidIDs)

	types := make([]string, 0, len(byType))
	for typ := range byType {
		types = append(types, typ)
	}
	sort.Strings(types)

	metrics := make(map[string]typeMetric, len(types))
	var table strings.Builder
	table.WriteString("\nTYPE       TP   FP   FN   PRECISION   RECALL\n")
	for _, typ := range types {
		c := byType[typ]
		prec := 0.0
		if c.tp+c.fp > 0 {
			prec = float64(c.tp) / float64(c.tp+c.fp)
		} else if c.fn == 0 {
			prec = 1.0
		}
		rec := 1.0
		if c.tp+c.fn > 0 {
			rec = float64(c.tp) / float64(c.tp+c.fn)
		}
		metrics[typ] = typeMetric{
			Precision: prec,
			Recall:    rec,
			TP:        c.tp,
			FP:        c.fp,
			FN:        c.fn,
		}
		fmt.Fprintf(&table, "%-9s %3d  %3d  %3d   %9.4f   %6.4f\n", typ, c.tp, c.fp, c.fn, prec, rec)
	}
	t.Log(table.String())
	if len(details) > 0 {
		t.Logf("Mismatches (%d):\n%s", len(details), strings.Join(details, "\n"))
	}

	if *update {
		var base corpusBaseline
		if raw, err := os.ReadFile(corpusBaselinePath); err == nil {
			if err := json.Unmarshal(raw, &base); err != nil {
				t.Fatalf("parse existing %s: %v", corpusBaselinePath, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read %s: %v", corpusBaselinePath, err)
		}
		if !*forceUpdate && len(base.Text) > 0 {
			for typ, b := range base.Text {
				cur, ok := metrics[typ]
				if !ok {
					t.Fatalf("refusing -update: existing baseline type %s missing (pass -force to override)", typ)
				}
				if cur.Precision+corpusMetricEpsilon < b.Precision || cur.Recall+corpusMetricEpsilon < b.Recall {
					t.Fatalf("refusing -update: metric regression for %s (P %.4f->%.4f, R %.4f->%.4f; pass -force to override)",
						typ, b.Precision, cur.Precision, b.Recall, cur.Recall)
				}
			}
			for _, id := range base.PassingIDs {
				if !passingSet[id] {
					t.Fatalf("refusing -update: previously passing case %q now fails (pass -force to override)", id)
				}
			}
		}
		base.Text = metrics
		base.PassingIDs = passingIDs
		base.ForbidIDs = forbidIDs
		writeBaselineFile(t, corpusBaselinePath, &base)
		return
	}

	raw, err := os.ReadFile(corpusBaselinePath)
	if err != nil {
		t.Fatalf("read %s (run with -update to generate): %v", corpusBaselinePath, err)
	}
	var base corpusBaseline
	if err := json.Unmarshal(raw, &base); err != nil {
		t.Fatalf("parse %s: %v", corpusBaselinePath, err)
	}
	for typ := range metrics {
		if _, ok := base.Text[typ]; !ok {
			t.Errorf("type %s missing from baseline (run with -update)", typ)
		}
	}
	for typ, b := range base.Text {
		cur, ok := metrics[typ]
		if !ok {
			t.Errorf("baseline type %s missing in current run", typ)
			continue
		}
		if cur.Precision+corpusMetricEpsilon < b.Precision {
			t.Errorf("precision regression for %s: got %.6f (tp=%d fp=%d), baseline %.6f (tp=%d fp=%d)",
				typ, cur.Precision, cur.TP, cur.FP, b.Precision, b.TP, b.FP)
		}
		if cur.Recall+corpusMetricEpsilon < b.Recall {
			t.Errorf("recall regression for %s: got %.6f (tp=%d fn=%d), baseline %.6f (tp=%d fn=%d)",
				typ, cur.Recall, cur.TP, cur.FN, b.Recall, b.TP, b.FN)
		}
	}
	baseForbidSet := make(map[string]bool, len(base.ForbidIDs))
	for _, id := range base.ForbidIDs {
		baseForbidSet[id] = true
	}
	for id, detail := range forbidHitDetails {
		if !baseForbidSet[id] {
			t.Errorf("[%s] forbidden value detected: %s", id, detail)
		}
	}
	for _, id := range base.PassingIDs {
		if !passingSet[id] {
			t.Errorf("regression: previously passing text case %q now fails", id)
		}
	}
}

func writeBaselineFile(t *testing.T, path string, base *corpusBaseline) {
	t.Helper()
	data, err := json.MarshalIndent(base, "", "  ")
	if err != nil {
		t.Fatalf("marshal baseline: %v", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "baseline-*.json.tmp")
	if err != nil {
		t.Fatalf("create temp baseline: %v", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		t.Fatalf("write temp baseline: %v", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		t.Fatalf("close temp baseline: %v", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		t.Fatalf("rename baseline: %v", err)
	}
}
