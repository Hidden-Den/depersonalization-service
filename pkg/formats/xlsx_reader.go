package formats

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/net/html/charset"

	"dep_service/pkg/workload"
)

const (
	// xlsxChunkBytes is how much worksheet XML is decoded as one unit; the first unit is small so
	// that reading only the top of a sheet is cheap.
	xlsxChunkBytes      = 1 << 20
	xlsxFirstChunkBytes = 64 << 10
	// xlsxReadBytes is how much of the compressed file is read at once.
	xlsxReadBytes = 256 << 10
	// xlsxMaxRowBytes rejects absurdly long rows, which have to be held in memory.
	xlsxMaxRowBytes = 256 << 20
	// xlsxHeadBytes is where the <dimension> element of a worksheet is looked for.
	xlsxHeadBytes = 64 << 10
	// xlsxMaxUnpackedBytes is the limit excelize sets on the unpacked size of a workbook.
	xlsxMaxUnpackedBytes = 16 << 30
	// xlsxFormatCacheSize caps the cache of formatted values kept per worker.
	xlsxFormatCacheSize = 50000
	// xlsxRowBatch is how many rows XLSXRows receives at a time.
	xlsxRowBatch = 64
)

// XLSXFile reads .xlsx workbooks as a stream. It yields the same values as excelize, which parses
// worksheets with encoding/xml in one thread and is tens of times slower on large files. Number
// formatting is still done by excelize.
type XLSXFile struct {
	zr      *zip.Reader
	closer  io.Closer
	sheets  []xlsxSheetRef
	strings []string
	styles  []byte // styles.xml
	xfCount int
	date04  bool

	decoders sync.Pool
	mu       sync.Mutex
	merges   map[string][]string
}

type xlsxSheetRef struct {
	name string
	file *zip.File // nil if the part is missing
}

// OpenXLSX opens the workbook at path.
func OpenXLSX(path string) (*XLSXFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	stat, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	x, err := newXLSXFile(f, stat.Size())
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	x.closer = f
	return x, nil
}

// openXLSXReader opens a workbook that is only available as a stream.
func openXLSXReader(r io.Reader) (*XLSXFile, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return newXLSXFile(bytes.NewReader(data), int64(len(data)))
}

func newXLSXFile(r io.ReaderAt, size int64) (*XLSXFile, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		if errors.Is(err, zip.ErrFormat) {
			return nil, fmt.Errorf("%w: %w", excelize.ErrWorkbookFileFormat, err)
		}
		return nil, err
	}
	// By default an archive is read in 4 KiB pieces.
	zr.RegisterDecompressor(zip.Deflate, func(r io.Reader) io.ReadCloser {
		return flate.NewReader(bufio.NewReaderSize(r, xlsxReadBytes))
	})
	var total uint64
	for _, f := range zr.File {
		if f.UncompressedSize64 > xlsxMaxUnpackedBytes || total+f.UncompressedSize64 > xlsxMaxUnpackedBytes {
			return nil, fmt.Errorf("unpacked workbook exceeds %d bytes", int64(xlsxMaxUnpackedBytes))
		}
		total += f.UncompressedSize64
	}
	x := &XLSXFile{zr: zr, merges: make(map[string][]string)}
	x.decoders.New = func() any { return &xlsxDecoder{book: x, cache: make(map[xlsxValueKey]string)} }
	for _, load := range []func() error{x.loadWorkbook, x.loadStrings, x.loadStyles} {
		if err := load(); err != nil {
			return nil, err
		}
	}
	return x, nil
}

// Close releases the file.
func (x *XLSXFile) Close() error {
	if x.closer == nil {
		return nil
	}
	return x.closer.Close()
}

// GetSheetList returns sheet names in workbook order.
func (x *XLSXFile) GetSheetList() []string {
	names := make([]string, len(x.sheets))
	for i, s := range x.sheets {
		names[i] = s.name
	}
	return names
}

// part finds an archive entry ignoring case and the direction of slashes.
func (x *XLSXFile) part(name string) *zip.File {
	for _, f := range x.zr.File {
		if strings.EqualFold(strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "/"), name) {
			return f
		}
	}
	return nil
}

func (x *XLSXFile) readPart(name string) ([]byte, error) {
	f := x.part(name)
	if f == nil {
		return nil, nil
	}
	rc, err := openXMLPart(f)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	defer rc.Close()
	data, err := readLimited(rc, maxArchiveEntryBytes, name)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	return data, nil
}

