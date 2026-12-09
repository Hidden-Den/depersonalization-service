package formats

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"dep_service/pkg/anonymizer"
)

// ODSSheetInfo is a type alias of SheetInfo for backward compatibility.
type ODSSheetInfo = SheetInfo

// ODSHandler implements processing and inspection for OpenDocument Spreadsheet (.ods) files.
type ODSHandler struct {
	Anon *anonymizer.Anonymizer
}

// NewODSHandler creates a new ODSHandler with the given Anonymizer.
func NewODSHandler(anon *anonymizer.Anonymizer) *ODSHandler {
	return &ODSHandler{Anon: anon}
}

// SupportedExtensions returns file extensions supported by this handler.
func (h *ODSHandler) SupportedExtensions() []string {
	return []string{".ods", ".xods"}
}

// --- Internal Helper Types & Functions ---

type textReplacement struct {
	start   int
	end     int
	newText []byte
}

type odsTextP struct {
	startOffset int
	endOffset   int
	text        string
}

type odsCell struct {
	colIdx      int
	startOffset int
	endOffset   int
	tagBytes    []byte
	paragraphs  []odsTextP
	fullText    string
	// repeat is table:number-columns-repeated (1 when absent).
	repeat int
	// attrString, attrDate and attrValue hold the office:string-value,
	// office:date-value and office:value attributes, unescaped.
	attrString string
	attrDate   string
	attrValue  string
}

type odsRow struct {
	rowIdx int
	cells  []odsCell
}

type odsSheet struct {
	name string
	rows []odsRow
}

type odsDoc struct {
	sheets []odsSheet
}

