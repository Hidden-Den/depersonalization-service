package detector_test

import (
	"bufio"
	"bytes"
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
	update           = flag.Bool("update", false, "rewrite baseline")
	forceUpdate      = flag.Bool("force", false, "allow lowering baseline metrics during -update")
	targetThresholds = flag.Bool("target-thresholds", true, "enforce WRK-177 recall/precision target thresholds")
)

const (
	textCorpusPath      = "testdata/corpus/text.jsonl"
	docCorpusDir        = "testdata/corpus/docs"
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
	Text           map[string]typeMetric `json:"text"`
	PassingIDs     []string              `json:"text_passing_ids,omitempty"`
	ForbidIDs      []string              `json:"text_forbid_ids,omitempty"`
	Docs           map[string]typeMetric `json:"docs,omitempty"`
	DocsPassingIDs []string              `json:"docs_passing_ids,omitempty"`
	DocsForbidIDs  []string              `json:"docs_forbid_ids,omitempty"`
	Columns        json.RawMessage       `json:"columns,omitempty"`
}

type docLabelsFile struct {
	Expect []corpusExpect `json:"expect"`
	Forbid []string       `json:"forbid,omitempty"`
}

func loadDocCorpus(t *testing.T, dir string) []textCorpusEntry {
	t.Helper()

	txtFiles, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil {
		t.Fatalf("glob %s: %v", dir, err)
	}
	sort.Strings(txtFiles)

	var entries []textCorpusEntry
	for _, txtPath := range txtFiles {
		baseName := strings.TrimSuffix(filepath.Base(txtPath), ".txt")
		lblPath := filepath.Join(dir, baseName+".labels.json")

		txtBytes, err := os.ReadFile(txtPath)
		if err != nil {
			t.Fatalf("read %s: %v", txtPath, err)
		}
		lblBytes, err := os.ReadFile(lblPath)
		if err != nil {
			t.Fatalf("read %s: %v", lblPath, err)
		}

		trimmed := bytes.TrimSpace(lblBytes)
		var labels docLabelsFile
		if len(trimmed) > 0 && trimmed[0] == '[' {
			if err := json.Unmarshal(trimmed, &labels.Expect); err != nil {
				t.Fatalf("parse %s: %v", lblPath, err)
			}
		} else {
			if err := json.Unmarshal(trimmed, &labels); err != nil {
				t.Fatalf("parse %s: %v", lblPath, err)
			}
		}
		if len(labels.Expect) == 0 {
			t.Fatalf("%s: empty expect list", lblPath)
		}
		entries = append(entries, textCorpusEntry{
			ID:     baseName,
			Text:   string(txtBytes),
			Expect: labels.Expect,
			Forbid: labels.Forbid,
		})
	}
	return entries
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

type evalResult struct {
	metrics          map[string]typeMetric
	passingSet       map[string]bool
	passingIDs       []string
	forbidHitDetails map[string]string
	forbidIDs        []string
	perCase          []caseMetric
	details          []string
}

type caseMetric struct {
	id        string
	tp, fp    int
	fn        int
	precision float64
	recall    float64
}

func computeMetric(tp, fp, fn int) typeMetric {
	prec := 0.0
	if tp+fp > 0 {
		prec = float64(tp) / float64(tp+fp)
	} else if fn == 0 {
		prec = 1.0
	}
	rec := 1.0
	if tp+fn > 0 {
		rec = float64(tp) / float64(tp+fn)
	}
	return typeMetric{Precision: prec, Recall: rec, TP: tp, FP: fp, FN: fn}
}

func evaluateCorpusCases(t *testing.T, entries []textCorpusEntry, detectFn func(string) []detector.TextMatch) evalResult {
	t.Helper()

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
	var perCase []caseMetric
	passingSet := make(map[string]bool, len(entries))
	forbidHitDetails := make(map[string]string)

	for _, tc := range entries {
		matches := detectFn(tc.Text)
		matchedExpect := make([]bool, len(tc.Expect))
		matchedActual := make([]bool, len(matches))
		casePassed := true
		var cTP, cFP, cFN int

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
					cTP++
					break
				}
			}
		}

		for j, exp := range tc.Expect {
			if !matchedExpect[j] {
				casePassed = false
				getCounts(exp.Type).fn++
				cFN++
				details = append(details, fmt.Sprintf("FN [%s] %s %q", tc.ID, exp.Type, exp.Value))
			}
		}

		for i, m := range matches {
			if !matchedActual[i] {
				casePassed = false
				typ := string(m.EntityType)
				getCounts(typ).fp++
				cFP++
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
		cm := computeMetric(cTP, cFP, cFN)
		perCase = append(perCase, caseMetric{
			id:        tc.ID,
			tp:        cTP,
			fp:        cFP,
			fn:        cFN,
			precision: cm.Precision,
			recall:    cm.Recall,
		})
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

	metrics := make(map[string]typeMetric, len(byType))
	for typ, c := range byType {
		metrics[typ] = computeMetric(c.tp, c.fp, c.fn)
	}

	return evalResult{
		metrics:          metrics,
		passingSet:       passingSet,
		passingIDs:       passingIDs,
		forbidHitDetails: forbidHitDetails,
		forbidIDs:        forbidIDs,
		perCase:          perCase,
		details:          details,
	}
}

func formatTypeMetricsTable(title string, metrics map[string]typeMetric) string {
	types := make([]string, 0, len(metrics))
	for typ := range metrics {
		types = append(types, typ)
	}
	sort.Strings(types)

	var b strings.Builder
	fmt.Fprintf(&b, "\n=== %s ===\n", title)
	b.WriteString("TYPE       TP   FP   FN   PRECISION   RECALL\n")
	var totTP, totFP, totFN int
	for _, typ := range types {
		m := metrics[typ]
		totTP += m.TP
		totFP += m.FP
		totFN += m.FN
		fmt.Fprintf(&b, "%-9s %3d  %3d  %3d   %9.4f   %6.4f\n", typ, m.TP, m.FP, m.FN, m.Precision, m.Recall)
	}
	tot := computeMetric(totTP, totFP, totFN)
	fmt.Fprintf(&b, "%-9s %3d  %3d  %3d   %9.4f   %6.4f\n", "TOTAL", totTP, totFP, totFN, tot.Precision, tot.Recall)
	return b.String()
}

func formatDocMetricsTable(perCase []caseMetric) string {
	var b strings.Builder
	b.WriteString("\n=== DOCUMENTS BY FILE ===\n")
	b.WriteString("DOCUMENT                 TP   FP   FN   PRECISION   RECALL\n")
	var totTP, totFP, totFN int
	for _, c := range perCase {
		totTP += c.tp
		totFP += c.fp
		totFN += c.fn
		fmt.Fprintf(&b, "%-23s %3d  %3d  %3d   %9.4f   %6.4f\n", c.id, c.tp, c.fp, c.fn, c.precision, c.recall)
	}
	tot := computeMetric(totTP, totFP, totFN)
	fmt.Fprintf(&b, "%-23s %3d  %3d  %3d   %9.4f   %6.4f\n", "TOTAL", totTP, totFP, totFN, tot.Precision, tot.Recall)
	return b.String()
}

func checkBaselineSection(t *testing.T, label string, cur evalResult, baseMetrics map[string]typeMetric, basePassingIDs, baseForbidIDs []string) {
	t.Helper()
	for typ := range cur.metrics {
		if _, ok := baseMetrics[typ]; !ok {
			t.Errorf("[%s] type %s missing from baseline (run with -update)", label, typ)
		}
	}
	for typ, b := range baseMetrics {
		got, ok := cur.metrics[typ]
		if !ok {
			t.Errorf("[%s] baseline type %s missing in current run", label, typ)
			continue
		}
		if got.Precision+corpusMetricEpsilon < b.Precision {
			t.Errorf("[%s] precision regression for %s: got %.6f (tp=%d fp=%d), baseline %.6f (tp=%d fp=%d)",
				label, typ, got.Precision, got.TP, got.FP, b.Precision, b.TP, b.FP)
		}
		if got.Recall+corpusMetricEpsilon < b.Recall {
			t.Errorf("[%s] recall regression for %s: got %.6f (tp=%d fn=%d), baseline %.6f (tp=%d fn=%d)",
				label, typ, got.Recall, got.TP, got.FN, b.Recall, b.TP, b.FN)
		}
	}
	baseForbidSet := make(map[string]bool, len(baseForbidIDs))
	for _, id := range baseForbidIDs {
		baseForbidSet[id] = true
	}
	for id, detail := range cur.forbidHitDetails {
		if !baseForbidSet[id] {
			t.Errorf("[%s/%s] forbidden value detected: %s", label, id, detail)
		}
	}
	for _, id := range basePassingIDs {
		if !cur.passingSet[id] {
			t.Errorf("[%s] regression: previously passing case %q now fails", label, id)
		}
	}
}

func checkUpdateSection(t *testing.T, label string, cur evalResult, baseMetrics map[string]typeMetric, basePassingIDs []string) {
	t.Helper()
	if !*forceUpdate && len(baseMetrics) > 0 {
		for typ, b := range baseMetrics {
			got, ok := cur.metrics[typ]
			if !ok {
				t.Fatalf("[%s] refusing -update: existing baseline type %s missing (pass -force to override)", label, typ)
			}
			if got.Precision+corpusMetricEpsilon < b.Precision || got.Recall+corpusMetricEpsilon < b.Recall {
				t.Fatalf("[%s] refusing -update: metric regression for %s (P %.4f->%.4f, R %.4f->%.4f; pass -force to override)",
					label, typ, b.Precision, got.Precision, b.Recall, got.Recall)
			}
		}
		for _, id := range basePassingIDs {
			if !cur.passingSet[id] {
				t.Fatalf("[%s] refusing -update: previously passing case %q now fails (pass -force to override)", label, id)
			}
		}
	}
}

func checkTargetThresholds(t *testing.T, scope string, metrics map[string]typeMetric) {
	t.Helper()
	if !*targetThresholds {
		return
	}
	if fio, ok := metrics[string(detector.EntityFIO)]; ok {
		if fio.Recall+corpusMetricEpsilon < 0.95 {
			t.Errorf("[%s] FIO recall %.4f below target 0.95 (tp=%d fn=%d)", scope, fio.Recall, fio.TP, fio.FN)
		}
	}
	checksumTypes := []detector.EntityType{
		detector.EntitySNILS,
		detector.EntityINN,
		detector.EntityCard,
		detector.EntityOGRNIP,
	}
	for _, ct := range checksumTypes {
		if m, ok := metrics[string(ct)]; ok {
			if m.Recall+corpusMetricEpsilon < 1.0 {
				t.Errorf("[%s] checksum entity %s recall %.4f below target 1.00 (tp=%d fn=%d)", scope, ct, m.Recall, m.TP, m.FN)
			}
		}
	}
	for typ, m := range metrics {
		if m.Precision+corpusMetricEpsilon < 0.90 {
			t.Errorf("[%s] entity %s precision %.4f below target 0.90 (tp=%d fp=%d)", scope, typ, m.Precision, m.TP, m.FP)
		}
	}
}

func mergeTypeMetrics(a, b map[string]typeMetric) map[string]typeMetric {
	type counts struct{ tp, fp, fn int }
	acc := make(map[string]*counts)
	add := func(src map[string]typeMetric) {
		for typ, m := range src {
			c, ok := acc[typ]
			if !ok {
				c = &counts{}
				acc[typ] = c
			}
			c.tp += m.TP
			c.fp += m.FP
			c.fn += m.FN
		}
	}
	add(a)
	add(b)
	out := make(map[string]typeMetric, len(acc))
	for typ, c := range acc {
		out[typ] = computeMetric(c.tp, c.fp, c.fn)
	}
	return out
}

func TestCorpusMetrics(t *testing.T) {
	entries := loadTextCorpus(t, textCorpusPath)
	if len(entries) < 150 {
		t.Fatalf("expected at least 150 text corpus entries, got %d", len(entries))
	}
	docEntries := loadDocCorpus(t, docCorpusDir)
	if len(docEntries) < 10 {
		t.Fatalf("expected at least 10 whole-document corpus entries, got %d", len(docEntries))
	}

	textRes := evaluateCorpusCases(t, entries, func(s string) []detector.TextMatch {
		return detector.FindTextMatches(s)
	})
	docRes := evaluateCorpusCases(t, docEntries, func(doc string) []detector.TextMatch {
		idx := detector.NewPersonIndex()
		idx.AddText(doc)
		return detector.FindTextMatchesInContext(doc, nil, idx)
	})
	docLineRes := evaluateCorpusCases(t, docEntries, func(doc string) []detector.TextMatch {
		lines := strings.SplitAfter(doc, "\n")
		idx := detector.NewPersonIndex()
		for _, line := range lines {
			idx.AddText(line)
		}
		var out []detector.TextMatch
		offset := 0
		for _, line := range lines {
			for _, m := range detector.FindTextMatchesInContext(line, nil, idx) {
				m.Start += offset
				m.End += offset
				out = append(out, m)
			}
			offset += len(line)
		}
		return out
	})
	combined := mergeTypeMetrics(textRes.metrics, docRes.metrics)

	t.Log(formatTypeMetricsTable("TEXT CORPUS BY TYPE", textRes.metrics))
	if len(textRes.details) > 0 {
		t.Logf("Text mismatches (%d):\n%s", len(textRes.details), strings.Join(textRes.details, "\n"))
	}
	t.Log(formatTypeMetricsTable("DOCS CORPUS BY TYPE", docRes.metrics))
	t.Log(formatDocMetricsTable(docRes.perCase))
	t.Log(formatTypeMetricsTable("DOCS LINE/PARAGRAPH BOUNDARY BY TYPE", docLineRes.metrics))
	t.Log(formatTypeMetricsTable("COMBINED CORPUS BY TYPE", combined))
	if len(docRes.details) > 0 {
		t.Logf("Docs mismatches (%d):\n%s", len(docRes.details), strings.Join(docRes.details, "\n"))
	}
	if len(docLineRes.details) > 0 {
		t.Logf("Docs line-boundary mismatches (%d):\n%s", len(docLineRes.details), strings.Join(docLineRes.details, "\n"))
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
		checkUpdateSection(t, "text", textRes, base.Text, base.PassingIDs)
		checkUpdateSection(t, "docs", docRes, base.Docs, base.DocsPassingIDs)
		base.Text = textRes.metrics
		base.PassingIDs = textRes.passingIDs
		base.ForbidIDs = textRes.forbidIDs
		base.Docs = docRes.metrics
		base.DocsPassingIDs = docRes.passingIDs
		base.DocsForbidIDs = docRes.forbidIDs
		writeBaselineFile(t, corpusBaselinePath, &base)
		checkTargetThresholds(t, "text", textRes.metrics)
		checkTargetThresholds(t, "docs", docRes.metrics)
		checkTargetThresholds(t, "docs-lines", docLineRes.metrics)
		checkTargetThresholds(t, "combined", combined)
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
	checkBaselineSection(t, "text", textRes, base.Text, base.PassingIDs, base.ForbidIDs)
	if len(base.Docs) == 0 {
		t.Errorf("docs metrics missing from baseline (run go test ./pkg/detector -run TestCorpusMetrics -update)")
	} else {
		checkBaselineSection(t, "docs", docRes, base.Docs, base.DocsPassingIDs, base.DocsForbidIDs)
	}
	checkTargetThresholds(t, "text", textRes.metrics)
	checkTargetThresholds(t, "docs", docRes.metrics)
	checkTargetThresholds(t, "docs-lines", docLineRes.metrics)
	checkTargetThresholds(t, "combined", combined)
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
