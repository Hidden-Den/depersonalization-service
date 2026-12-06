package formats

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"

	"github.com/xuri/excelize/v2"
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

// Inspect examines the sheets in the ODS document, detecting headers and row counts.
func (h *ODSHandler) Inspect(r io.ReaderAt, size int64) ([]ODSSheetInfo, error) {
	if r == nil {
		return nil, errors.New("reader cannot be nil")
	}
	if size <= 0 {
		return nil, errors.New("invalid file size")
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("failed to open ods zip: %w", err)
	}

	contentBytes, err := readZipEntry(zr, "content.xml")
	if err != nil {
		return nil, err
	}

	doc, err := parseODSDoc(contentBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse content.xml: %w", err)
	}

	var sheets []ODSSheetInfo
	for i, s := range doc.sheets {
		// Convert leading rows (up to 40) into sample string rows
		sampleLimit := len(s.rows)
		if sampleLimit > 40 {
			sampleLimit = 40
		}
		sampleRows := make([][]string, sampleLimit)
		for rIdx := 0; rIdx < sampleLimit; rIdx++ {
			sampleRows[rIdx] = rowToStrings(s.rows[rIdx])
		}

		_, headers := FindHeaderRow(sampleRows)
		sheets = append(sheets, ODSSheetInfo{
			Index:    i,
			Name:     s.name,
			Columns:  headers,
			Headers:  headers,
			RowCount: len(s.rows),
		})
	}

	return sheets, nil
}

// InspectRows returns sheet metadata and up to sampleLimit rows per sheet.
func (h *ODSHandler) InspectRows(r io.ReaderAt, size int64, sampleLimit int) ([]ODSSheetInfo, map[string][][]string, error) {
	if r == nil {
		return nil, nil, errors.New("reader cannot be nil")
	}
	if size <= 0 {
		return nil, nil, errors.New("invalid file size")
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open ods zip: %w", err)
	}

	contentBytes, err := readZipEntry(zr, "content.xml")
	if err != nil {
		return nil, nil, err
	}

	doc, err := parseODSDoc(contentBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse content.xml: %w", err)
	}

	if sampleLimit <= 0 {
		sampleLimit = 40
	}

	var sheets []ODSSheetInfo
	samples := make(map[string][][]string)

	for i, s := range doc.sheets {
		limit := len(s.rows)
		if limit > sampleLimit {
			limit = sampleLimit
		}
		sampleRows := make([][]string, limit)
		for rIdx := 0; rIdx < limit; rIdx++ {
			sampleRows[rIdx] = rowToStrings(s.rows[rIdx])
		}
		samples[s.name] = sampleRows

		_, headers := FindHeaderRow(sampleRows)
		sheets = append(sheets, ODSSheetInfo{
			Index:    i,
			Name:     s.name,
			Columns:  headers,
			Headers:  headers,
			RowCount: len(s.rows),
		})
	}

	return sheets, samples, nil
}

