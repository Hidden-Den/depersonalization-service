package formats

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strings"
	"sync"
	"unicode/utf16"

	"github.com/TsubasaBE/go-xlsb/biff12"
	"github.com/TsubasaBE/go-xlsb/numfmt"
	"github.com/TsubasaBE/go-xlsb/record"
	"github.com/TsubasaBE/go-xlsb/styles"

	"dep_service/pkg/workload"
)

const (
	// xlsbChunkBytes is how much of a sheet is decoded as one unit. Only a few chunks are in
	// memory at a time, so a sheet of any size needs a constant amount of it.
	xlsbChunkBytes = 1 << 20
	// xlsbMaxRecordBytes rejects corrupt record lengths.
	xlsbMaxRecordBytes = 10 << 20
	xlsbMaxRow         = 0xFFFFF
	xlsbMaxCol         = 0x3FFF
	// xlsbFormatCacheSize caps the cache of formatted numbers kept per worker.
	xlsbFormatCacheSize = 50000
	// xlsbCellSt is BrtCellSt (MS-XLSB 2.4.317), a cell with an inline XLWideString value. go-xlsb
	// has no constant for it and skips it.
	xlsbCellSt = 0x0006
	// xlsbCellRString is BrtCellRString (MS-XLSB 2.4.316), a cell with an inline RichStr value
	// (formatting runs or phonetic data). go-xlsb skips it too.
	xlsbCellRString = 0x003E
)

// xlsbBook reads .xlsb workbooks sheet by sheet as a stream. go-xlsb loads a whole sheet into
// memory (hundreds of megabytes for a large report), so only its number formatting and shared
// string parsing are used here.
type xlsbBook struct {
	zr       *zip.ReadCloser
	files    map[string]*zip.File
	sheets   []xlsbSheetRef
	strings  []string
	styles   []xlsbStyle
	date1904 bool
}

type xlsbSheetRef struct {
	name string
	path string
}

type xlsbStyle struct {
	styles.XFStyle
	plainText bool // the format does not change text values
}

func openXLSB(filePath string) (*xlsbBook, error) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil, err
	}
	b := &xlsbBook{zr: zr, files: make(map[string]*zip.File, len(zr.File))}
	for _, f := range zr.File {
		b.files[f.Name] = f
	}
	for _, load := range []func() error{b.loadWorkbook, b.loadStrings, b.loadStyles} {
		if err := load(); err != nil {
			_ = zr.Close()
			return nil, err
		}
	}
	return b, nil
}

func (b *xlsbBook) Close() error { return b.zr.Close() }

// Sheets returns sheet names in workbook order.
func (b *xlsbBook) Sheets() []string {
	names := make([]string, len(b.sheets))
	for i, s := range b.sheets {
		names[i] = s.name
	}
	return names
}

// SheetByName returns the sheet with the given name, ignoring case.
func (b *xlsbBook) SheetByName(name string) (*xlsbSheet, error) {
	lower := strings.ToLower(name)
	for _, s := range b.sheets {
		if strings.ToLower(s.name) != lower {
			continue
		}
		f := b.files[s.path]
		if f == nil {
			return nil, fmt.Errorf("sheet %q: %q not found in archive", name, s.path)
		}
		return &xlsbSheet{book: b, file: f}, nil
	}
	return nil, fmt.Errorf("sheet %q not found", name)
}

func (b *xlsbBook) readPart(name string) ([]byte, bool, error) {
	f := b.files[name]
	if f == nil {
		return nil, false, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, true, err
	}
	defer rc.Close()
	data, err := readLimited(rc, maxArchiveEntryBytes, name)
	return data, true, err
}

// eachRecord calls fn for every BIFF12 record of a small workbook part.
func eachRecord(data []byte, fn func(id int, payload []byte) error) error {
	rdr := record.NewReader(bytes.NewReader(data))
	for {
		id, payload, err := rdr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := fn(id, payload); err != nil {
			return err
		}
	}
}

