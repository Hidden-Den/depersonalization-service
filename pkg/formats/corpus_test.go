package formats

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
)

var (
	update      = flag.Bool("update", false, "rewrite baseline")
	forceUpdate = flag.Bool("force", false, "allow lowering column baseline during -update")
)

const (
	columnCorpusPath    = "../detector/testdata/corpus/columns.jsonl"
	columnBaselinePath  = "../detector/testdata/corpus/baseline.json"
	columnMetricEpsilon = 1e-9
)

type columnCorpusEntry struct {
	ID      string   `json:"id"`
	Header  string   `json:"header"`
	Samples []string `json:"samples"`
	Expect  string   `json:"expect"`
}

type columnBaselineMetric struct {
	Accuracy   float64  `json:"accuracy"`
	Correct    int      `json:"correct"`
	Total      int      `json:"total"`
	PassingIDs []string `json:"passing_ids,omitempty"`
}

type columnCorpusBaseline struct {
	Text           json.RawMessage       `json:"text,omitempty"`
	TextPassingIDs json.RawMessage       `json:"text_passing_ids,omitempty"`
	TextForbidIDs  json.RawMessage       `json:"text_forbid_ids,omitempty"`
	Docs           json.RawMessage       `json:"docs,omitempty"`
	DocsPassingIDs json.RawMessage       `json:"docs_passing_ids,omitempty"`
	DocsForbidIDs  json.RawMessage       `json:"docs_forbid_ids,omitempty"`
	Columns        *columnBaselineMetric `json:"columns,omitempty"`
}

func loadColumnCorpus(t *testing.T, path string) []columnCorpusEntry {
	t.Helper()

	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var entries []columnCorpusEntry
	seenIDs := make(map[string]bool)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry columnCorpusEntry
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
		if entry.Expect != "UNKNOWN" && ParseColumnType(entry.Expect) == ColUnknown {
			t.Fatalf("%s:%d: unknown expected column type %q", path, lineNum, entry.Expect)
		}
		entries = append(entries, entry)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return entries
}

func TestColumnCorpus(t *testing.T) {
	entries := loadColumnCorpus(t, columnCorpusPath)
	if len(entries) < 40 {
		t.Fatalf("expected at least 40 column corpus entries, got %d", len(entries))
	}

	correct := 0
	var mismatches []string
	passingSet := make(map[string]bool, len(entries))
	for _, tc := range entries {
		got := DetectColumnTypeWithSamples(tc.Header, tc.Samples).String()
		if got == tc.Expect {
			correct++
			passingSet[tc.ID] = true
		} else {
			mismatches = append(mismatches, fmt.Sprintf("%s (header=%q): got %s, want %s", tc.ID, tc.Header, got, tc.Expect))
		}
	}

	passingIDs := make([]string, 0, len(passingSet))
	for id := range passingSet {
		passingIDs = append(passingIDs, id)
	}
	sort.Strings(passingIDs)

	total := len(entries)
	accuracy := float64(correct) / float64(total)
	t.Logf("Columns accuracy: %.4f (%d/%d)", accuracy, correct, total)
	if len(mismatches) > 0 {
		t.Logf("Mismatched columns (%d):\n%s", len(mismatches), strings.Join(mismatches, "\n"))
	}

	if *update {
		var base columnCorpusBaseline
		if raw, err := os.ReadFile(columnBaselinePath); err == nil {
			if err := json.Unmarshal(raw, &base); err != nil {
				t.Fatalf("parse existing %s: %v", columnBaselinePath, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read %s: %v", columnBaselinePath, err)
		}
		if !*forceUpdate && base.Columns != nil {
			if accuracy+columnMetricEpsilon < base.Columns.Accuracy {
				t.Fatalf("refusing -update: column accuracy regression %.4f -> %.4f (pass -force to override)",
					base.Columns.Accuracy, accuracy)
			}
			for _, id := range base.Columns.PassingIDs {
				if !passingSet[id] {
					t.Fatalf("refusing -update: previously passing column case %q now fails (pass -force to override)", id)
				}
			}
		}
		base.Columns = &columnBaselineMetric{
			Accuracy:   accuracy,
			Correct:    correct,
			Total:      total,
			PassingIDs: passingIDs,
		}
		data, err := json.MarshalIndent(base, "", "  ")
		if err != nil {
			t.Fatalf("marshal baseline: %v", err)
		}
		data = append(data, '\n')
		tmp, err := os.CreateTemp(filepath.Dir(columnBaselinePath), "baseline-*.json.tmp")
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
		if err := os.Rename(tmpName, columnBaselinePath); err != nil {
			_ = os.Remove(tmpName)
			t.Fatalf("rename baseline: %v", err)
		}
		return
	}

	raw, err := os.ReadFile(columnBaselinePath)
	if err != nil {
		t.Fatalf("read %s (run with -update to generate): %v", columnBaselinePath, err)
	}
	var base columnCorpusBaseline
	if err := json.Unmarshal(raw, &base); err != nil {
		t.Fatalf("parse %s: %v", columnBaselinePath, err)
	}
	if base.Columns == nil {
		t.Fatalf("%s has no columns baseline (run pkg/formats with -update)", columnBaselinePath)
	}
	if accuracy+columnMetricEpsilon < base.Columns.Accuracy {
		t.Errorf("column accuracy regression: got %.6f (%d/%d), baseline %.6f (%d/%d); mismatches:\n%s",
			accuracy, correct, total, base.Columns.Accuracy, base.Columns.Correct, base.Columns.Total, strings.Join(mismatches, "\n"))
	}
	for _, id := range base.Columns.PassingIDs {
		if !passingSet[id] {
			t.Errorf("regression: previously passing column case %q now fails", id)
		}
	}
}