// Process reads sheets and rows from r, anonymizes detected PII columns,
// writes the output ODS archive to w, and returns the populated DepMap.
func (h *ODSHandler) Process(ctx context.Context, r io.ReaderAt, size int64, w io.Writer, options map[string]interface{}) (*depmap.DepMap, error) {
	if h.Anon == nil {
		return nil, fmt.Errorf("anonymizer is not initialized")
	}
	if r == nil {
		return nil, errors.New("reader cannot be nil")
	}
	if w == nil {
		return nil, errors.New("writer cannot be nil")
	}
	if size <= 0 {
		return nil, errors.New("invalid file size")
	}

	if ctx == nil {
		ctx = context.Background()
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("failed to open source ods zip: %w", err)
	}

	contentBytes, err := readZipEntry(zr, "content.xml")
	if err != nil {
		return nil, err
	}

	doc, err := parseODSDoc(contentBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse content.xml: %w", err)
	}

	origFileName := "document.ods"
	if options != nil {
		if fn, ok := options["filename"].(string); ok && fn != "" {
			origFileName = fn
		} else if fn, ok := options["file_name"].(string); ok && fn != "" {
			origFileName = fn
		}
	}
	salt := ""
	if options != nil {
		if s, ok := options["salt"].(string); ok {
			salt = s
		}
	}
	ts := anonymizer.NewTokenSession(salt)

	var dm *depmap.DepMap
	if d, ok := options["depmap"].(*depmap.DepMap); ok {
		dm = d
	} else if d, ok := options["depMap"].(*depmap.DepMap); ok {
		dm = d
	}
	if dm == nil {
		dm = depmap.New(origFileName)
	}
	dm.Mode = string(domain.StrategySemanticTokens)

	var targetSheet string
	if options != nil {
		if s, ok := options["sheet"].(string); ok {
			targetSheet = s
		}
	}

	var progressFn func(int)
	if options != nil {
		if cb, ok := options["progress_callback"].(func(int)); ok {
			progressFn = cb
		}
	}

	var replacements []textReplacement
	processedRows := 0

	for _, sheet := range doc.sheets {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		if targetSheet != "" && sheet.name != targetSheet {
			continue
		}

		// Sample leading rows to find the header row
		sampleLimit := len(sheet.rows)
		if sampleLimit > 40 {
			sampleLimit = 40
		}
		sampleRows := make([][]string, sampleLimit)
		for rIdx := 0; rIdx < sampleLimit; rIdx++ {
			sampleRows[rIdx] = rowToStrings(sheet.rows[rIdx])
		}

		headerRowIndex, headers := FindHeaderRow(sampleRows)
		colTypes := ResolveColumnTypesWithSamples(headers, sampleRows[headerRowIndex+1:], options)
		ApplyColumnModes(sheet.name, colTypes, options)
		exclusions := FreeTextExclusions(sheet.name, options)

		// Build map of disabled columns (1-based index)
		disabledMap := make(map[int]bool)
		hasSheetSpecific := false
		if options != nil {
			if bySheet, ok := options["disabled_columns_by_sheet"].(map[string][]int); ok && len(bySheet) > 0 {
				if dList, found := bySheet[sheet.name]; found {
					hasSheetSpecific = true
					for _, colIdx := range dList {
						disabledMap[colIdx] = true
					}
				}
			} else if bySheetIntf, ok := options["disabled_columns_by_sheet"].(map[string]interface{}); ok && len(bySheetIntf) > 0 {
				if sheetVal, found := bySheetIntf[sheet.name]; found {
					hasSheetSpecific = true
					if dList, ok := sheetVal.([]int); ok {
						for _, colIdx := range dList {
							disabledMap[colIdx] = true
						}
					} else if dInterface, ok := sheetVal.([]interface{}); ok {
						for _, itm := range dInterface {
							if n, ok := itm.(int); ok {
								disabledMap[n] = true
							} else if f, ok := itm.(float64); ok {
								disabledMap[int(f)] = true
							}
						}
					}
				}
			}

			if !hasSheetSpecific {
				if dList, ok := options["disabled_columns"].([]int); ok {
					for _, colIdx := range dList {
						disabledMap[colIdx] = true
					}
				} else if dInterface, ok := options["disabled_columns"].([]interface{}); ok {
					for _, itm := range dInterface {
						if n, ok := itm.(int); ok {
							disabledMap[n] = true
						} else if f, ok := itm.(float64); ok {
							disabledMap[int(f)] = true
						}
					}
				}
			}
		}

		var personIdx *detector.PersonIndex
		if SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, options) {
			personIdx = detector.NewPersonIndex()
			for rIdx := headerRowIndex + 1; rIdx < len(sheet.rows); rIdx++ {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				default:
				}
				IndexSheetRow(personIdx, colTypes, disabledMap, rowToStrings(sheet.rows[rIdx]))
			}
		}

		for rIdx, row := range sheet.rows {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			default:
			}

			processedRows++
			if progressFn != nil && processedRows%50 == 0 {
				progressFn(processedRows)
			}

			// Skip preamble rows and header row
			if rIdx <= headerRowIndex {
				continue
			}

			// Data row
			for _, cell := range row.cells {
				col1Based := cell.colIdx + 1
				if cell.colIdx >= len(colTypes) || disabledMap[col1Based] {
					continue
				}

				colType := colTypes[cell.colIdx]
				val := cell.fullText
				if strings.TrimSpace(val) == "" {
					continue
				}

				newVal, changed := ApplyCellExcludingInContext(ts, colType, val, dm, exclusions[col1Based], personIdx)
				if !changed {
					continue
				}

				var headerName string
				if cell.colIdx < len(headers) {
					headerName = headers[cell.colIdx]
				}
				dm.AddTargetHeader(headerName)

				// Queue replacement for paragraphs
				if len(cell.paragraphs) > 0 {
					p := cell.paragraphs[0]
					var buf bytes.Buffer
					xml.EscapeText(&buf, []byte(newVal))
					replacements = append(replacements, textReplacement{
						start:   p.startOffset,
						end:     p.endOffset,
						newText: buf.Bytes(),
					})
					for _, extraP := range cell.paragraphs[1:] {
						replacements = append(replacements, textReplacement{
							start:   extraP.startOffset,
							end:     extraP.endOffset,
							newText: nil,
						})
					}
				}

				// If cell start tag contained office:string-value or office:date-value, update attributes
				if len(cell.tagBytes) > 0 {
					newTag := cell.tagBytes
					tagModified := false
					tagStr := string(cell.tagBytes)

					if strings.Contains(tagStr, "office:string-value") {
						oldAttr := extractAttrValue(cell.tagBytes, "office:string-value")
						if oldAttr != "" {
							newTag = updateAttrInTag(newTag, "office:string-value", oldAttr, newVal)
							tagModified = true
						}
					}

					if strings.Contains(tagStr, "office:date-value") {
						oldDateAttr := extractAttrValue(cell.tagBytes, "office:date-value")
						if oldDateAttr != "" {
							// The machine-readable date would carry the original value next to the
							// token, so the cell becomes a plain string holding only the token.
							// The exact value goes to the key for a lossless restore.
							dm.PutDateValue(newVal, oldDateAttr)
							newTag = removeAttrFromTag(newTag, "office:date-value")
							newTag = updateAttrInTag(newTag, "office:value-type", "date", "string")
							if len(cell.paragraphs) == 0 && !strings.Contains(tagStr, "office:string-value") {
								// Without a text:p the date value was the cell's only content: keep the token.
								newTag = addAttrToTag(newTag, "office:string-value", newVal)
							}
							tagModified = true
						}
					}

					if tagModified {
						replacements = append(replacements, textReplacement{
							start:   cell.startOffset,
							end:     cell.startOffset + len(cell.tagBytes),
							newText: newTag,
						})
					}
				}
			}
		}
	}

	// Apply replacements to content.xml
	newContent := applyReplacements(contentBytes, replacements)

	// Repack output zip
	if err := repackODSZip(zr, w, newContent); err != nil {
		return nil, fmt.Errorf("failed to repack ods zip: %w", err)
	}

	return dm, nil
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

