package formats

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/workload"
)

const (
	// A block of rows to render and compress ends at xlsxBatchCells cells or xlsxBatchBytes of
	// text, whichever comes first. A single longer row still forms one block.
	xlsxBatchCells = 16384
	xlsxBatchBytes = 4 << 20
	// xlsxDeflateLevel matches the level of archive/zip.
	xlsxDeflateLevel   = 5
	xlsxMaxCellChars   = 32767
	zipLocalHeaderSize = 30
	zipVersion20       = 20
	zipVersion45       = 45
)

// xlsxZip writes an .xlsx package straight to its destination. excelize itself builds the whole
// archive in memory first, which for a large report takes gigabytes. It also writes worksheets
// that are too large for excelize's stream writer to handle quickly (see writeSheet).
type xlsxZip struct {
	dst     io.Writer
	out     *countingWriter
	zw      *zip.Writer
	base    int64
	entries []*xlsxZipEntry
	// written holds the worksheets from writeSheet; true once they replaced one of excelize.
	written map[string]bool
}

type xlsxZipEntry struct {
	w      io.Writer
	offset int64 // of the local header
	size   uint64
}

func (e *xlsxZipEntry) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	e.size += uint64(n)
	return n, err
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func newXLSXZip(w io.Writer) *xlsxZip {
	z := &xlsxZip{dst: w, out: &countingWriter{w: w}, written: make(map[string]bool)}
	if s, ok := w.(io.Seeker); ok {
		if pos, err := s.Seek(0, io.SeekCurrent); err == nil {
			z.base = pos
		}
	}
	z.zw = zip.NewWriter(z.out)
	return z
}

// writeExcelFile saves f to w without buffering the archive in memory.
func writeExcelFile(f *excelize.File, w io.Writer) error {
	return newXLSXZip(w).finish(f)
}

// finish writes the remaining parts of f and closes the archive. Worksheets already written by
// writeSheet replace the (empty) ones of f.
func (z *xlsxZip) finish(f *excelize.File) error {
	f.SetZipWriter(func(io.Writer) excelize.ZipWriter { return z })
	if err := f.Write(io.Discard); err != nil {
		return err
	}
	for name, replaced := range z.written {
		if !replaced {
			return fmt.Errorf("worksheet %q does not belong to the workbook", name)
		}
	}
	return nil
}

// Create implements excelize.ZipWriter.
func (z *xlsxZip) Create(name string) (io.Writer, error) {
	if _, ok := z.written[name]; ok {
		z.written[name] = true
		return io.Discard, nil
	}
	w, err := z.zw.Create(name)
	if err != nil {
		return nil, err
	}
	e, err := z.track(name)
	if err != nil {
		return nil, err
	}
	e.w = w
	return e, nil
}

// track registers the entry whose local header has just been written.
func (z *xlsxZip) track(name string) (*xlsxZipEntry, error) {
	if err := z.zw.Flush(); err != nil {
		return nil, err
	}
	e := &xlsxZipEntry{offset: z.base + z.out.n - zipLocalHeaderSize - int64(len(name))}
	z.entries = append(z.entries, e)
	return e, nil
}

// AddFS implements excelize.ZipWriter.
func (z *xlsxZip) AddFS(fsys fs.FS) error { return z.zw.AddFS(fsys) }

// Close implements excelize.ZipWriter.
func (z *xlsxZip) Close() error {
	if err := z.zw.Close(); err != nil {
		return err
	}
	// Excel rejects a part above 4 GiB unless its local header asks for ZIP64, while archive/zip
	// cannot know the size when it writes that header (see writeZip64LFH in excelize).
	for _, e := range z.entries {
		if e.size <= math.MaxUint32 {
			continue
		}
		at, ok := z.dst.(io.WriterAt)
		if !ok {
			return errors.New("worksheet is larger than 4 GiB and the output is not seekable")
		}
		if _, err := at.WriteAt(binary.LittleEndian.AppendUint16(nil, zipVersion45), e.offset+4); err != nil {
			return err
		}
	}
	return nil
}

// errStopSheetWrite unwinds the row feed after writing has failed.
var errStopSheetWrite = errors.New("sheet writing stopped")

type xlsxRow struct {
	num   int
	cells []string
}

// xlsxBlock is a piece of worksheet XML: literal text, then rows.
type xlsxBlock struct {
	literal string
	rows    []xlsxRow
	last    bool
}