type xmlPart struct {
	io.Reader
	io.Closer
}

var reXMLEncoding = regexp.MustCompile(`^(?:\xEF\xBB\xBF)?<\?xml[^>]*?\sencoding\s*=\s*["']([^"']+)["']`)

// openXMLPart opens an XML part as UTF-8.
func openXMLPart(f *zip.File) (io.ReadCloser, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	head := make([]byte, 256)
	n, err := io.ReadFull(rc, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		_ = rc.Close()
		return nil, err
	}
	var r io.Reader = io.MultiReader(bytes.NewReader(head[:n]), rc)
	if m := reXMLEncoding.FindSubmatch(head[:n]); m != nil && !strings.EqualFold(string(m[1]), "utf-8") {
		if r, err = charset.NewReaderLabel(string(m[1]), r); err != nil {
			_ = rc.Close()
			return nil, err
		}
	}
	return xmlPart{r, rc}, nil
}

func (x *XLSXFile) loadWorkbook() error {
	data, err := x.readPart("xl/workbook.xml")
	if err != nil {
		return err
	}
	if data == nil {
		return errors.New("xl/workbook.xml not found in archive")
	}
	var wb struct {
		Pr struct {
			Date1904 string `xml:"date1904,attr"`
		} `xml:"workbookPr"`
	}
	if err := unmarshalUTF8(data, &wb); err != nil {
		return fmt.Errorf("parse workbook: %w", err)
	}
	x.date04 = wb.Pr.Date1904 == "1" || strings.EqualFold(wb.Pr.Date1904, "true")
	var list openXMLWorkbook
	if err := unmarshalUTF8(data, &list); err != nil {
		return fmt.Errorf("parse workbook: %w", err)
	}
	for _, s := range list.Sheets {
		ref := xlsxSheetRef{name: s.Name}
		if target := resolveSheetXMLPath(x.zr, s.Name); target != "" {
			ref.file = findSheetPart(x.zr, target)
		}
		x.sheets = append(x.sheets, ref)
	}
	return nil
}

// unmarshalUTF8 parses XML that openXMLPart has converted to UTF-8 already.
func unmarshalUTF8(data []byte, v any) error {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	return d.Decode(v)
}

func (x *XLSXFile) loadStrings() error {
	data, err := x.readPart("xl/sharedStrings.xml")
	if err != nil {
		return err
	}
	p := xmlScan{data: data}
	for {
		t, ok := p.next()
		if !ok {
			break
		}
		if t.close || string(t.name) != "si" {
			continue
		}
		s := ""
		if !t.empty {
			if s, ok = p.richText("si"); !ok {
				break
			}
		}
		x.strings = append(x.strings, s)
	}
	if p.bad {
		return errors.New("shared strings are corrupt")
	}
	return nil
}

func (x *XLSXFile) loadStyles() error {
	var err error
	if x.styles, err = x.readPart("xl/styles.xml"); err != nil {
		return err
	}
	p := xmlScan{data: x.styles}
	in := false
	for {
		t, ok := p.next()
		if !ok {
			return nil
		}
		switch string(t.name) {
		case "cellXfs":
			in = !t.close && !t.empty
		case "xf":
			if in && !t.close {
				x.xfCount++
			}
		}
	}
}

func (x *XLSXFile) sheet(name string) (*xlsxSheet, error) {
	for _, s := range x.sheets {
		if !strings.EqualFold(s.name, name) {
			continue
		}
		if s.file == nil {
			return nil, fmt.Errorf("sheet %q is missing from the archive", name)
		}
		return &xlsxSheet{book: x, file: s.file}, nil
	}
	return nil, excelize.ErrSheetNotExist{SheetName: name}
}

// GetSheetDimension returns the range the sheet declares as used, e.g. "A1:K200", or "".
func (x *XLSXFile) GetSheetDimension(name string) (string, error) {
	s, err := x.sheet(name)
	if err != nil {
		return "", err
	}
	rc, err := openXMLPart(s.file)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	head, err := io.ReadAll(io.LimitReader(rc, xlsxHeadBytes))
	if err != nil {
		return "", err
	}
	p := xmlScan{data: head}
	for {
		t, ok := p.next()
		if !ok || string(t.name) == "sheetData" {
			return "", nil
		}
		if string(t.name) == "dimension" && !t.close {
			return string(xmlAttr(t.attrs, "ref")), nil
		}
	}
}