func parseODSDoc(xmlData []byte) (*odsDoc, error) {
	dec := xml.NewDecoder(bytes.NewReader(xmlData))
	doc := &odsDoc{}

	var curSheet *odsSheet
	var curRow *odsRow
	var curCell *odsCell
	var pTextBuf bytes.Buffer
	var pStartOffset int
	pDepth := 0
	cellColIdx := 0

	for {
		offsetBefore := dec.InputOffset()
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("xml decode error: %w", err)
		}
		offsetAfter := dec.InputOffset()

		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			isTable := local == "table" && (t.Name.Space == "" || strings.Contains(t.Name.Space, "table"))
			isRow := local == "table-row" && (t.Name.Space == "" || strings.Contains(t.Name.Space, "table"))
			isCell := (local == "table-cell" || local == "covered-table-cell") && (t.Name.Space == "" || strings.Contains(t.Name.Space, "table"))
			isP := local == "p" && (t.Name.Space == "" || strings.Contains(t.Name.Space, "text"))

			if isTable {
				tableName := ""
				for _, a := range t.Attr {
					if a.Name.Local == "name" {
						tableName = a.Value
						break
					}
				}
				if tableName == "" {
					tableName = fmt.Sprintf("Sheet%d", len(doc.sheets)+1)
				}
				doc.sheets = append(doc.sheets, odsSheet{name: tableName})
				curSheet = &doc.sheets[len(doc.sheets)-1]
			} else if isRow && curSheet != nil {
				curSheet.rows = append(curSheet.rows, odsRow{rowIdx: len(curSheet.rows)})
				curRow = &curSheet.rows[len(curSheet.rows)-1]
				cellColIdx = 0
			} else if isCell && curRow != nil {
				startTagStart := int(offsetBefore)
				startTagEnd := int(offsetAfter)
				var tagBytes []byte
				if startTagStart >= 0 && startTagEnd <= len(xmlData) && startTagStart <= startTagEnd {
					tagBytes = xmlData[startTagStart:startTagEnd]
				}

				curCell = &odsCell{
					colIdx:      cellColIdx,
					startOffset: startTagStart,
					endOffset:   startTagEnd,
					tagBytes:    tagBytes,
				}
			} else if isP && curCell != nil {
				if pDepth == 0 {
					pStartOffset = int(offsetAfter)
					pTextBuf.Reset()
				}
				pDepth++
			} else if curCell != nil && pDepth > 0 {
				pDepth++
			}

		case xml.CharData:
			if curCell != nil && pDepth > 0 {
				pTextBuf.Write(t)
			}

		case xml.EndElement:
			local := t.Name.Local
			isTable := local == "table" && (t.Name.Space == "" || strings.Contains(t.Name.Space, "table"))
			isRow := local == "table-row" && (t.Name.Space == "" || strings.Contains(t.Name.Space, "table"))
			isCell := (local == "table-cell" || local == "covered-table-cell") && (t.Name.Space == "" || strings.Contains(t.Name.Space, "table"))
			isP := local == "p" && (t.Name.Space == "" || strings.Contains(t.Name.Space, "text"))

			if isP && curCell != nil {
				pDepth--
				if pDepth == 0 {
					pEndOffset := int(offsetBefore)
					pText := pTextBuf.String()
					curCell.paragraphs = append(curCell.paragraphs, odsTextP{
						startOffset: pStartOffset,
						endOffset:   pEndOffset,
						text:        pText,
					})
					if curCell.fullText == "" {
						curCell.fullText = pText
					} else {
						curCell.fullText += "\n" + pText
					}
					pTextBuf.Reset()
				}
			} else if curCell != nil && pDepth > 0 {
				pDepth--
			} else if isCell && curRow != nil && curCell != nil {
				curCell.endOffset = int(offsetAfter)
				if curCell.fullText == "" && len(curCell.paragraphs) == 0 {
					if sv := extractAttrValue(curCell.tagBytes, "office:string-value"); sv != "" {
						curCell.fullText = sv
					} else if dv := extractAttrValue(curCell.tagBytes, "office:date-value"); dv != "" {
						curCell.fullText = dv
					} else if v := extractAttrValue(curCell.tagBytes, "office:value"); v != "" {
						curCell.fullText = v
					}
				}
				repeat := extractColumnsRepeated(curCell.tagBytes)
				curRow.cells = append(curRow.cells, *curCell)
				cellColIdx += repeat
				curCell = nil
			} else if isRow {
				curRow = nil
			} else if isTable {
				curSheet = nil
			}
		}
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

