package formats

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/anonymizer"
)

// freeTextBatchRowsFixture has enough distinct comments to make PrefetchFreeText
// spread work over several goroutines, plus repeats served from the cache.
func freeTextBatchRowsFixture(n int) [][]string {
	surnames := []string{"Иванов", "Петров", "Сидоров", "Кузнецов", "Смирнов", "Попов"}
	rows := [][]string{{"ФИО", "Комментарий", "Код"}}
	for i := 0; i < n; i++ {
		s := surnames[i%len(surnames)]
		comment := ""
		switch i % 4 {
		case 0:
			comment = fmt.Sprintf("Звонил +7 916 %03d-%02d-%02d, просил перезвонить", i%1000, i%100, (i/7)%100)
		case 1:
			comment = fmt.Sprintf("Согласовано с %sым, заявка №%d", s, 1000+i)
		case 2:
			comment = "Перенос сроков по заявлению"
		}
		rows = append(rows, []string{fmt.Sprintf("%s Иван Петрович", s), comment, fmt.Sprintf("K-%d", i)})
	}
	return rows
}

func processWithProcs(t *testing.T, procs int, run func() []byte) []byte {
	t.Helper()
	prev := runtime.GOMAXPROCS(procs)
	defer runtime.GOMAXPROCS(prev)
	return run()
}

func TestFreeTextBatch_ParallelMatchesSequential_CSV(t *testing.T) {
	var in bytes.Buffer
	cw := csv.NewWriter(&in)
	_ = cw.WriteAll(freeTextBatchRowsFixture(3*freeTextBatchRows + 7))
	run := func() []byte {
		var out bytes.Buffer
		opts := map[string]interface{}{
			"salt":                  "batch-salt",
			"column_modes_by_sheet": map[string]map[int]string{"": {2: "free_text"}},
		}
		if err := NewCSVHandler(anonymizer.New("batch-salt")).Process(context.Background(), bytes.NewReader(in.Bytes()), &out, opts); err != nil {
			t.Fatalf("Process: %v", err)
		}
		return out.Bytes()
	}
	seq := processWithProcs(t, 1, run)
	par := processWithProcs(t, max(4, runtime.NumCPU()), run)
	if !bytes.Equal(seq, par) {
		t.Fatal("parallel free-text output differs from sequential output")
	}
	if !strings.Contains(string(par), "[Тел_") || !strings.Contains(string(par), "[ФИО_") {
		t.Fatalf("free-text column was not anonymized:\n%.400s", par)
	}
	if strings.Contains(string(par), "+7 916") {
		t.Fatal("phone leaked from free-text column")
	}
}

func TestFreeTextBatch_ParallelMatchesSequential_XLSX(t *testing.T) {
	f := excelize.NewFile()
	for i, r := range freeTextBatchRowsFixture(2*freeTextBatchRows + 3) {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		row := make([]interface{}, len(r))
		for j, v := range r {
			row[j] = v
		}
		_ = f.SetSheetRow("Sheet1", cell, &row)
	}
	raw, err := f.WriteToBuffer()
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	run := func() []byte {
		var out bytes.Buffer
		opts := map[string]interface{}{
			"salt":                  "batch-salt",
			"column_modes_by_sheet": map[string]map[int]string{"Sheet1": {2: "free_text"}},
		}
		if err := NewExcelHandler(anonymizer.New("batch-salt")).Process(context.Background(), bytes.NewReader(raw.Bytes()), &out, opts); err != nil {
			t.Fatalf("Process: %v", err)
		}
		of, err := excelize.OpenReader(bytes.NewReader(out.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		defer of.Close()
		rows, err := of.GetRows("Sheet1")
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, r := range rows {
			b.WriteString(strings.Join(r, "\t"))
			b.WriteByte('\n')
		}
		return []byte(b.String())
	}
	seq := processWithProcs(t, 1, run)
	par := processWithProcs(t, max(4, runtime.NumCPU()), run)
	if !bytes.Equal(seq, par) {
		t.Fatal("parallel free-text output differs from sequential output")
	}
	if !strings.Contains(string(par), "[Тел_") {
		t.Fatal("free-text column was not anonymized")
	}
}