// MergeRefs returns the merged ranges of a sheet, e.g. "A1:B2".
func (x *XLSXFile) MergeRefs(name string) ([]string, error) {
	x.mu.Lock()
	refs, ok := x.merges[name]
	x.mu.Unlock()
	if ok {
		return refs, nil
	}
	s, err := x.sheet(name)
	if err != nil {
		return nil, err
	}
	if refs, err = streamMergeRefs(s.file); err != nil {
		return nil, err
	}
	x.mu.Lock()
	x.merges[name] = refs
	x.mu.Unlock()
	return refs, nil
}

// XLSXRows iterates over the rows of a sheet the way excelize.Rows does. It must be closed.
type XLSXRows struct {
	sheet   *xlsxSheet
	need    func(col int) bool
	batches chan [][]string
	stop    chan struct{}
	batch   [][]string
	cur     []string
	err     error
	failure error // set by the reading goroutine before batches is closed
	closed  bool
}

// Rows returns an iterator over the rows of a sheet, including empty ones between used rows.
func (x *XLSXFile) Rows(name string) (*XLSXRows, error) { return x.RowsOf(name, nil) }

// RowsOf is Rows that leaves the cells of all columns (0-based) except needed ones empty, which is
// faster: values of the others are not formatted.
func (x *XLSXFile) RowsOf(name string, need func(col int) bool) (*XLSXRows, error) {
	s, err := x.sheet(name)
	if err != nil {
		return nil, err
	}
	return &XLSXRows{sheet: s, need: need}, nil
}

// Next moves to the next row.
func (r *XLSXRows) Next() bool {
	if r.closed || r.err != nil {
		return false
	}
	if r.batches == nil {
		r.start()
	}
	if len(r.batch) == 0 {
		var ok bool
		if r.batch, ok = <-r.batches; !ok {
			r.err = r.failure
			return false
		}
	}
	r.cur, r.batch = r.batch[0], r.batch[1:]
	return true
}

// Columns returns the values of the current row. The caller may keep the slice.
func (r *XLSXRows) Columns() ([]string, error) { return r.cur, r.err }

// Error returns the error that ended the iteration, if any.
func (r *XLSXRows) Error() error { return r.err }

// Close stops reading and waits until the file is no longer in use.
func (r *XLSXRows) Close() error {
	if !r.closed {
		r.closed = true
		if r.batches != nil {
			close(r.stop)
			for range r.batches {
			}
		}
	}
	return r.err
}

func (r *XLSXRows) start() {
	r.batches = make(chan [][]string, 4)
	r.stop = make(chan struct{})
	go func() {
		defer close(r.batches)
		defer func() {
			if p := recover(); p != nil {
				r.failure = fmt.Errorf("failed to read worksheet: %v", p)
			}
		}()
		var batch [][]string
		send := func() bool {
			select {
			case r.batches <- batch:
				batch = nil
				return true
			case <-r.stop:
				return false
			}
		}
		for row := range r.sheet.RowsPrepared(r.need, nil) {
			if batch = append(batch, row); len(batch) >= xlsxRowBatch && !send() {
				return
			}
		}
		if len(batch) > 0 && !send() {
			return
		}
		r.failure = r.sheet.Err()
	}()
}

// xlsxSheet is one worksheet, read as a stream.
type xlsxSheet struct {
	book    *XLSXFile
	file    *zip.File
	workers int
	err     error
}

// Err returns the error of the latest iteration.
func (s *xlsxSheet) Err() error { return s.err }

// SetWorkers sets the number of decoding goroutines.
func (s *xlsxSheet) SetWorkers(n int) { s.workers = n }

type xlsxDecodedRow struct {
	num   int // 0 if not stated
	cells []string
}