type xlsxPacked struct {
	xml  []byte
	comp []byte
	err  error
}

var xlsxDeflaters = sync.Pool{New: func() any {
	w, _ := flate.NewWriter(io.Discard, xlsxDeflateLevel)
	return w
}}

// writeSheet writes the worksheet part `name`. feed calls add for each row in ascending order;
// cells are text values and empty ones are left blank. merges are ranges of merged cells. Rendering and compression run in
// parallel: independently compressed blocks, concatenated, form one valid deflate stream.
func (z *xlsxZip) writeSheet(name string, workers int, merges []string, feed func(add func(num int, cells []string) error) error) error {
	// CreateRaw, unlike Create, leaves both versions at 0, and Excel then offers to repair the
	// workbook. Create states 2.0 (deflate); Close raises it to 4.5 for a part above 4 GiB.
	fh := &zip.FileHeader{Name: name, Method: zip.Deflate, Flags: 0x8,
		CreatorVersion: zipVersion20, ReaderVersion: zipVersion20}
	w, err := z.zw.CreateRaw(fh)
	if err != nil {
		return err
	}
	entry, err := z.track(name)
	if err != nil {
		return err
	}
	z.written[name] = false

	var writeErr error
	sum := crc32.NewIEEE()
	err = workload.Ordered(workers, func(emit func(xlsxBlock) bool) error {
		block := xlsxBlock{literal: xml.Header + `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`}
		cells, size := 0, 0
		err := feed(func(num int, row []string) error {
			block.rows = append(block.rows, xlsxRow{num, row})
			for _, v := range row {
				size += len(v)
			}
			if cells += len(row) + 1; cells < xlsxBatchCells && size < xlsxBatchBytes {
				return nil
			}
			if !emit(block) {
				return errStopSheetWrite
			}
			block, cells, size = xlsxBlock{}, 0, 0
			return nil
		})
		if err != nil {
			return err
		}
		if emit(block) {
			emit(xlsxBlock{literal: `</sheetData>` + mergeCellsXML(merges) + `</worksheet>`, last: true})
		}
		return nil
	}, packXLSXBlock, func(p xlsxPacked) bool {
		if writeErr = p.err; writeErr != nil {
			return false
		}
		_, _ = sum.Write(p.xml)
		entry.size += uint64(len(p.xml))
		fh.CompressedSize64 += uint64(len(p.comp))
		_, writeErr = w.Write(p.comp)
		return writeErr == nil
	})
	if writeErr != nil {
		return fmt.Errorf("failed to write worksheet: %w", writeErr)
	}
	if err != nil {
		return err
	}

	// The archive writer takes these from fh when it finishes the entry.
	fh.CRC32 = sum.Sum32()
	fh.UncompressedSize64 = entry.size
	fh.CompressedSize = uint32(min(fh.CompressedSize64, math.MaxUint32))
	fh.UncompressedSize = uint32(min(fh.UncompressedSize64, math.MaxUint32))
	if max(fh.CompressedSize64, fh.UncompressedSize64) > math.MaxUint32 {
		fh.ReaderVersion = zipVersion45
	}
	return nil
}

