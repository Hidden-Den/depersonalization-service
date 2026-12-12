package formats_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/formats"
)

func TestSampleFill(t *testing.T) {
	var dense formats.SampleFill
	for i := 1; i <= formats.SheetSampleRows; i++ {
		if dense.Full() {
			t.Fatalf("dense sample full after %d rows", i-1)
		}
		dense.Add([]string{"a", "b"})
	}
	if !dense.Full() {
		t.Fatal("dense sample not full after SheetSampleRows rows")
	}

	// The second column is empty for 300 rows: the sample goes on until it has its 200 values.
	var late formats.SampleFill
	rows := 0
	for !late.Full() {
		rows++
		v := ""
		if rows > 300 {
			v = "x"
		}
		late.Add([]string{"1", v})
	}
	if rows != 300+formats.SheetSampleRows {
		t.Fatalf("late sample: %d rows, want %d", rows, 300+formats.SheetSampleRows)
	}

	// A column that stays empty stops the sample at SheetSampleMaxRows.
	var empty formats.SampleFill
	rows = 0
	for !empty.Full() {
		rows++
		empty.Add([]string{"1", ""})
	}
	if rows != formats.SheetSampleMaxRows {
		t.Fatalf("empty column: %d rows, want %d", rows, formats.SheetSampleMaxRows)
	}
}

// lateColumnRows is a table whose last two columns, under neutral headers, are empty in
// the first 300 data rows and hold e-mails and names after.
func lateColumnRows() [][]string {
	rows := [][]string{{"Номер", "Поле1", "Поле2"}}
	for i := 1; i <= 1000; i++ {
		mail, note := "", ""
		if i > 300 {
			mail = fmt.Sprintf("user%d@example.test", i)
			note = "Перезвонил Ковалёв Артём Сергеевич"
		}
		rows = append(rows, []string{fmt.Sprint(i), mail, note})
	}
	return rows
}

func TestCSVProcess_ColumnFilledLate(t *testing.T) {
	var in strings.Builder
	for _, r := range lateColumnRows() {
		in.WriteString(strings.Join(r, ";") + "\n")
	}
	var out bytes.Buffer
	err := formats.NewCSVHandler(anonymizer.New("salt")).Process(context.Background(), strings.NewReader(in.String()), &out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "@example.test") {
		t.Fatal("e-mails below row 200 left in the output")
	}
}

func TestExcelProcess_ColumnFilledLate(t *testing.T) {
	f := excelize.NewFile()
	for i, r := range lateColumnRows() {
		for j, v := range r {
			cell, _ := excelize.CoordinatesToCellName(j+1, i+1)
			_ = f.SetCellValue("Sheet1", cell, v)
		}
	}
	var in bytes.Buffer
	if err := f.Write(&in); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := formats.NewExcelHandler(anonymizer.New("salt")).Process(context.Background(), &in, &out, nil); err != nil {
		t.Fatal(err)
	}
	res, err := excelize.OpenReader(&out)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := res.GetRows("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if len(r) > 1 && strings.Contains(r[1], "@example.test") {
			t.Fatalf("e-mail left in the output: %q", r[1])
		}
	}
}

// A column empty past SheetSampleMaxRows stays untouched, and the save reports it.
func TestCSVProcess_ReportsColumnPastSample(t *testing.T) {
	var in strings.Builder
	in.WriteString("Номер;Поле1;Поле2\n")
	for i := 1; i <= formats.SheetSampleMaxRows+500; i++ {
		mail, other := "", ""
		if i > formats.SheetSampleMaxRows {
			mail = fmt.Sprintf("user%d@example.test", i)
		}
		if i > formats.SheetSampleMaxRows+400 {
			other = "Перезвонил Ковалёв Артём Сергеевич"
		}
		fmt.Fprintf(&in, "%d;%s;%s\n", i, mail, other)
	}
	unchecked := &formats.UncheckedColumns{}
	var out bytes.Buffer
	err := formats.NewCSVHandler(anonymizer.New("salt")).Process(context.Background(), strings.NewReader(in.String()), &out,
		map[string]interface{}{"unchecked_columns": unchecked})
	if err != nil {
		t.Fatal(err)
	}
	got := unchecked.List()
	if len(got) != 2 || got[0].Column != 2 || got[0].Categories[0] != "EMAIL" || got[1].Column != 3 || got[1].Header != "Поле2" {
		t.Fatalf("unchecked = %+v", got)
	}
}

func TestExcelProcess_ReportsColumnPastSample(t *testing.T) {
	f := excelize.NewFile()
	sw, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	_ = sw.SetRow("A1", []interface{}{"Номер", "Поле1"})
	for i := 1; i <= formats.SheetSampleMaxRows+300; i++ {
		row := []interface{}{i}
		if i > formats.SheetSampleMaxRows {
			row = append(row, fmt.Sprintf("+7 900 %03d-%02d-%02d", i%1000, i%100, (i/7)%100))
		}
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		_ = sw.SetRow(cell, row)
	}
	if err := sw.Flush(); err != nil {
		t.Fatal(err)
	}
	var in bytes.Buffer
	if err := f.Write(&in); err != nil {
		t.Fatal(err)
	}
	unchecked := &formats.UncheckedColumns{}
	var out bytes.Buffer
	err = formats.NewExcelHandler(anonymizer.New("salt")).Process(context.Background(), &in, &out,
		map[string]interface{}{"unchecked_columns": unchecked})
	if err != nil {
		t.Fatal(err)
	}
	got := unchecked.List()
	if len(got) != 1 || got[0].Sheet != "Sheet1" || got[0].Column != 2 || got[0].Categories[0] != "PHONE" {
		t.Fatalf("unchecked = %+v", got)
	}
}