// RowsPrepared iterates over the rows; see xlsbSheet.RowsPrepared.
func (s *xlsxSheet) RowsPrepared(need func(col int) bool, prepare func(rows [][]string)) func(yield func([]string) bool) {
	return func(yield func([]string) bool) {
		type block struct {
			rows []xlsxDecodedRow
			err  error
		}
		workers := s.workers
		if workers == 0 {
			workers = workload.Workers()
		}
		last := 0
		var rowErr error
		err := workload.Ordered(workers, s.chunks, func(chunk []byte) block {
			d := s.book.decoders.Get().(*xlsxDecoder)
			defer s.book.decoders.Put(d)
			var b block
			b.rows, b.err = d.decode(chunk, need)
			if prepare != nil && b.err == nil {
				rows := make([][]string, len(b.rows))
				for i, r := range b.rows {
					rows[i] = r.cells
				}
				prepare(rows)
			}
			return b
		}, func(b block) bool {
			for _, r := range b.rows {
				num := r.num
				if num <= last {
					num = last + 1 // no number, or one out of order
				}
				if num > excelize.TotalRows {
					rowErr = excelize.ErrMaxRows
					return false
				}
				for last++; last < num; last++ {
					if !yield(nil) {
						return false
					}
				}
				if !yield(r.cells) {
					return false
				}
			}
			rowErr = b.err
			return rowErr == nil
		})
		if s.err = rowErr; s.err == nil {
			s.err = err
		}
	}
}

// chunks splits the contents of <sheetData> into runs of complete rows.
func (s *xlsxSheet) chunks(emit func([]byte) bool) error {
	rc, err := openXMLPart(s.file)
	if err != nil {
		return err
	}
	defer rc.Close()

	scanner := xmlStartTagScanner{local: []byte("sheetData")}
	buf := make([]byte, 32<<10)
	for start := -1; start < 0; {
		n, err := rc.Read(buf)
		if start = scanner.feed(buf[:n]); start >= 0 {
			buf = append([]byte(nil), scanner.pending[start:]...)
		} else if err == io.EOF {
			return nil // a sheet without cells, such as a chart
		} else if err != nil {
			return err
		}
	}

	eof := false
	// fill reads until buf holds size bytes or the part ends.
	fill := func(size int) error {
		if len(buf) >= size || eof {
			return nil
		}
		old := len(buf)
		buf = append(buf, make([]byte, size-old)...)
		n, err := io.ReadFull(rc, buf[old:])
		buf = buf[:old+n]
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			eof, err = true, nil
		}
		return err
	}
	if err := fill(1024); err != nil {
		return err
	}
	p := xmlScan{data: buf}
	t, ok := p.next()
	if !ok {
		return errors.New("corrupt worksheet: malformed sheetData")
	}
	if t.empty {
		return nil
	}
	prefix := "</"
	if tag := buf[1:]; bytes.IndexByte(tag, ':') >= 0 && bytes.IndexByte(tag, ':') < bytes.Index(tag, []byte("sheetData")) {
		prefix += string(tag[:bytes.IndexByte(tag, ':')+1])
	}
	rowEnd, dataEnd := []byte(prefix+"row"), []byte(prefix+"sheetData")
	buf = buf[p.pos:]

	size := xlsxFirstChunkBytes
	for {
		if err := fill(size); err != nil {
			return err
		}
		view := maskXMLSections(buf)
		if i := bytes.Index(view, dataEnd); i >= 0 {
			if i > 0 && !emit(buf[:i]) {
				return nil
			}
			// Drain the part so that the archive checksum is verified.
			_, err := io.Copy(io.Discard, rc)
			return err
		}
		if eof {
			return fmt.Errorf("corrupt worksheet: %w", io.ErrUnexpectedEOF)
		}
		cut := bytes.LastIndex(view, rowEnd)
		if cut >= 0 {
			if gt := bytes.IndexByte(view[cut:], '>'); gt >= 0 {
				cut += gt + 1
			} else {
				cut = bytes.LastIndex(view[:cut], rowEnd)
				if cut >= 0 {
					cut += bytes.IndexByte(view[cut:], '>') + 1
				}
			}
		}
		if cut < 0 {
			if size *= 2; size > xlsxMaxRowBytes {
				return errors.New("corrupt worksheet: row is too long")
			}
			continue
		}
		size = xlsxChunkBytes
		rest := make([]byte, len(buf)-cut, max(size, len(buf)-cut))
		copy(rest, buf[cut:])
		if !emit(buf[:cut:cut]) {
			return nil
		}
		buf = rest
	}
}

