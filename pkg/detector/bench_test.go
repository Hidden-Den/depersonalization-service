package detector

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildBenchmarkCorpusText(tb testing.TB, targetBytes int) string {
	tb.Helper()
	f, err := os.Open(filepath.Join("testdata", "corpus", "text.jsonl"))
	if err != nil {
		tb.Fatalf("open corpus text.jsonl: %v", err)
	}
	defer f.Close()

	var chunk strings.Builder
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var item struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			tb.Fatalf("unmarshal corpus line: %v", err)
		}
		if item.Text != "" {
			chunk.WriteString(item.Text)
			chunk.WriteByte('\n')
		}
	}
	if err := sc.Err(); err != nil {
		tb.Fatalf("scan corpus: %v", err)
	}

	unit := chunk.String()
	if unit == "" {
		tb.Fatal("empty corpus chunk")
	}

	var out strings.Builder
	out.Grow(targetBytes + len(unit))
	for out.Len() < targetBytes {
		out.WriteString(unit)
	}
	return out.String()
}

// BenchmarkFindTextMatches measures detector throughput on ~1 MB of realistic corpus text.
func BenchmarkFindTextMatches(b *testing.B) {
	text := buildBenchmarkCorpusText(b, 1<<20)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = FindTextMatches(text)
	}
}