func repackODSZip(zr *zip.Reader, w io.Writer, updatedContent []byte) error {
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

	// 2. Write content.xml (zip.Deflate)
	cw, err := zw.CreateHeader(&zip.FileHeader{
		Name:   "content.xml",
		Method: zip.Deflate,
	})
	if err != nil {
		return fmt.Errorf("failed to create content.xml in zip: %w", err)
	}
	if _, err := cw.Write(updatedContent); err != nil {
		return fmt.Errorf("failed to write content.xml: %w", err)
	}

	// 3. Write all other entries intact
	for _, f := range zr.File {
		if f.Name == "mimetype" || f.Name == "content.xml" {
			continue
		}

		if err := zw.Copy(f); err != nil {
			return fmt.Errorf("failed to copy entry %s: %w", f.Name, err)
		}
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

// ProcessToXLSX reads sheets from an ODS archive at r/size, anonymizes sensitive PII cells,
// and streams the result into an Excel (.xlsx) file written to w, returning a populated DepMap.
func (h *ODSHandler) ProcessToXLSX(ctx context.Context, r io.ReaderAt, size int64, w io.Writer, options map[string]interface{}) (*depmap.DepMap, error) {
	if h.Anon == nil {
		return nil, fmt.Errorf("anonymizer is not initialized")
	}
	if r == nil {
		return nil, errors.New("reader cannot be nil")
	}
	if w == nil {
		return nil, errors.New("writer cannot be nil")
	}
	if size <= 0 {
		return nil, errors.New("invalid file size")
	}

	if ctx == nil {
		ctx = context.Background()
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("failed to open source ods zip: %w", err)
	}

	contentBytes, err := readZipEntry(zr, "content.xml")
	if err != nil {
		return nil, err
	}

	doc, err := parseODSDoc(contentBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to parse content.xml: %w", err)
	}

	origFileName := "document.ods"
	if options != nil {
		if fn, ok := options["filename"].(string); ok && fn != "" {
			origFileName = fn
		} else if fn, ok := options["file_name"].(string); ok && fn != "" {
			origFileName = fn
		}
	}
	salt := ""
	if options != nil {
		if s, ok := options["salt"].(string); ok {
			salt = s
		}
	}
	ts := anonymizer.NewTokenSession(salt)

	var dm *depmap.DepMap
	if d, ok := options["depmap"].(*depmap.DepMap); ok {
		dm = d
	} else if d, ok := options["depMap"].(*depmap.DepMap); ok {
		dm = d
	}
	if dm == nil {
		dm = depmap.New(origFileName)
	}
	dm.Mode = string(domain.StrategySemanticTokens)

	var targetSheet string
	if options != nil {
		if s, ok := options["sheet"].(string); ok {
			targetSheet = s
		}
	}

	var progressFn func(int)
	if options != nil {
		if cb, ok := options["progress_callback"].(func(int)); ok {
			progressFn = cb
		}
	}

	outFile := excelize.NewFile()
	defer outFile.Close()

	totalProcessedRows := 0

	for sheetIdx, sheet := range doc.sheets {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		if targetSheet != "" && sheet.name != targetSheet {
			continue
		}

		sheetName := sheet.name
		if sheetIdx == 0 {
			outFile.SetSheetName("Sheet1", sheetName)
		} else {
			outFile.NewSheet(sheetName)
		}

		// Sample leading rows to find the header row
		sampleLimit := len(sheet.rows)
		if sampleLimit > 40 {
			sampleLimit = 40
		}
		sampleRows := make([][]string, sampleLimit)
		for rIdx := 0; rIdx < sampleLimit; rIdx++ {
			sampleRows[rIdx] = rowToStrings(sheet.rows[rIdx])
		}

		headerRowIndex, headers := FindHeaderRow(sampleRows)
		colTypes := ResolveColumnTypesWithSamples(headers, sampleRows[headerRowIndex+1:], options)
		ApplyColumnModes(sheetName, colTypes, options)
		exclusions := FreeTextExclusions(sheetName, options)

		// Build map of disabled columns (1-based index)
		disabledMap := make(map[int]bool)
		hasSheetSpecific := false
		if options != nil {
			if bySheet, ok := options["disabled_columns_by_sheet"].(map[string][]int); ok && len(bySheet) > 0 {
				if dList, found := bySheet[sheet.name]; found {
					hasSheetSpecific = true
					for _, colIdx := range dList {
						disabledMap[colIdx] = true
					}
				}
			}
			if !hasSheetSpecific {
				if dList, ok := options["disabled_columns"].([]int); ok {
					for _, colIdx := range dList {
						disabledMap[colIdx] = true
					}
				}
			}
		}

		sw, err := outFile.NewStreamWriter(sheetName)
		if err != nil {
			return nil, fmt.Errorf("failed to create stream writer for sheet %s: %w", sheetName, err)
		}

		var personIdx *detector.PersonIndex
		if SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, options) {
			personIdx = detector.NewPersonIndex()
			for rIdx := headerRowIndex + 1; rIdx < len(sheet.rows); rIdx++ {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				default:
				}
				IndexSheetRow(personIdx, colTypes, disabledMap, rowToStrings(sheet.rows[rIdx]))
			}
		}

		for rIdx, row := range sheet.rows {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			default:
			}

			rowValues := rowToStrings(row)
			rowCells := make([]interface{}, len(rowValues))

			for cIdx, val := range rowValues {
				if rIdx <= headerRowIndex {
					rowCells[cIdx] = val
					continue
				}

				col1Based := cIdx + 1
				if disabledMap[col1Based] {
					rowCells[cIdx] = val
					continue
				}

				colType := ColUnknown
				if cIdx < len(colTypes) {
					colType = colTypes[cIdx]
				}

				if colType == ColUnknown {
					rowCells[cIdx] = val
					continue
				}

				newVal, changed := ApplyCellExcludingInContext(ts, colType, val, dm, exclusions[col1Based], personIdx)
				if changed {
					var headerName string
					if cIdx < len(headers) {
						headerName = headers[cIdx]
					}
					dm.AddTargetHeader(headerName)
				}
				rowCells[cIdx] = newVal
			}

			cellCoord, err := excelize.CoordinatesToCellName(1, rIdx+1)
			if err != nil {
				return nil, fmt.Errorf("invalid coordinate at row %d: %w", rIdx+1, err)
			}
			if err := sw.SetRow(cellCoord, rowCells); err != nil {
				return nil, fmt.Errorf("failed to stream row %d: %w", rIdx+1, err)
			}

			totalProcessedRows++
			if progressFn != nil && totalProcessedRows%100 == 0 {
				progressFn(totalProcessedRows)
			}
		}

		if err := sw.Flush(); err != nil {
			return nil, fmt.Errorf("failed to flush sheet %s: %w", sheetName, err)
		}
	}

	if progressFn != nil {
		progressFn(totalProcessedRows)
	}

	if err := outFile.Write(w); err != nil {
		return nil, fmt.Errorf("failed to write xlsx output: %w", err)
	}

	return dm, nil
}