// maskXMLSections returns b with comments and CDATA sections blanked, so that markup inside them
// is not found. b itself is returned when it has none.
func maskXMLSections(b []byte) []byte {
	if !bytes.Contains(b, xmlMarkupDeclStart) {
		return b
	}
	out := bytes.Clone(b)
	for i := 0; ; {
		k := bytes.Index(out[i:], xmlMarkupDeclStart)
		if k < 0 {
			return out
		}
		i += k
		end := xmlCommentEnd
		if bytes.HasPrefix(out[i:], xmlCDATAStart) {
			end = xmlCDATAEnd
		}
		stop := len(out)
		if k := bytes.Index(out[i:], end); k >= 0 {
			stop = i + k + len(end)
		}
		for ; i < stop; i++ {
			out[i] = ' '
		}
	}
}

// xmlScan is a minimal scanner of well-formed UTF-8 XML. Names are returned without prefixes.
type xmlScan struct {
	data []byte
	pos  int
	bad  bool
}

type xmlTag struct {
	text  []byte // raw text before the tag
	name  []byte
	attrs []byte
	close bool // </name>
	empty bool // <name/>
	cdata []byte
}

// next returns the next tag. Comments and processing instructions have an empty name, and so do
// CDATA sections, whose contents are in cdata.
func (p *xmlScan) next() (t xmlTag, ok bool) {
	d := p.data
	lt := bytes.IndexByte(d[p.pos:], '<')
	if lt < 0 {
		p.pos = len(d)
		return t, false
	}
	lt += p.pos
	t.text = d[p.pos:lt]
	i := lt + 1
	if i < len(d) && (d[i] == '!' || d[i] == '?') {
		open, end := 2, []byte(">")
		rest := d[lt:]
		switch {
		case bytes.HasPrefix(rest, xmlCDATAStart):
			open, end = len(xmlCDATAStart), xmlCDATAEnd
		case bytes.HasPrefix(rest, xmlCommentStart):
			open, end = len(xmlCommentStart), xmlCommentEnd
		case d[i] == '?':
			end = []byte("?>")
		}
		k := bytes.Index(rest[open:], end)
		if k < 0 {
			return p.fail()
		}
		if open == len(xmlCDATAStart) {
			t.cdata = rest[open : open+k]
		}
		p.pos = lt + open + k + len(end)
		return t, true
	}
	if i < len(d) && d[i] == '/' {
		t.close = true
		i++
	}
	nameStart := i
	for i < len(d) && !isXMLNameTerminator(d[i]) {
		if d[i] == ':' {
			nameStart = i + 1
		}
		i++
	}
	t.name = d[nameStart:i]
	attrStart := i
	for quote := byte(0); ; i++ {
		if i >= len(d) {
			return p.fail()
		}
		c := d[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
		} else if c == '"' || c == '\'' {
			quote = c
		} else if c == '>' {
			break
		}
	}
	t.attrs = d[attrStart:i]
	if n := len(t.attrs); n > 0 && t.attrs[n-1] == '/' {
		t.empty, t.attrs = true, t.attrs[:n-1]
	}
	p.pos = i + 1
	return t, true
}

func (p *xmlScan) fail() (xmlTag, bool) {
	p.bad, p.pos = true, len(p.data)
	return xmlTag{}, false
}

// chars reads the text up to the closing tag of an element that has just been opened. It returns
// a slice of the input when nothing has to be decoded.
func (p *xmlScan) chars(name string) (text []byte, ok bool) {
	var out []byte
	for {
		t, ok := p.next()
		if !ok {
			p.bad = true
			return nil, false
		}
		part := decodeXMLText(t.text)
		done := t.close && string(t.name) == name
		if done && out == nil {
			return part, true
		}
		out = append(append(out, part...), t.cdata...)
		if done {
			return out, true
		}
	}
}

// richText reads a string item: its <t> and <r><t> elements, without phonetic hints.
func (p *xmlScan) richText(name string) (string, bool) {
	var s string
	phonetic := false
	for {
		t, ok := p.next()
		if !ok {
			p.bad = true
			return "", false
		}
		switch string(t.name) {
		case name:
			if t.close {
				return unescapeXLSXText(s), true
			}
		case "rPh":
			phonetic = !t.close && !t.empty
		case "t":
			if t.close || t.empty || phonetic {
				continue
			}
			part, ok := p.chars("t")
			if !ok {
				return "", false
			}
			s += string(part)
		}
	}
}