func (b *xlsbBook) loadWorkbook() error {
	relsData, ok, err := b.readPart("xl/_rels/workbook.bin.rels")
	if err != nil || !ok {
		return fmt.Errorf("workbook relationships are missing or unreadable: %v", err)
	}
	var rels struct {
		Items []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.Unmarshal(relsData, &rels); err != nil {
		return fmt.Errorf("parse workbook relationships: %w", err)
	}
	targets := make(map[string]string, len(rels.Items))
	for _, r := range rels.Items {
		targets[r.ID] = r.Target
	}

	data, ok, err := b.readPart("xl/workbook.bin")
	if err != nil {
		return fmt.Errorf("read workbook.bin: %w", err)
	}
	if !ok {
		return errors.New("workbook.bin not found in archive")
	}
	return eachRecord(data, func(id int, payload []byte) error {
		switch id {
		case biff12.WorkbookPr:
			if len(payload) >= 4 {
				b.date1904 = binary.LittleEndian.Uint32(payload)&0x08 != 0
			}
		case biff12.Sheet:
			rr := record.NewRecordReader(payload)
			if err := rr.Skip(8); err != nil { // visibility and sheet id
				return fmt.Errorf("parse sheet record: %w", err)
			}
			relID, err := rr.ReadString()
			if err != nil {
				return fmt.Errorf("parse sheet record: %w", err)
			}
			name, err := rr.ReadString()
			if err != nil {
				return fmt.Errorf("parse sheet record: %w", err)
			}
			target, ok := targets[relID]
			if !ok {
				return fmt.Errorf("no relationship %q for sheet", relID)
			}
			target = strings.TrimPrefix(target, "/")
			if !strings.HasPrefix(target, "xl/") {
				target = "xl/" + target
			}
			b.sheets = append(b.sheets, xlsbSheetRef{name: name, path: path.Clean(target)})
		}
		return nil
	})
}

func (b *xlsbBook) loadStrings() error {
	data, ok, err := b.readPart("xl/sharedStrings.bin")
	if err != nil {
		return fmt.Errorf("read shared strings: %w", err)
	}
	if !ok {
		return nil
	}
	// go-xlsb reads the run count and phonetic size before the string, so it loses every
	// formatted or phonetic shared string. Each BrtSSTItem is a RichStr (MS-XLSB 2.5.121): one
	// flag byte, the XLWideString, then runs and phonetic data, which are not needed here.
	var u16 []uint16
	err = eachRecord(data, func(id int, p []byte) error {
		if id != biff12.Si {
			return nil
		}
		s := ""
		if len(p) > 0 {
			var ok bool
			if u16, ok = readXLWideString(p[1:], u16[:0]); ok {
				s = string(utf16.Decode(u16))
			}
		}
		b.strings = append(b.strings, s)
		return nil
	})
	if err != nil {
		return fmt.Errorf("parse shared strings: %w", err)
	}
	return nil
}

// readXLWideString decodes an XLWideString (MS-XLSB 2.5.168: a 4-byte character count, then
// UTF-16LE) at the start of p into buf.
func readXLWideString(p []byte, buf []uint16) ([]uint16, bool) {
	if len(p) < 4 {
		return buf, false
	}
	n := uint64(binary.LittleEndian.Uint32(p)) * 2
	p = p[4:]
	if uint64(len(p)) < n {
		return buf, false
	}
	for i := 0; i < int(n); i += 2 {
		buf = append(buf, binary.LittleEndian.Uint16(p[i:]))
	}
	return buf, true
}

func (b *xlsbBook) loadStyles() error {
	data, ok, err := b.readPart("xl/styles.bin")
	if err != nil {
		return fmt.Errorf("read styles: %w", err)
	}
	if !ok {
		return nil
	}
	formats := make(map[int]string)
	inCellXfs := false
	err = eachRecord(data, func(id int, payload []byte) error {
		switch id {
		case biff12.NumFmt:
			if len(payload) >= 2 {
				s, _ := record.NewRecordReader(payload[2:]).ReadString()
				formats[int(binary.LittleEndian.Uint16(payload))] = s
			}
		case biff12.CellXfs:
			inCellXfs = true
		case biff12.CellXfsEnd:
			inCellXfs = false
		case biff12.Xf:
			if !inCellXfs {
				return nil
			}
			var st xlsbStyle
			if len(payload) >= 4 {
				st.NumFmtID = int(binary.LittleEndian.Uint16(payload[2:]))
				st.FormatStr = formats[st.NumFmtID]
			}
			const probe = "\x01"
			st.plainText = numfmt.FormatValue(probe, st.NumFmtID, st.FormatStr, b.date1904) == probe
			b.styles = append(b.styles, st)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("parse styles: %w", err)
	}
	return nil
}

// xlsbSheet is one worksheet, read as a stream.
type xlsbSheet struct {
	book *xlsbBook
	file *zip.File
	// workers overrides the number of decoding goroutines when set.
	workers int
	err     error
}

// Err returns the first error of the latest Rows or CountRows call.
func (s *xlsbSheet) Err() error { return s.err }

// SetWorkers sets the number of decoding goroutines.
func (s *xlsbSheet) SetWorkers(n int) { s.workers = n }

// xlsbChunk is a run of complete rows: raw ROW and cell records.
type xlsbChunk struct {
	data  []byte
	width int // cells per row declared by the sheet
}

// scan reads the sheet and passes its rows to onRow (row index, before its cells) and onCell
// (a raw cell record). Either callback may return false to stop.
func (s *xlsbSheet) scan(onStart func(width int), onRow func(index int, raw []byte) bool, onCell func(raw []byte) bool) error {
	rc, err := s.file.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	br := bufio.NewReaderSize(rc, 256<<10)

	width, inData := 1, false
	var raw []byte
	for {
		id, n, head, err := readXLSBRecordHead(br, raw[:0])
		if err == io.EOF && !inData {
			return nil // no sheet data
		}
		if err == io.EOF {
			err = io.ErrUnexpectedEOF // the end-of-data record is missing
		}
		if err != nil {
			return fmt.Errorf("corrupt sheet stream: %w", err)
		}
		isRow := inData && id == biff12.Row
		isCell := inData && (id >= biff12.Blank && id <= biff12.FormulaBoolErr || id == xlsbCellRString)
		if !isRow && !isCell && id != biff12.Dimension {
			raw = head
			if _, err := br.Discard(n); err != nil {
				return fmt.Errorf("corrupt sheet stream: %w", err)
			}
			switch id {
			case biff12.SheetData:
				if !inData {
					inData = true
					onStart(width)
				}
			case biff12.SheetDataEnd:
				// Drain the part so that the archive checksum is verified.
				_, err := io.Copy(io.Discard, br)
				return err
			}
			continue
		}

		h := len(head)
		if cap(head) < h+n {
			head = append(make([]byte, 0, 2*(h+n)), head...)
		}
		raw = head[:h+n]
		if _, err := io.ReadFull(br, raw[h:]); err != nil {
			return fmt.Errorf("corrupt sheet stream: %w", err)
		}
		payload := raw[h:]
		switch {
		case isCell:
			if !onCell(raw) {
				return nil
			}
		case isRow:
			if len(payload) < 4 || binary.LittleEndian.Uint32(payload) > xlsbMaxRow {
				return errors.New("corrupt sheet stream: malformed row record")
			}
			if !onRow(int(binary.LittleEndian.Uint32(payload)), raw) {
				return nil
			}
		case !inData: // Dimension
			if w, ok := xlsbDimensionWidth(payload); ok {
				width = w
			}
		}
	}
}

func xlsbDimensionWidth(p []byte) (int, bool) {
	if len(p) < 16 {
		return 0, false
	}
	u := func(i int) uint32 { return binary.LittleEndian.Uint32(p[i:]) }
	r1, r2, c1, c2 := u(0), u(4), u(8), u(12)
	if r2 < r1 || c2 < c1 || r2 > xlsbMaxRow || c2 > xlsbMaxCol {
		return 0, false
	}
	return int(c2) + 1, true
}

// readXLSBRecordHead reads a record id and length, appending the raw bytes to buf.
func readXLSBRecordHead(br *bufio.Reader, buf []byte) (id, n int, raw []byte, err error) {
	for i := 0; ; i++ {
		c, err := br.ReadByte()
		if err != nil {
			if i > 0 && err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, 0, buf, err
		}
		buf = append(buf, c)
		id |= int(c) << (8 * i)
		if c&0x80 == 0 {
			break
		}
		if i == 3 {
			return 0, 0, buf, errors.New("record id is too long")
		}
	}
	for i := 0; ; i++ {
		c, err := br.ReadByte()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, 0, buf, err
		}
		buf = append(buf, c)
		n |= int(c&0x7F) << (7 * i)
		if c&0x80 == 0 {
			break
		}
		if i == 3 {
			return 0, 0, buf, errors.New("record length is too long")
		}
	}
	if n > xlsbMaxRecordBytes {
		return 0, 0, buf, fmt.Errorf("record of %d bytes is too large", n)
	}
	return id, n, buf, nil
}

// CountRows returns the number of rows Rows yields, without decoding cells.
func (s *xlsbSheet) CountRows() int {
	count, cur := 0, -1
	s.err = s.scan(func(int) {}, func(index int, _ []byte) bool {
		if index == cur {
			return true
		}
		if index > cur+1 {
			count += index - cur - 1
		}
		count++
		cur = index
		return true
	}, func([]byte) bool { return true })
	return count
}

// sample returns the leading rows: limit of them when limit > 0, otherwise the sample the
// columns are typed from (see SampleFill).
func (s *xlsbSheet) sample(limit int) ([][]string, error) {
	var rows [][]string
	cut := sampleCut{limit: limit}
	for row := range s.Rows {
		rows = append(rows, row)
		if cut.Add(row); cut.Done() {
			break
		}
	}
	return rows, s.err
}

// Rows iterates over all rows in order as display strings, including empty rows between used
// ones. Check Err after the loop. Rows may be kept by the caller.
func (s *xlsbSheet) Rows(yield func([]string) bool) {
	s.RowsPrepared(nil, nil)(yield)
}

// RowsPrepared is Rows with two optional speedups: with need set, only columns it accepts
// (0-based) are formatted and the rest stay empty; prepare runs on every block of rows in a
// worker goroutine before they are yielded.
func (s *xlsbSheet) RowsPrepared(need func(col int) bool, prepare func(rows [][]string)) func(yield func([]string) bool) {
	return func(yield func([]string) bool) {
		type block struct {
			rows  [][]string
			index []int
			width int
		}
		decoders := sync.Pool{New: func() any { return newXLSBDecoder(s.book, need) }}
		next := 0
		workers := s.workers
		if workers == 0 {
			workers = workload.Workers()
		}
		err := workload.Ordered(workers, s.chunks, func(c xlsbChunk) block {
			d := decoders.Get().(*xlsbDecoder)
			defer decoders.Put(d)
			b := block{width: c.width}
			b.rows, b.index = d.decode(c)
			if prepare != nil {
				prepare(b.rows)
			}
			return b
		}, func(b block) bool {
			for i, row := range b.rows {
				for ; next < b.index[i]; next++ {
					if !yield(make([]string, b.width)) {
						return false
					}
				}
				if !yield(row) {
					return false
				}
				next = b.index[i] + 1
			}
			return true
		})
		s.err = err
	}
}

// chunks splits the sheet into runs of complete rows.
func (s *xlsbSheet) chunks(emit func(xlsbChunk) bool) error {
	var c xlsbChunk
	fresh := func() { c.data = make([]byte, 0, xlsbChunkBytes+xlsbChunkBytes/8) }
	cur := -1
	stopped := false
	err := s.scan(func(width int) {
		c.width = width
		fresh()
	}, func(index int, raw []byte) bool {
		// A repeated record for the current row continues it.
		if index == cur {
			return true
		}
		cur = index
		if len(c.data) >= xlsbChunkBytes {
			if !emit(c) {
				stopped = true
				return false
			}
			fresh()
		}
		c.data = append(c.data, raw...)
		return true
	}, func(raw []byte) bool {
		if cur >= 0 {
			c.data = append(c.data, raw...)
		}
		return true
	})
	if err == nil && !stopped && len(c.data) > 0 {
		emit(c)
	}
	return err
}

type xlsbNumber struct {
	style int
	bits  uint64
}

// xlsbDecoder turns chunks into rows of display strings. Not safe for concurrent use.
type xlsbDecoder struct {
	book  *xlsbBook
	need  func(col int) bool
	cache map[xlsbNumber]string
	u16   []uint16
}

func newXLSBDecoder(b *xlsbBook, need func(int) bool) *xlsbDecoder {
	return &xlsbDecoder{book: b, need: need, cache: make(map[xlsbNumber]string)}
}

func (d *xlsbDecoder) decode(c xlsbChunk) (rows [][]string, index []int) {
	data := c.data
	var row []string
	for len(data) > 0 {
		// Record heads were validated by scan.
		id, i := 0, 0
		for {
			b := data[i]
			id |= int(b) << (8 * i)
			i++
			if b&0x80 == 0 {
				break
			}
		}
		n, shift := 0, 0
		for {
			b := data[i]
			n |= int(b&0x7F) << shift
			shift += 7
			i++
			if b&0x80 == 0 {
				break
			}
		}
		payload := data[i : i+n]
		data = data[i+n:]

		if id == biff12.Row {
			row = make([]string, c.width)
			rows = append(rows, row)
			index = append(index, int(binary.LittleEndian.Uint32(payload)))
			continue
		}
		if len(payload) < 4 {
			continue
		}
		col := int(binary.LittleEndian.Uint32(payload))
		if col > xlsbMaxCol || (d.need != nil && !d.need(col)) {
			continue
		}
		if col >= len(row) {
			row = append(row, make([]string, col+1-len(row))...)
			rows[len(rows)-1] = row
		}
		row[col] = d.cell(id, payload)
	}
	return rows, index
}

func (d *xlsbDecoder) cell(id int, p []byte) string {
	if len(p) < 8 || id == biff12.Blank {
		return ""
	}
	// MS-XLSB 2.5.9 Cell: iStyleRef is the low 24 bits, then fPhShow and reserved bits.
	style := int(binary.LittleEndian.Uint32(p[4:]) & 0x00FFFFFF)
	v := p[8:]
	const malformed = "#VALUE!"
	switch id {
	case biff12.Num:
		if len(v) < 4 {
			return d.text(malformed, style)
		}
		raw := int32(binary.LittleEndian.Uint32(v))
		var f float64
		if raw&2 != 0 {
			f = float64(raw >> 2)
		} else {
			f = math.Float64frombits(uint64(uint32(raw)&^3) << 32)
		}
		if raw&1 != 0 {
			f /= 100
		}
		return d.number(f, style)
	case biff12.Float, biff12.FormulaFloat:
		if len(v) < 8 {
			return d.text(malformed, style)
		}
		return d.number(math.Float64frombits(binary.LittleEndian.Uint64(v)), style)
	case biff12.String:
		if len(v) < 4 {
			return d.text(malformed, style)
		}
		idx := binary.LittleEndian.Uint32(v)
		if st := d.book.strings; uint64(idx) < uint64(len(st)) {
			return d.text(st[idx], style)
		}
		return d.text(fmt.Sprintf("<%d>", idx), style)
	case xlsbCellRString, xlsbCellSt, biff12.FormulaString:
		if id == xlsbCellRString {
			if len(v) < 1 {
				return d.text(malformed, style)
			}
			v = v[1:] // RichStr flags; runs and phonetic data follow the string
		}
		var ok bool
		if d.u16, ok = readXLWideString(v, d.u16[:0]); !ok {
			return d.text(malformed, style)
		}
		return d.text(string(utf16.Decode(d.u16)), style)
	case biff12.Bool, biff12.FormulaBool:
		if len(v) < 1 {
			return d.text(malformed, style)
		}
		if v[0] != 0 {
			return "TRUE"
		}
		return "FALSE"
	case biff12.BoolErr, biff12.FormulaBoolErr:
		if len(v) < 1 {
			return d.text(malformed, style)
		}
		return d.text(xlsbErrorText(v[0]), style)
	}
	return ""
}

func (d *xlsbDecoder) text(s string, style int) string {
	if style >= len(d.book.styles) || d.book.styles[style].plainText {
		return s
	}
	st := d.book.styles[style]
	return numfmt.FormatValue(s, st.NumFmtID, st.FormatStr, d.book.date1904)
}

func (d *xlsbDecoder) number(f float64, style int) string {
	key := xlsbNumber{style, math.Float64bits(f)}
	if s, ok := d.cache[key]; ok {
		return s
	}
	var s string
	if style >= len(d.book.styles) {
		s = fmt.Sprint(f)
	} else {
		st := d.book.styles[style]
		s = numfmt.FormatValue(f, st.NumFmtID, st.FormatStr, d.book.date1904)
	}
	if len(d.cache) < xlsbFormatCacheSize {
		d.cache[key] = s
	}
	return s
}

func xlsbErrorText(code byte) string {
	switch code {
	case 0x00:
		return "#NULL!"
	case 0x07:
		return "#DIV/0!"
	case 0x0F:
		return "#VALUE!"
	case 0x17:
		return "#REF!"
	case 0x1D:
		return "#NAME?"
	case 0x24:
		return "#NUM!"
	case 0x2A:
		return "#N/A"
	case 0x2B:
		return "#GETTING_DATA"
	}
	return fmt.Sprintf("0x%02x", code)
}