// parseODSDoc builds the whole document in memory. Only tests use it; the
// handlers stream content.xml with scanODSContent instead.
func parseODSDoc(xmlData []byte) (*odsDoc, error) {
	doc := &odsDoc{}
	err := scanODSContent(bytes.NewReader(xmlData), xmlData, odsScanVisitor{
		onSheet: func(_ int, name string) error {
			doc.sheets = append(doc.sheets, odsSheet{name: name})
			return nil
		},
		onRow: func(_ int, _ string, _ int, row *odsRow) error {
			last := &doc.sheets[len(doc.sheets)-1]
			last.rows = append(last.rows, *row)
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func rowToStrings(row odsRow) []string {
	if len(row.cells) == 0 {
		return nil
	}
	maxCol := 0
	for _, c := range row.cells {
		if c.colIdx > maxCol {
			maxCol = c.colIdx
		}
	}
	res := make([]string, maxCol+1)
	for _, c := range row.cells {
		if c.colIdx < len(res) {
			res[c.colIdx] = c.fullText
		}
	}
	return res
}

func readZipEntry(zr *zip.Reader, name string) ([]byte, error) {
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("failed to open %s: %w", name, err)
			}
			defer rc.Close()
			return readLimited(rc, maxArchiveEntryBytes, name)
		}
	}
	return nil, fmt.Errorf("%s not found in ods archive", name)
}

// repackODSZip writes the ODS package: mimetype, content.xml from
// writeContent, then the other entries with their hidden data cleared. styles,
// when set, rewrites styles.xml.
func repackODSZip(zr *zip.Reader, w io.Writer, writeContent func(io.Writer) error, styles func([]byte) ([]byte, error)) error {
	zw := zip.NewWriter(w)

	// 1. Write mimetype first uncompressed (zip.Store)
	var mimeContent []byte
	var mimeHeader *zip.FileHeader
	for _, f := range zr.File {
		if f.Name == "mimetype" {
			rc, err := f.Open()
			if err == nil {
				if mc, readErr := readLimited(rc, maxMimetypeEntryBytes, "mimetype"); readErr == nil {
					mimeContent = mc
				}
				rc.Close()
			}
			mimeHeader = &f.FileHeader
			break
		}
	}
	if len(mimeContent) == 0 {
		mimeContent = []byte("application/vnd.oasis.opendocument.spreadsheet")
	}

	h := &zip.FileHeader{
		Name:   "mimetype",
		Method: zip.Store,
	}
	if mimeHeader != nil && mimeHeader.Comment != "" {
		h.Comment = mimeHeader.Comment
	}
	mw, err := zw.CreateHeader(h)
	if err != nil {
		return fmt.Errorf("failed to create mimetype in zip: %w", err)
	}
	if _, err := mw.Write(mimeContent); err != nil {
		return fmt.Errorf("failed to write mimetype: %w", err)
	}

	// 2. Write content.xml, compressed in parallel: it is by far the largest part.
	cw, err := createParallelDeflate(zw, "content.xml")
	if err != nil {
		return fmt.Errorf("failed to create content.xml in zip: %w", err)
	}
	if err := writeContent(cw); err != nil {
		return cw.abort(fmt.Errorf("failed to write content.xml: %w", err))
	}
	if err := cw.Close(); err != nil {
		return fmt.Errorf("failed to compress content.xml: %w", err)
	}

	// 3. Write all other entries intact, except the hidden data of the package.
	if err := copyODFPackageEntries(zr, zw, styles, "mimetype", "content.xml"); err != nil {
		return err
	}

	return zw.Close()
}

func applyReplacements(src []byte, reps []textReplacement) []byte {
	if len(reps) == 0 {
		return src
	}

	// Sort by start offset ascending
	sort.Slice(reps, func(i, j int) bool {
		return reps[i].start < reps[j].start
	})

	var out bytes.Buffer
	out.Grow(len(src))

	lastOffset := 0
	for _, r := range reps {
		if r.start < lastOffset {
			continue
		}
		if r.start > len(src) || r.end > len(src) || r.start > r.end {
			continue
		}
		out.Write(src[lastOffset:r.start])
		if len(r.newText) > 0 {
			out.Write(r.newText)
		}
		lastOffset = r.end
	}
	if lastOffset < len(src) {
		out.Write(src[lastOffset:])
	}

	return out.Bytes()
}

func extractColumnsRepeated(tagBytes []byte) int {
	s := string(tagBytes)
	idx := strings.Index(s, "number-columns-repeated=")
	if idx == -1 {
		return 1
	}
	rest := s[idx+len("number-columns-repeated="):]
	if len(rest) == 0 {
		return 1
	}
	quote := rest[0]
	if quote != '"' && quote != '\'' {
		return 1
	}
	rest = rest[1:]
	endIdx := strings.IndexByte(rest, quote)
	if endIdx == -1 {
		return 1
	}
	if n, err := strconv.Atoi(rest[:endIdx]); err == nil && n > 1 {
		return n
	}
	return 1
}

func extractAttrValue(tagBytes []byte, attrName string) string {
	s := string(tagBytes)
	idx := strings.Index(s, attrName+"=")
	if idx == -1 {
		return ""
	}
	rest := s[idx+len(attrName+"="):]
	if len(rest) == 0 {
		return ""
	}
	quote := rest[0]
	if quote != '"' && quote != '\'' {
		return ""
	}
	rest = rest[1:]
	endIdx := strings.IndexByte(rest, quote)
	if endIdx == -1 {
		return ""
	}
	return rest[:endIdx]
}

func xmlEscapeAttr(s string) string {
	var buf bytes.Buffer
	for _, r := range s {
		switch r {
		case '&':
			buf.WriteString("&amp;")
		case '"':
			buf.WriteString("&quot;")
		case '\'':
			buf.WriteString("&apos;")
		case '<':
			buf.WriteString("&lt;")
		case '>':
			buf.WriteString("&gt;")
		default:
			buf.WriteRune(r)
		}
	}
	return buf.String()
}

func updateAttrInTag(tag []byte, attrName, oldVal, newVal string) []byte {
	escapedOld := xmlEscapeAttr(oldVal)
	escapedNew := xmlEscapeAttr(newVal)

	// Try double quotes: attr="escapedOld" -> attr="escapedNew"
	needleDbl := fmt.Sprintf("%s=\"%s\"", attrName, escapedOld)
	replacementDbl := fmt.Sprintf("%s=\"%s\"", attrName, escapedNew)
	res := bytes.Replace(tag, []byte(needleDbl), []byte(replacementDbl), 1)
	if !bytes.Equal(res, tag) {
		return res
	}

	// Try unescaped old in double quotes
	needleDblRaw := fmt.Sprintf("%s=\"%s\"", attrName, oldVal)
	res = bytes.Replace(tag, []byte(needleDblRaw), []byte(replacementDbl), 1)
	if !bytes.Equal(res, tag) {
		return res
	}

	// Try single quotes: attr='escapedOld' -> attr="escapedNew"
	needleSgl := fmt.Sprintf("%s='%s'", attrName, escapedOld)
	res = bytes.Replace(tag, []byte(needleSgl), []byte(replacementDbl), 1)
	if !bytes.Equal(res, tag) {
		return res
	}

	// Try unescaped old in single quotes
	needleSglRaw := fmt.Sprintf("%s='%s'", attrName, oldVal)
	res = bytes.Replace(tag, []byte(needleSglRaw), []byte(replacementDbl), 1)
	return res
}

func removeAttrFromTag(tag []byte, attrName string) []byte {
	s := string(tag)
	idx := strings.Index(s, attrName+"=")
	if idx == -1 {
		return tag
	}
	start := idx
	if start > 0 && s[start-1] == ' ' {
		start--
	}
	valStart := strings.Index(s[idx:], "=") + idx + 1
	if valStart >= len(s) {
		return tag
	}
	quote := s[valStart]
	if quote != '"' && quote != '\'' {
		return tag
	}
	end := strings.IndexByte(s[valStart+1:], quote)
	if end == -1 {
		return tag
	}
	valEnd := valStart + 1 + end + 1
	return append(tag[:start], tag[valEnd:]...)
}