// xmlAttr returns the raw value of an attribute, matched by its local name.
func xmlAttr(attrs []byte, name string) []byte {
	for i := 0; i < len(attrs); {
		for i < len(attrs) && isXMLSpace(attrs[i]) {
			i++
		}
		start := i
		for i < len(attrs) && attrs[i] != '=' && !isXMLSpace(attrs[i]) {
			if attrs[i] == ':' {
				start = i + 1
			}
			i++
		}
		key := attrs[start:i]
		for i < len(attrs) && attrs[i] != '"' && attrs[i] != '\'' {
			i++
		}
		if i >= len(attrs) {
			return nil
		}
		quote := attrs[i]
		i++
		n := bytes.IndexByte(attrs[i:], quote)
		if n < 0 {
			return nil
		}
		if string(key) == name {
			return attrs[i : i+n]
		}
		i += n + 1
	}
	return nil
}

// decodeXMLText resolves entities and normalizes line ends.
func decodeXMLText(b []byte) []byte {
	if bytes.IndexByte(b, '&') < 0 && bytes.IndexByte(b, '\r') < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '\r':
			out = append(out, '\n')
			if i+1 < len(b) && b[i+1] == '\n' {
				i++
			}
			continue
		case '&':
			if n := bytes.IndexByte(b[i:], ';'); n > 1 && n <= 12 {
				if r, ok := xmlEntity(string(b[i+1 : i+n])); ok {
					out = utf8.AppendRune(out, r)
					i += n
					continue
				}
			}
		}
		out = append(out, b[i])
	}
	return out
}

func xmlEntity(s string) (rune, bool) {
	switch s {
	case "amp":
		return '&', true
	case "lt":
		return '<', true
	case "gt":
		return '>', true
	case "quot":
		return '"', true
	case "apos":
		return '\'', true
	}
	num, ok := strings.CutPrefix(s, "#")
	if !ok {
		return 0, false
	}
	base := 10
	if h, ok := strings.CutPrefix(num, "x"); ok {
		num, base = h, 16
	}
	n, err := strconv.ParseUint(num, base, 32)
	if err != nil || n > utf8.MaxRune {
		return 0, false
	}
	return rune(n), true
}

// unescapeXLSXText decodes _xHHHH_ sequences like excelize does.
func unescapeXLSXText(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	return reXLSXEscape.ReplaceAllStringFunc(s, func(m string) string {
		v, _ := strconv.Unquote(`"\u` + m[2:6] + `"`)
		return v
	})
}

type xlsxValueKey struct {
	style int
	text  bool
	value string
}

// xlsxDecoder turns worksheet XML into rows of display strings. Not safe for concurrent use.
type xlsxDecoder struct {
	book   *XLSXFile
	cache  map[xlsxValueKey]string
	plain  map[int]bool // styles that leave text as it is
	format *excelize.File
	fmtErr error
}

const xlsxFormatSheet = "F"

func (d *xlsxDecoder) decode(chunk []byte, need func(int) bool) ([]xlsxDecodedRow, error) {
	var rows []xlsxDecodedRow
	var row *xlsxDecodedRow
	col, width := 0, 0
	p := xmlScan{data: chunk}
	for {
		t, ok := p.next()
		if !ok {
			break
		}
		switch string(t.name) {
		case "row":
			if t.close {
				continue
			}
			num := 0
			if v := xmlAttr(t.attrs, "r"); len(v) > 0 {
				num, _ = strconv.Atoi(string(v))
			}
			if row != nil {
				width = len(row.cells)
			}
			rows = append(rows, xlsxDecodedRow{num: num})
			row = &rows[len(rows)-1]
			if !t.empty && width > 0 {
				row.cells = make([]string, 0, width)
			}
			col = 0
		case "c":
			if t.close {
				continue
			}
			if row == nil {
				return rows, errors.New("corrupt worksheet: cell outside of a row")
			}
			col++
			ref, style, kind := xlsxCellAttrs(t.attrs)
			if len(ref) > 0 {
				n, err := xlsxRefColumn(ref)
				if err != nil {
					return rows, err
				}
				col = n
			}
			if t.empty {
				continue
			}
			val, formula, ok := d.cell(&p, kind, style, need == nil || need(col-1))
			if !ok {
				break
			}
			if val == "" && !formula {
				continue
			}
			for len(row.cells) < col-1 {
				row.cells = append(row.cells, "")
			}
			row.cells = append(row.cells, val)
		}
	}
	if p.bad {
		return rows, errors.New("corrupt worksheet: malformed XML")
	}
	return rows, d.fmtErr
}

