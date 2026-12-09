package formats

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// errStopODSScan ends scanODSContent early without reporting an error.
var errStopODSScan = errors.New("stop ods scan")

// errCountODSRows, returned from odsScanVisitor.onRow, makes the scanner only
// count the remaining rows of the sheet, without parsing their cells; the
// count still reaches onSheetEnd.
var errCountODSRows = errors.New("count remaining ods rows")

// odsScanVisitor receives the tables and rows of an ODS content.xml in document order.
type odsScanVisitor struct {
	// hidden, when set, is fed every token to find hidden data (annotation
	// authors and text, link targets), in sheets skipped or not.
	hidden *odsHiddenEdits
	// onSheet is called when a table starts.
	onSheet func(sheetIdx int, name string) error
	// onSkippedRow is called at the end of each row of a sheet skipped with
	// errSkipODSSheet (may be nil), so a rewriter can pass it on as it goes.
	onSkippedRow func() error
	// onRow is called when a row ends. The row is not reused after the call.
	onRow func(sheetIdx int, name string, rowIdx int, row *odsRow) error
	// onSheetEnd is called when a table ends, with its row count.
	onSheetEnd func(sheetIdx int, name string, rows int) error
}

// scanODSContent streams the rows of content.xml read from r, one row at a
// time, without building the whole document in memory.
//
// When raw is non-nil it must be the exact bytes r reads; cells then carry
// their offsets and start-tag bytes (slices of raw) so the caller can rewrite
// them in place.
//
// Cell text follows the rules parseODSDoc used: text:p paragraphs inside the
// cell joined by "\n", falling back to the office:string-value,
// office:date-value or office:value attribute when the cell has no paragraph.
func scanODSContent(r io.Reader, raw []byte, v odsScanVisitor) error {
	if raw != nil {
		return scanODSTokens(newODSTokenizerBytes(raw), true, false, v)
	}
	return scanODSTokens(newODSTokenizer(r), false, false, v)
}