// ForEachColumnValue streams all data-row cell values in the given 1-based column of sheetName.
func (h *ODSHandler) ForEachColumnValue(ctx context.Context, r io.ReaderAt, size int64, sheetName string, colIndex int, fn func(string) error) error {
	if r == nil {
		return errors.New("reader cannot be nil")
	}
	if size <= 0 {
		return errors.New("invalid file size")
	}
	if colIndex < 1 {
		return fmt.Errorf("invalid column index: %d", colIndex)
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return fmt.Errorf("failed to open ods zip: %w", err)
	}
	contentBytes, err := readZipEntry(zr, "content.xml")
	if err != nil {
		return err
	}
	doc, err := parseODSDoc(contentBytes)
	if err != nil {
		return fmt.Errorf("failed to parse content.xml: %w", err)
	}
	if len(doc.sheets) == 0 {
		return nil
	}

	target := doc.sheets[0]
	if sheetName != "" {
		found := false
		for _, s := range doc.sheets {
			if s.name == sheetName {
				target = s
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("sheet %q not found in workbook", sheetName)
		}
	}
	if len(target.rows) == 0 {
		return nil
	}

	sampleLimit := len(target.rows)
	if sampleLimit > 40 {
		sampleLimit = 40
	}
	sampleRows := make([][]string, sampleLimit)
	for rIdx := 0; rIdx < sampleLimit; rIdx++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		sampleRows[rIdx] = rowToStrings(target.rows[rIdx])
	}

	bounds := DetectHeaderBounds(sampleRows, nil)
	col0 := colIndex - 1
	for rIdx := bounds.DataStartIdx; rIdx < len(target.rows); rIdx++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		for _, c := range target.rows[rIdx].cells {
			repeat := extractColumnsRepeated(c.tagBytes)
			if col0 >= c.colIdx && col0 < c.colIdx+repeat && strings.TrimSpace(c.fullText) != "" {
				if err := fn(c.fullText); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

// ForEachSheetDataRow resolves headers/sample on sheetName and streams all data rows in order.
func (h *ODSHandler) ForEachSheetDataRow(
	ctx context.Context,
	r io.ReaderAt,
	size int64,
	sheetName string,
	onHeader func(headers []string, sampleData [][]string) error,
	onRow func(row []string) error,
) error {
	if r == nil {
		return errors.New("reader cannot be nil")
	}
	if size <= 0 {
		return errors.New("invalid file size")
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return fmt.Errorf("failed to open ods zip: %w", err)
	}
	contentBytes, err := readZipEntry(zr, "content.xml")
	if err != nil {
		return err
	}
	doc, err := parseODSDoc(contentBytes)
	if err != nil {
		return fmt.Errorf("failed to parse content.xml: %w", err)
	}
	if len(doc.sheets) == 0 {
		return nil
	}

	target := doc.sheets[0]
	if sheetName != "" {
		found := false
		for _, s := range doc.sheets {
			if s.name == sheetName {
				target = s
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("sheet %q not found in workbook", sheetName)
		}
	}
	if len(target.rows) == 0 {
		return nil
	}

	sampleLimit := len(target.rows)
	if sampleLimit > 40 {
		sampleLimit = 40
	}
	sampleRows := make([][]string, sampleLimit)
	for rIdx := 0; rIdx < sampleLimit; rIdx++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		sampleRows[rIdx] = rowToStrings(target.rows[rIdx])
	}

	bounds := DetectHeaderBounds(sampleRows, nil)
	headers := BuildHierarchicalHeaders(sampleRows, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	var sampleData [][]string
	if bounds.DataStartIdx < len(sampleRows) {
		sampleData = sampleRows[bounds.DataStartIdx:]
	}
	if onHeader != nil {
		if err := onHeader(headers, sampleData); err != nil {
			return err
		}
	}
	if onRow == nil {
		return nil
	}
	for rIdx := bounds.DataStartIdx; rIdx < len(target.rows); rIdx++ {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err := onRow(rowToStrings(target.rows[rIdx])); err != nil {
			return err
		}
	}
	return nil
}