func xlsxCellAttrs(attrs []byte) (ref []byte, style int, kind string) {
	ref = xmlAttr(attrs, "r")
	if s := xmlAttr(attrs, "s"); len(s) > 0 {
		style, _ = strconv.Atoi(string(s))
	}
	switch k := xmlAttr(attrs, "t"); string(k) {
	case "":
	case "s":
		kind = "s"
	case "n":
		kind = "n"
	case "str":
		kind = "str"
	case "inlineStr":
		kind = "inlineStr"
	default:
		kind = string(k)
	}
	return ref, style, kind
}

// xlsxRefColumn returns the 1-based column of a cell reference.
func xlsxRefColumn(ref []byte) (col int, err error) {
	letters := 0
	for _, c := range ref {
		c |= 0x20
		if c < 'a' || c > 'z' {
			break
		}
		if col = col*26 + int(c-'a') + 1; col > excelize.MaxColumns {
			break
		}
		letters++
	}
	if letters == 0 || letters == len(ref) || col > excelize.MaxColumns {
		return 0, fmt.Errorf("corrupt worksheet: invalid cell reference %q", ref)
	}
	return col, nil
}

// cell reads up to the closing tag of a cell.
func (d *xlsxDecoder) cell(p *xmlScan, kind string, style int, need bool) (val string, formula, ok bool) {
	var raw []byte
	var inline string
	hasInline := false
	for {
		t, ok := p.next()
		if !ok {
			p.bad = true
			return "", false, false
		}
		if t.close {
			if string(t.name) == "c" {
				break
			}
			continue
		}
		switch string(t.name) {
		case "f":
			formula = true
		case "v":
			if t.empty {
				continue
			}
			if raw, ok = p.chars("v"); !ok {
				return "", false, false
			}
		case "is":
			if t.empty {
				continue
			}
			if inline, ok = p.richText("is"); !ok {
				return "", false, false
			}
			hasInline = true
		}
	}
	if !need {
		return "", false, true
	}
	switch kind {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if len(raw) == 0 || err != nil || i < 0 || i >= len(d.book.strings) {
			return "", formula, true
		}
		return d.text(d.book.strings[i], style), formula, true
	case "inlineStr":
		if hasInline {
			return d.text(inline, style), formula, true
		}
		return d.text(string(raw), style), formula, true
	case "str":
		return string(raw), formula, true
	case "b":
		switch string(raw) {
		case "1":
			return "TRUE", formula, true
		case "0":
			return "FALSE", formula, true
		}
		return string(raw), formula, true
	case "d":
		return d.date(string(raw), style), formula, true
	}
	return d.number(raw, style), formula, true
}

func (d *xlsxDecoder) style(s int) int {
	if s < 0 || s >= d.book.xfCount {
		return 0
	}
	return s
}

// text applies a cell style to a text value.
func (d *xlsxDecoder) text(s string, style int) string {
	if style = d.style(style); style == 0 {
		return s
	}
	plain, known := d.plain[style]
	if !known {
		const probe = "probe"
		plain = d.formatted(style, true, probe) == probe
		if d.plain == nil {
			d.plain = make(map[int]bool)
		}
		d.plain[style] = plain
	}
	if plain {
		return s
	}
	return d.cached(xlsxValueKey{style, true, s})
}

// number applies a cell style to the raw value of a numeric cell.
func (d *xlsxDecoder) number(raw []byte, style int) string {
	if len(raw) == 0 {
		return ""
	}
	style = d.style(style)
	if style == 0 && isPlainInteger(raw) {
		return string(raw)
	}
	if v, ok := d.cache[xlsxValueKey{style, false, string(raw)}]; ok {
		return v
	}
	return d.cached(xlsxValueKey{style, false, string(raw)})
}