// scanODSTokens is scanODSContent over a tokenizer. With offsets, cells carry
// their absolute offsets and start-tag bytes; cloneTags copies the tag bytes out
// of the tokenizer window, which a streaming tokenizer reuses.
func scanODSTokens(t *odsTokenizer, offsets, cloneTags bool, v odsScanVisitor) error {
	sheetIdx := -1
	sheetName := ""
	inSheet := false
	rowIdx := 0
	var curRow *odsRow
	var curCell *odsCell
	var pText []byte
	var pStartOffset int
	pDepth := 0
	cellColIdx := 0
	skipSheet := false
	countRows := false
	annDepth := 0 // open office:annotation elements inside the current cell
	depth := 0    // open elements, to tell a complete document from a cut-off one

	stop := func(err error) error {
		if errors.Is(err, errStopODSScan) {
			return nil
		}
		return err
	}

	// endTag handles an end tag, real or implied by a self-closing start tag.
	endTag := func(offsetBefore, offsetAfter int) error {
		switch {
		case t.is("text", "p") && curCell != nil:
			pDepth--
			if pDepth == 0 {
				text := odsUnescapeText(pText)
				curCell.paragraphs = append(curCell.paragraphs, odsTextP{
					startOffset: pStartOffset,
					endOffset:   offsetBefore,
					text:        text,
				})
				if curCell.fullText == "" {
					curCell.fullText = text
				} else {
					curCell.fullText += "\n" + text
				}
				pText = pText[:0]
			}
		case curCell != nil && pDepth > 0:
			pDepth--
		case (t.is("table", "table-cell") || t.is("table", "covered-table-cell")) && curRow != nil && curCell != nil:
			if offsets {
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
		case t.is("table", "table-row") && curRow != nil:
			row := curRow
			curRow = nil
			if v.onRow != nil {
				if err := v.onRow(sheetIdx, sheetName, rowIdx, row); err != nil {
					if !errors.Is(err, errCountODSRows) {
						return err
					}
					countRows = true
				}
			}
			rowIdx++
		case t.is("table", "table") && inSheet:
			inSheet = false
			if v.onSheetEnd != nil {
				if err := v.onSheetEnd(sheetIdx, sheetName, rowIdx); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for {
		err := t.next()
		if err == io.EOF {
			if depth > 0 || inSheet {
				return errors.New("content.xml ends before the document is complete")
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("xml decode error: %w", err)
		}
		offsetBefore, offsetAfter := t.start, t.end
		switch {
		case t.kind == odsTokStart && !t.selfClose:
			depth++
		case t.kind == odsTokEnd:
			depth--
		}
		if v.hidden != nil {
			v.hidden.observe(t)
		}

		if countRows {
			// Only rows and the end of the sheet matter; cells are not parsed.
			switch {
			case t.kind == odsTokEnd && t.is("table", "table-row"):
				rowIdx++
			case t.kind == odsTokStart && t.is("table", "table-row") && t.selfClose:
				rowIdx++
			case t.kind == odsTokEnd && t.is("table", "table"):
				countRows = false
				if err := endTag(offsetBefore, offsetAfter); err != nil {
					return stop(err)
				}
			}
			continue
		}
		if skipSheet {
			// Pass over the rows of a sheet the visitor does not want, down to its end tag.
			if t.kind == odsTokEnd && t.is("table", "table-row") && v.onSkippedRow != nil {
				if err := v.onSkippedRow(); err != nil {
					return stop(err)
				}
			}
			if t.kind == odsTokEnd && t.is("table", "table") {
				skipSheet = false
				if err := endTag(offsetBefore, offsetAfter); err != nil {
					return stop(err)
				}
			}
			continue
		}

		if annDepth > 0 {
			// An annotation is not part of the cell value.
			switch {
			case t.kind == odsTokStart && t.is("office", "annotation") && !t.selfClose:
				annDepth++
			case t.kind == odsTokEnd && t.is("office", "annotation"):
				annDepth--
			}
			continue
		}
		// Also inside a cell paragraph: the annotation's own text:p ends are
		// skipped with it, so pDepth stays balanced.
		if t.kind == odsTokStart && t.is("office", "annotation") && curCell != nil {
			if !t.selfClose {
				annDepth = 1
			}
			continue
		}

		switch t.kind {
		case odsTokText:
			if curCell != nil && pDepth > 0 {
				if t.cdata {
					pText = append(pText, odsCDATAMark)
					pText = append(pText, t.text...)
					pText = append(pText, odsCDATAMark)
				} else {
					pText = append(pText, t.text...)
				}
			}
		case odsTokEnd:
			if err := endTag(offsetBefore, offsetAfter); err != nil {
				return stop(err)
			}
		case odsTokStart:
			switch {
			case t.is("table", "table") && !inSheet:
				sheetIdx++
				sheetName = ""
				t.eachAttr(func(_, local, raw []byte) {
					if sheetName == "" && string(local) == "name" {
						sheetName = odsUnescape(raw)
					}
				})
				if sheetName == "" {
					sheetName = fmt.Sprintf("Sheet%d", sheetIdx+1)
				}
				inSheet = true
				rowIdx = 0
				if v.onSheet != nil {
					if err := v.onSheet(sheetIdx, sheetName); err != nil {
						if !errors.Is(err, errSkipODSSheet) {
							return stop(err)
						}
						skipSheet = !t.selfClose
					}
				}
			case t.is("table", "table-row") && inSheet:
				curRow = &odsRow{rowIdx: rowIdx}
				cellColIdx = 0
			case (t.is("table", "table-cell") || t.is("table", "covered-table-cell")) && curRow != nil:
				curCell = &odsCell{colIdx: cellColIdx, repeat: 1}
				if offsets {
					tag := t.slice(offsetBefore, offsetAfter)
					if cloneTags {
						tag = bytes.Clone(tag)
					}
					curCell.tagBytes = tag
					curCell.startOffset = offsetBefore
					curCell.endOffset = offsetAfter
				}
				t.eachAttr(func(prefix, local, raw []byte) {
					office := len(prefix) == 0 || bytes.Contains(prefix, []byte("office"))
					switch string(local) {
					case "number-columns-repeated":
						if n, err := strconv.Atoi(string(raw)); err == nil && n > 1 {
							curCell.repeat = n
						}
					case "string-value":
						if office {
							curCell.attrString = odsUnescape(raw)
						}
					case "date-value":
						if office {
							curCell.attrDate = odsUnescape(raw)
						}
					case "value":
						if office {
							curCell.attrValue = odsUnescape(raw)
						}
					}
				})
			case t.is("text", "p") && curCell != nil:
				if pDepth == 0 {
					pStartOffset = offsetAfter
					pText = pText[:0]
				}
				pDepth++
			default:
				if curCell != nil && pDepth > 0 {
					pDepth++
				}
			}
			if t.selfClose {
				if err := endTag(offsetAfter, offsetAfter); err != nil {
					return stop(err)
				}
			}
		}
	}
}

// odsCDATAMark brackets CDATA sections inside collected paragraph text so they
// are copied verbatim instead of unescaped. 0x00 never occurs in XML text.
const odsCDATAMark = 0

// odsUnescapeText unescapes collected paragraph text, keeping CDATA sections as they are.
func odsUnescapeText(b []byte) string {
	if bytes.IndexByte(b, odsCDATAMark) < 0 {
		return odsUnescape(b)
	}
	var sb strings.Builder
	for len(b) > 0 {
		i := bytes.IndexByte(b, odsCDATAMark)
		if i < 0 {
			sb.WriteString(odsUnescape(b))
			break
		}
		sb.WriteString(odsUnescape(b[:i]))
		b = b[i+1:]
		j := bytes.IndexByte(b, odsCDATAMark)
		if j < 0 {
			j = len(b)
		}
		sb.Write(b[:j])
		b = b[min(j+1, len(b)):]
	}
	return sb.String()
}

// odsNS reports whether an element or attribute prefix (or resolved
// namespace) belongs to the given ODF vocabulary.
func odsNS(space, vocab string) bool {
	return space == "" || strings.Contains(space, vocab)
}

// streamODSSheets streams content.xml from the archive into v.
func streamODSSheets(r io.ReaderAt, size int64, v odsScanVisitor) error {
	_, open, err := odsOpenArchive(r, size)
	if err != nil {
		return err
	}
	rc, err := open()
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := scanODSContent(rc, nil, v); err != nil {
		return fmt.Errorf("failed to parse content.xml: %w", err)
	}
	return nil
}
