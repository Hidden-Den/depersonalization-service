package formats

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// scanODSContentXMLRef is the encoding/xml scanner the fast tokenizer replaced,
// kept as the reference for parity tests.
func scanODSContentXMLRef(r io.Reader, raw []byte, v odsScanVisitor) error {
	dec := xml.NewDecoder(r)

	sheetIdx := -1
	sheetName := ""
	inSheet := false
	rowIdx := 0
	var curRow *odsRow
	var curCell *odsCell
	var pTextBuf bytes.Buffer
	var pStartOffset int
	pDepth := 0
	cellColIdx := 0

	stop := func(err error) error {
		if errors.Is(err, errStopODSScan) {
			return nil
		}
		return err
	}

	for {
		offsetBefore := int(dec.InputOffset())
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("xml decode error: %w", err)
		}
		offsetAfter := int(dec.InputOffset())

		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			switch {
			case local == "table" && odsNS(t.Name.Space, "table"):
				sheetIdx++
				sheetName = ""
				for _, a := range t.Attr {
					if a.Name.Local == "name" {
						sheetName = a.Value
						break
					}
				}
				if sheetName == "" {
					sheetName = fmt.Sprintf("Sheet%d", sheetIdx+1)
				}
				inSheet = true
				rowIdx = 0
				if v.onSheet != nil {
					if err := v.onSheet(sheetIdx, sheetName); err != nil {
						return stop(err)
					}
				}
			case local == "table-row" && odsNS(t.Name.Space, "table") && inSheet:
				curRow = &odsRow{rowIdx: rowIdx}
				cellColIdx = 0
			case (local == "table-cell" || local == "covered-table-cell") && odsNS(t.Name.Space, "table") && curRow != nil:
				curCell = &odsCell{colIdx: cellColIdx, repeat: 1}
				if raw != nil {
					if offsetBefore >= 0 && offsetAfter <= len(raw) && offsetBefore <= offsetAfter {
						curCell.tagBytes = raw[offsetBefore:offsetAfter]
					}
					curCell.startOffset = offsetBefore
					curCell.endOffset = offsetAfter
				}
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "number-columns-repeated":
						if n, err := strconv.Atoi(a.Value); err == nil && n > 1 {
							curCell.repeat = n
						}
					case "string-value":
						if odsNS(a.Name.Space, "office") {
							curCell.attrString = a.Value
						}
					case "date-value":
						if odsNS(a.Name.Space, "office") {
							curCell.attrDate = a.Value
						}
					case "value":
						if odsNS(a.Name.Space, "office") {
							curCell.attrValue = a.Value
						}
					}
				}
			case local == "p" && odsNS(t.Name.Space, "text") && curCell != nil:
				if pDepth == 0 {
					pStartOffset = offsetAfter
					pTextBuf.Reset()
				}
				pDepth++
			default:
				if curCell != nil && pDepth > 0 {
					pDepth++
				}
			}

		case xml.CharData:
			if curCell != nil && pDepth > 0 {
				pTextBuf.Write(t)
			}

		case xml.EndElement:
			local := t.Name.Local
			isP := local == "p" && odsNS(t.Name.Space, "text")
			switch {
			case isP && curCell != nil:
				pDepth--
				if pDepth == 0 {
					pText := pTextBuf.String()
					curCell.paragraphs = append(curCell.paragraphs, odsTextP{
						startOffset: pStartOffset,
						endOffset:   offsetBefore,
						text:        pText,
					})
					if curCell.fullText == "" {
						curCell.fullText = pText
					} else {
						curCell.fullText += "\n" + pText
					}
					pTextBuf.Reset()
				}
			case curCell != nil && pDepth > 0:
				pDepth--
			case (local == "table-cell" || local == "covered-table-cell") && odsNS(t.Name.Space, "table") && curRow != nil && curCell != nil:
				if raw != nil {
					curCell.endOffset = offsetAfter
				}
				if curCell.fullText == "" && len(curCell.paragraphs) == 0 {
					switch {
					case curCell.attrString != "":
						curCell.fullText = curCell.attrString
					case curCell.attrDate != "":
						curCell.fullText = curCell.attrDate
					case curCell.attrValue != "":
						curCell.fullText = curCell.attrValue
					}
				}
				curRow.cells = append(curRow.cells, *curCell)
				cellColIdx += curCell.repeat
				curCell = nil
			case local == "table-row" && odsNS(t.Name.Space, "table") && curRow != nil:
				row := curRow
				curRow = nil
				if v.onRow != nil {
					if err := v.onRow(sheetIdx, sheetName, rowIdx, row); err != nil {
						return stop(err)
					}
				}
				rowIdx++
			case local == "table" && odsNS(t.Name.Space, "table") && inSheet:
				inSheet = false
				if v.onSheetEnd != nil {
					if err := v.onSheetEnd(sheetIdx, sheetName, rowIdx); err != nil {
						return stop(err)
					}
				}
			}
		}
	}
	return nil
}