func isPlainInteger(b []byte) bool {
	if len(b) > 15 || (b[0] == '0' && len(b) > 1) {
		return false
	}
	for _, c := range b {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// date handles cells that hold an ISO 8601 date, in the layouts excelize accepts.
func (d *xlsxDecoder) date(v string, style int) string {
	layout := "20060102T150405.999"
	if strings.HasSuffix(v, "Z") {
		layout = "20060102T150405Z"
		if strings.Contains(v, "-") {
			layout = "2006-01-02T15:04:05Z"
		}
	} else if strings.Contains(v, "-") {
		layout = "2006-01-02 15:04:05Z"
	}
	if t, err := time.Parse(layout, strings.ReplaceAll(v, ",", ".")); err == nil {
		epoch := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
		if d.book.date04 {
			epoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		days := t.Sub(epoch).Hours() / 24
		v = strconv.FormatFloat(days, 'G', 15, 64)
	}
	return d.number([]byte(v), style)
}

func (d *xlsxDecoder) cached(key xlsxValueKey) string {
	if v, ok := d.cache[key]; ok {
		return v
	}
	v := d.formatted(key.style, key.text, key.value)
	if len(d.cache) < xlsxFormatCacheSize {
		key.value = strings.Clone(key.value)
		d.cache[key] = v
	}
	return v
}

// formatted has excelize render a value: in a scratch workbook with the same styles, row N of
// column A carries style N-1.
func (d *xlsxDecoder) formatted(style int, text bool, value string) string {
	if d.format == nil {
		if d.fmtErr != nil {
			return value
		}
		if d.format, d.fmtErr = d.book.formatter(); d.fmtErr != nil {
			return value
		}
	}
	cell := "A" + strconv.Itoa(style+1)
	var err error
	if escaped := escapeXLSXText(value); text && escaped != value {
		// excelize unescapes text when it reads the cell back. SetCellStr would keep the escaped
		// text as a shared string under its re-escaped key, so a later value equal to that key would
		// read back this one, and it cuts text at the cell limit; an inline string has neither
		// problem. The escaped text holds "_", so SetCellDefault never takes it for a number.
		err = d.format.SetCellDefault(xlsxFormatSheet, cell, escaped)
	} else if text {
		err = d.format.SetCellStr(xlsxFormatSheet, cell, value)
	} else {
		err = d.format.SetCellDefault(xlsxFormatSheet, cell, value)
	}
	if err == nil {
		var out string
		if out, err = d.format.GetCellValue(xlsxFormatSheet, cell); err == nil {
			return out
		}
	}
	return value
}

// formatter builds the scratch workbook of xlsxDecoder.formatted.
func (x *XLSXFile) formatter() (*excelize.File, error) {
	const ns = "http://schemas.openxmlformats.org/"
	const rel = ns + "officeDocument/2006/relationships"
	date := "0"
	if x.date04 {
		date = "1"
	}
	var sheet strings.Builder
	sheet.WriteString(xml.Header + `<worksheet xmlns="` + ns + `spreadsheetml/2006/main"><sheetData>`)
	for i := range max(x.xfCount, 1) {
		fmt.Fprintf(&sheet, `<row r="%d"><c r="A%d" s="%d"/></row>`, i+1, i+1, i)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	override := func(part, kind string) string {
		return `<Override PartName="/xl/` + part + `" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.` + kind + `+xml"/>`
	}
	parts := [][2]string{
		{"[Content_Types].xml", xml.Header + `<Types xmlns="` + ns + `package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			override("workbook.xml", "sheet.main") + override("worksheets/sheet1.xml", "worksheet") + override("styles.xml", "styles") + `</Types>`},
		{"_rels/.rels", xml.Header + `<Relationships xmlns="` + ns + `package/2006/relationships"><Relationship Id="rId1" Type="` + rel + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", xml.Header + `<workbook xmlns="` + ns + `spreadsheetml/2006/main" xmlns:r="` + rel + `"><workbookPr date1904="` + date + `"/><sheets><sheet name="` + xlsxFormatSheet + `" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", xml.Header + `<Relationships xmlns="` + ns + `package/2006/relationships"><Relationship Id="rId1" Type="` + rel + `/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="` + rel + `/styles" Target="styles.xml"/></Relationships>`},
		{"xl/worksheets/sheet1.xml", sheet.String()},
	}
	if len(x.styles) > 0 {
		styles := x.styles
		if m := reXMLEncoding.FindSubmatchIndex(styles); m != nil {
			// Already converted: the declaration must not say otherwise.
			styles = append(append(bytes.Clone(styles[:m[2]]), "UTF-8"...), styles[m[3]:]...)
		}
		parts = append(parts, [2]string{"xl/styles.xml", string(styles)})
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range parts {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: p[0], Method: zip.Store})
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, p[1]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	// Everything stays in memory: no temporary files, so nothing has to be closed.
	f, err := excelize.OpenReader(&buf, excelize.Options{UnzipXMLSizeLimit: maxArchiveEntryBytes * 2})
	if err != nil {
		return nil, fmt.Errorf("failed to load cell styles: %w", err)
	}
	return f, nil
}