// mergeCellsXML renders the merged ranges, leaving out invalid ones.
func mergeCellsXML(refs []string) string {
	var b strings.Builder
	n := 0
	for _, ref := range refs {
		from, to, ok := strings.Cut(ref, ":")
		if !ok {
			continue
		}
		c1, r1, err1 := excelize.CellNameToCoordinates(from)
		c2, r2, err2 := excelize.CellNameToCoordinates(to)
		if err1 != nil || err2 != nil || (c1 == c2 && r1 == r2) {
			continue
		}
		from, err1 = excelize.CoordinatesToCellName(min(c1, c2), min(r1, r2))
		to, err2 = excelize.CoordinatesToCellName(max(c1, c2), max(r1, r2))
		if err1 == nil && err2 == nil {
			fmt.Fprintf(&b, `<mergeCell ref="%s:%s"/>`, from, to)
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(`<mergeCells count="%d">%s</mergeCells>`, n, b.String())
}

func packXLSXBlock(b xlsxBlock) xlsxPacked {
	buf := make([]byte, 0, len(b.literal)+len(b.rows)*1024)
	buf = append(buf, b.literal...)
	for _, r := range b.rows {
		buf = appendXLSXRow(buf, r)
	}
	var comp bytes.Buffer
	comp.Grow(len(buf)/8 + 64)
	fw := xlsxDeflaters.Get().(*flate.Writer)
	defer xlsxDeflaters.Put(fw)
	fw.Reset(&comp)
	_, err := fw.Write(buf)
	if err == nil {
		if b.last {
			err = fw.Close()
		} else {
			err = fw.Flush()
		}
	}
	return xlsxPacked{xml: buf, comp: comp.Bytes(), err: err}
}

func appendXLSXRow(buf []byte, r xlsxRow) []byte {
	buf = append(buf, `<row r="`...)
	buf = strconv.AppendInt(buf, int64(r.num), 10)
	buf = append(buf, `">`...)
	for i, v := range r.cells {
		if v == "" {
			continue
		}
		buf = append(buf, `<c r="`...)
		buf = appendXLSXColumn(buf, i)
		buf = strconv.AppendInt(buf, int64(r.num), 10)
		buf = append(buf, `" t="inlineStr"><is><t`...)
		if isXMLSpace(v[0]) || isXMLSpace(v[len(v)-1]) {
			buf = append(buf, ` xml:space="preserve"`...)
		}
		buf = append(buf, '>')
		buf = appendXLSXText(buf, v)
		buf = append(buf, `</t></is></c>`...)
	}
	return append(buf, `</row>`...)
}

func isXMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// appendXLSXColumn appends the letters of the 0-based column.
func appendXLSXColumn(buf []byte, col int) []byte {
	if col >= 26 {
		buf = appendXLSXColumn(buf, col/26-1)
	}
	return append(buf, byte('A'+col%26))
}

// reXLSXEscape matches text that a spreadsheet would read as an escaped character.
var reXLSXEscape = regexp.MustCompile(`_x[0-9A-Fa-f]{4}_`)

// escapeXLSXText prefixes every _xHHHH_ sequence with _x005F, the escaped underscore, so that a
// spreadsheet reads the text as it is. Sequences may share an underscore ("_x0041_x0042_" holds
// "_x0041_" and "_x0042_"), so every position is checked, not only non-overlapping matches.
func escapeXLSXText(v string) string {
	var b strings.Builder
	last := 0
	for i := strings.Index(v, "_x"); i >= 0 && i < len(v); i++ {
		if !isXLSXEscapeAt(v, i) {
			continue
		}
		b.WriteString(v[last:i])
		b.WriteString("_x005F")
		last = i
	}
	if last == 0 && b.Len() == 0 {
		return v
	}
	b.WriteString(v[last:])
	return b.String()
}

// isXLSXEscapeAt reports whether v[i:] starts with _xHHHH_.
func isXLSXEscapeAt(v string, i int) bool {
	if len(v)-i < 7 || v[i] != '_' || v[i+1] != 'x' || v[i+6] != '_' {
		return false
	}
	for _, c := range []byte(v[i+2 : i+6]) {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

func appendXLSXText(buf []byte, v string) []byte {
	if len(v) > xlsxMaxCellChars {
		v = truncateUTF16(v, xlsxMaxCellChars)
	}
	plain, underscore := true, false
	for i := 0; i < len(v); i++ {
		switch c := v[i]; {
		case c == '_':
			underscore = true
		case c < 0x20 || c == '<' || c == '>' || c == '&' || c == '"' || c == '\'' || c >= 0xE0:
			// Three-byte sequences include characters that XML does not allow.
			plain = false
		}
	}
	if underscore {
		v = escapeXLSXText(v)
	}
	if plain && utf8.ValidString(v) {
		return append(buf, v...)
	}
	out := bytes.NewBuffer(buf)
	_ = xml.EscapeText(out, []byte(v))
	return out.Bytes()
}

// truncateUTF16 cuts v to at most n UTF-16 code units, the unit of Excel's cell limit.
func truncateUTF16(v string, n int) string {
	units := 0
	for i, r := range v {
		if units += max(utf16.RuneLen(r), 1); units > n {
			return v[:i]
		}
	}
	return v
}

// sheetPath returns the package part of a sheet created in f.
func sheetPath(f *excelize.File, sheetName string) string {
	for id, name := range f.GetSheetMap() {
		if name == sheetName {
			return fmt.Sprintf("xl/worksheets/sheet%d.xml", id)
		}
	}
	return ""
}