const odsTokenizerFixture = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE x>
<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
<office:body><office:spreadsheet>
<!-- a comment with <table:table-row> inside -->
<table:table table:name="Лист &amp; &#1040;&#x411;">
<table:table-column table:number-columns-repeated="3"/>
<table:table-row><table:table-cell office:value-type="string"><text:p>ФИО</text:p></table:table-cell><table:table-cell><text:p>Комментарий</text:p></table:table-cell><table:table-cell table:number-columns-repeated="2"/></table:table-row>
<table:table-row>
  <table:table-cell office:value-type="string" table:style-name="a&gt;b" note='x>"y"'><text:p>Иванов <text:span text:style-name="T1">Иван</text:span> &lt;Иванович&gt;</text:p></table:table-cell>
  <table:table-cell><text:p></text:p><text:p>вторая&#10;строка</text:p><text:p><![CDATA[<raw & text>]]></text:p></table:table-cell>
  <table:covered-table-cell/>
  <table:table-cell office:value-type="float" office:value="42.5"/>
  <table:table-cell office:value-type="date" office:date-value="2025-03-12"></table:table-cell>
  <table:table-cell office:value-type="string" office:string-value="атрибут &quot;q&quot;"/>
</table:table-row>
<table:table-row table:number-rows-repeated="2"><table:table-cell><text:p>a` + "\r\n" + `b<text:s text:c="2"/>c<text:tab/>d</text:p></table:table-cell></table:table-row>
</table:table>
<table:table table:name="Второй"><table:table-row><table:table-cell><text:p>x</text:p></table:table-cell></table:table-row></table:table>
<table:table><table:table-row><table:table-cell/></table:table-row></table:table>
</office:spreadsheet></office:body></office:document-content>`

type odsScanEvent struct {
	Kind  string
	Sheet int
	Name  string
	Row   int
	Cells []odsCell
}

func collectODSScan(t *testing.T, scan func(odsScanVisitor) error) []odsScanEvent {
	t.Helper()
	var ev []odsScanEvent
	err := scan(odsScanVisitor{
		onSheet: func(i int, name string) error {
			ev = append(ev, odsScanEvent{Kind: "sheet", Sheet: i, Name: name})
			return nil
		},
		onRow: func(i int, name string, r int, row *odsRow) error {
			ev = append(ev, odsScanEvent{Kind: "row", Sheet: i, Name: name, Row: r, Cells: row.cells})
			return nil
		},
		onSheetEnd: func(i int, name string, rows int) error {
			ev = append(ev, odsScanEvent{Kind: "end", Sheet: i, Name: name, Row: rows})
			return nil
		},
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	return ev
}

func TestODSTokenizer_MatchesEncodingXML(t *testing.T) {
	raw := []byte(odsTokenizerFixture)
	for _, withRaw := range []bool{true, false} {
		t.Run(fmt.Sprintf("raw=%v", withRaw), func(t *testing.T) {
			var buf []byte
			if withRaw {
				buf = raw
			}
			want := collectODSScan(t, func(v odsScanVisitor) error { return scanODSContentXMLRef(bytes.NewReader(raw), buf, v) })
			got := collectODSScan(t, func(v odsScanVisitor) error { return scanODSContent(bytes.NewReader(raw), buf, v) })
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("tokenizer scan differs from encoding/xml\n got: %+v\nwant: %+v", got, want)
			}
		})
	}
}

// oneByteReader forces the tokenizer to refill its window at every byte.
type oneByteReader struct{ r io.Reader }

func (o oneByteReader) Read(p []byte) (int, error) {
	if len(p) > 1 {
		p = p[:1]
	}
	return o.r.Read(p)
}

func TestODSTokenizer_TinyReads(t *testing.T) {
	raw := []byte(odsTokenizerFixture)
	want := collectODSScan(t, func(v odsScanVisitor) error { return scanODSContent(bytes.NewReader(raw), nil, v) })
	got := collectODSScan(t, func(v odsScanVisitor) error {
		return scanODSContent(oneByteReader{bytes.NewReader(raw)}, nil, v)
	})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("byte-by-byte scan differs\n got: %+v\nwant: %+v", got, want)
	}
}

func TestODSTokenizer_Malformed(t *testing.T) {
	for _, in := range []string{"<a><table:table", "<a><!-- x", "<a><![CDATA[x"} {
		if err := scanODSContent(strings.NewReader(in), nil, odsScanVisitor{}); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
}

var _ = errors.New
var _ = strconv.Itoa
var _ = xml.Name{}

func TestODSTokenizer_CountRowsMatchesFullScan(t *testing.T) {
	raw := []byte(odsTokenizerFixture + "")
	counts := func(stopAfter int) []int {
		var out []int
		seen := 0
		err := scanODSContent(bytes.NewReader(raw), nil, odsScanVisitor{
			onSheet: func(int, string) error { seen = 0; return nil },
			onRow: func(int, string, int, *odsRow) error {
				if seen++; stopAfter > 0 && seen >= stopAfter {
					return errCountODSRows
				}
				return nil
			},
			onSheetEnd: func(_ int, _ string, rows int) error { out = append(out, rows); return nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	full := counts(0)
	for _, n := range []int{1, 2} {
		if got := counts(n); !reflect.DeepEqual(got, full) {
			t.Fatalf("counting after %d rows gave %v, full scan %v", n, got, full)
		}
	}
}
