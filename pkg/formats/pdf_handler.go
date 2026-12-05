package formats

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
)

// BlackoutMarker stands for a removed value in the text snippets the inspector
// shows; the PDF itself gets a black box over the removed glyphs instead.
const BlackoutMarker = "[ ПДн СКРЫТО ]"

// PDFHandler implements FormatHandler for PDF documents, performing physical text scrubbing
// and vector blackout redaction rectangle overlay.
type PDFHandler struct {
	Anon *anonymizer.Anonymizer
}

// NewPDFHandler creates a new PDFHandler with the given Anonymizer.
func NewPDFHandler(anon *anonymizer.Anonymizer) *PDFHandler {
	return &PDFHandler{Anon: anon}
}

// SupportedExtensions returns file extensions supported by this handler.
func (h *PDFHandler) SupportedExtensions() []string {
	return []string{".pdf"}
}

// BoundingBox holds the coordinates of a blackout rectangle in PDF points.
type BoundingBox struct {
	X float64
	Y float64
	W float64
	H float64
}

// pdfObject represents an indirect object in a PDF file.
type pdfObject struct {
	ID         int
	Gen        int
	DictHeader []byte
	StreamData []byte
	HasStream  bool
	Compressed bool // Uses FlateDecode
}

// Regular expressions for PDF structure.
var (
	reSubtypeForm = regexp.MustCompile(`/Subtype\s*/Form\b`)
)

// Process reads a PDF from r, scrubs sensitive text entities, draws solid black
// redaction rectangles, and writes the resulting sanitized PDF to w.
func (h *PDFHandler) Process(ctx context.Context, r io.Reader, w io.Writer, options map[string]interface{}) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	// Read entire PDF into memory
	pdfBytes, err := readLimited(r, maxPDFInputBytes, "input PDF")
	if err != nil {
		return fmt.Errorf("failed to read input PDF: %w", err)
	}

	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		return errors.New("invalid PDF: missing %PDF- header")
	}

	customTerms := extractCustomTerms(options)
	disabledEntities := extractDisabledEntities(options)

	// Parse objects from the PDF
	objects, rootRef, err := parsePDF(pdfBytes)
	if err != nil {
		return fmt.Errorf("failed to parse PDF objects: %w", err)
	}

	objMap := make(map[int]*pdfObject, len(objects))
	for i := range objects {
		objMap[objects[i].ID] = &objects[i]
	}
	fontCMaps, _, err := extractFontCMapsChecked(objMap)
	if err != nil {
		return err
	}
	redactionBoxes := extractRedactionBoxes(options)

	pageTree := getPDFPageTree(pdfBytes, objMap, objects)
	added, err := redactPDFGlyphs(ctx, objects, objMap, pageTree, fontCMaps, redactionBoxes, extractKeepBoxes(options), customTerms, disabledEntities)
	if err != nil {
		return err
	}
	return writePDF(w, append(objects, added...), rootRef)
}

type pdfPageTreeEntry struct {
	Num         int
	ContentRefs []int // page /Contents first, then form XObjects with text
	NumContents int   // how many of ContentRefs are the page's own /Contents
	Dict        string
	ObjID       int    // the page object; 0 for the fallback page
	Res         string // the dictionary whose /Resources the page uses: its own or an ancestor's
	ResOwner    int    // the object that holds Res
}

var (
	rePageType  = regexp.MustCompile(`/Type\s*/Page\b`)
	rePagesType = regexp.MustCompile(`/Type\s*/Pages\b`)
	reHasResKey = regexp.MustCompile(`/Resources\b`)
)

func getPDFPageTree(pdfBytes []byte, objMap map[int]*pdfObject, objects []pdfObject) []pdfPageTreeEntry {
	var pages []pdfPageTreeEntry

	rePagesRef := regexp.MustCompile(`/Pages\s+(\d+)\s+0\s+R`)
	reKids := regexp.MustCompile(`(?s)/Kids\s*\[(.*?)\]`)
	reRef := regexp.MustCompile(`(\d+)\s+0\s+R`)
	reContents := regexp.MustCompile(`/Contents\s+(\d+)\s+0\s+R`)
	reContentsArr := regexp.MustCompile(`(?s)/Contents\s*\[(.*?)\]`)
	reResRef := regexp.MustCompile(`/Resources\s+(\d+)\s+0\s+R`)
	reXObjectDict := regexp.MustCompile(`(?s)/XObject\s*<<([^>]*)>>`)

	rootID := 0
	reRoot := regexp.MustCompile(`/Root\s+(\d+)\s+0\s+R`)
	if rm := reRoot.FindSubmatch(pdfBytes); len(rm) > 1 {
		rootID, _ = strconv.Atoi(string(rm[1]))
	}

	pagesRootID := 0
	if rootObj, ok := objMap[rootID]; ok {
		if pm := rePagesRef.FindStringSubmatch(string(rootObj.DictHeader)); len(pm) > 1 {
			pagesRootID, _ = strconv.Atoi(pm[1])
		}
	}

	visitedPages := make(map[int]bool)
	var collectPages func(nodeID int, inherited string, inheritedOwner int)
	collectPages = func(nodeID int, inherited string, inheritedOwner int) {
		if visitedPages[nodeID] {
			return
		}
		visitedPages[nodeID] = true
		node, ok := objMap[nodeID]
		if !ok {
			return
		}
		dictStr := string(node.DictHeader)
		isPage := rePageType.MatchString(dictStr) || (!rePagesType.MatchString(dictStr) && strings.Contains(dictStr, "/Contents"))
		// /Resources is inherited whole from the nearest ancestor that has it.
		if reHasResKey.MatchString(dictStr) {
			inherited, inheritedOwner = dictStr, nodeID
		}

		if isPage {
			var cRefs []int
			if cmArr := reContentsArr.FindStringSubmatch(dictStr); len(cmArr) > 1 {
				for _, r := range reRef.FindAllStringSubmatch(cmArr[1], -1) {
					cID, _ := strconv.Atoi(r[1])
					cRefs = append(cRefs, cID)
				}
			} else if cm := reContents.FindStringSubmatch(dictStr); len(cm) > 1 {
				cID, _ := strconv.Atoi(cm[1])
				cRefs = append(cRefs, cID)
			}

			numContents := len(cRefs)
			resDict := inherited
			if rrm := reResRef.FindStringSubmatch(inherited); len(rrm) > 1 {
				rID, _ := strconv.Atoi(rrm[1])
				if rObj, ok := objMap[rID]; ok {
					resDict += " " + string(rObj.DictHeader)
				}
			}
			if xr := reXObjectRef.FindStringSubmatch(resDict); len(xr) > 1 {
				xID, _ := strconv.Atoi(xr[1])
				if xObj, ok := objMap[xID]; ok {
					resDict += " /XObject " + string(xObj.DictHeader)
				}
			}
			if xm := reXObjectDict.FindStringSubmatch(resDict); len(xm) > 1 {
				for _, xr := range reRef.FindAllStringSubmatch(xm[1], -1) {
					xID, _ := strconv.Atoi(xr[1])
					if xObj, ok := objMap[xID]; ok {
						xDict := string(xObj.DictHeader)
						if reSubtypeForm.MatchString(xDict) || bytes.Contains(xObj.StreamData, []byte("BT")) {
							cRefs = append(cRefs, xID)
						}
					}
				}
			}

			pages = append(pages, pdfPageTreeEntry{Num: len(pages) + 1, ContentRefs: cRefs, NumContents: numContents, Dict: dictStr,
				ObjID: nodeID, Res: inherited, ResOwner: inheritedOwner})
			return
		}

		if km := reKids.FindStringSubmatch(dictStr); len(km) > 1 {
			for _, r := range reRef.FindAllStringSubmatch(km[1], -1) {
				kidID, _ := strconv.Atoi(r[1])
				collectPages(kidID, inherited, inheritedOwner)
			}
		}
	}

	if pagesRootID > 0 {
		collectPages(pagesRootID, "", 0)
	}

	if len(pages) == 0 {
		var fallbackRefs []int
		for _, obj := range objects {
			if isContentStream(obj.DictHeader) && obj.HasStream && len(obj.StreamData) > 0 {
				fallbackRefs = append(fallbackRefs, obj.ID)
			}
		}
		if len(fallbackRefs) > 0 {
			pages = append(pages, pdfPageTreeEntry{Num: 1, ContentRefs: fallbackRefs, NumContents: len(fallbackRefs)})
		}
	}

	return pages
}

func extractRedactionBoxes(options map[string]interface{}) []domain.PDFRedactionBox {
	if options == nil {
		return nil
	}
	if boxes, ok := options["redaction_boxes"].([]domain.PDFRedactionBox); ok {
		return boxes
	}
	if rawList, ok := options["redaction_boxes"].([]interface{}); ok {
		var boxes []domain.PDFRedactionBox
		for _, item := range rawList {
			if b, ok := item.(domain.PDFRedactionBox); ok {
				boxes = append(boxes, b)
			} else if m, ok := item.(map[string]interface{}); ok {
				var box domain.PDFRedactionBox
				if p, ok := m["page"].(float64); ok {
					box.Page = int(p)
				} else if p, ok := m["page"].(int); ok {
					box.Page = p
				}
				if x, ok := m["x"].(float64); ok {
					box.X = x
				}
				if y, ok := m["y"].(float64); ok {
					box.Y = y
				}
				if w, ok := m["width"].(float64); ok {
					box.Width = w
				}
				if h, ok := m["height"].(float64); ok {
					box.Height = h
				}
				boxes = append(boxes, box)
			}
		}
		return boxes
	}
	return nil
}

func extractDisabledEntities(options map[string]interface{}) map[string]bool {
	if options == nil {
		return nil
	}
	res := make(map[string]bool)
	if list, ok := options["disabled_entities"].([]string); ok {
		for _, e := range list {
			res[strings.ToUpper(strings.TrimSpace(e))] = true
		}
	} else if rawList, ok := options["disabled_entities"].([]interface{}); ok {
		for _, item := range rawList {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				res[strings.ToUpper(strings.TrimSpace(s))] = true
			}
		}
	}
	return res
}

func extractCustomTerms(options map[string]interface{}) []string {
	if options == nil {
		return nil
	}
	var terms []string
	if raw, ok := options["redact_terms"].([]string); ok {
		terms = append(terms, raw...)
	} else if rawList, ok := options["redact_terms"].([]interface{}); ok {
		for _, item := range rawList {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				terms = append(terms, strings.TrimSpace(s))
			}
		}
	}

	// Also extract Text from redaction_boxes if present
	if boxes, ok := options["redaction_boxes"].([]domain.PDFRedactionBox); ok {
		for _, b := range boxes {
			if strings.TrimSpace(b.Text) != "" {
				terms = append(terms, strings.TrimSpace(b.Text))
			}
		}
	} else if rawList, ok := options["redaction_boxes"].([]interface{}); ok {
		for _, item := range rawList {
			if bMap, ok := item.(map[string]interface{}); ok {
				if txt, ok := bMap["text"].(string); ok && strings.TrimSpace(txt) != "" {
					terms = append(terms, strings.TrimSpace(txt))
				}
			}
		}
	}

	if len(terms) == 0 {
		return nil
	}

	unique := make(map[string]bool)
	var deduped []string
	for _, t := range terms {
		t = strings.TrimSpace(t)
		if t != "" && !unique[t] {
			unique[t] = true
			deduped = append(deduped, t)
		}
	}
	return deduped
}

func decodeText(raw []byte) string {
	// UTF-16BE BOM check
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		u16 := make([]uint16, (len(raw)-2)/2)
		for j := 0; j < len(u16); j++ {
			u16[j] = binary.BigEndian.Uint16(raw[2+j*2:])
		}
		return string(utf16.Decode(u16))
	}

	if utf8.Valid(raw) {
		return string(raw)
	}

	// Try Windows-1251
	if cp1251, err := charmap.Windows1251.NewDecoder().Bytes(raw); err == nil && utf8.Valid(cp1251) {
		return string(cp1251)
	}

	return string(raw)
}

func parseLiteralString(data []byte, start int) (raw []byte, decoded []byte, nextPos int) {
	depth := 1
	escaped := false
	var dec bytes.Buffer

	for i := start + 1; i < len(data); i++ {
		b := data[i]
		if escaped {
			escaped = false
			switch b {
			case 'n':
				dec.WriteByte('\n')
			case 'r':
				dec.WriteByte('\r')
			case 't':
				dec.WriteByte('\t')
			case 'b':
				dec.WriteByte('\b')
			case 'f':
				dec.WriteByte('\f')
			case '(', ')', '\\':
				dec.WriteByte(b)
			case '0', '1', '2', '3', '4', '5', '6', '7':
				// Octal escape \ooo
				octalVal := int(b - '0')
				if i+1 < len(data) && data[i+1] >= '0' && data[i+1] <= '7' {
					i++
					octalVal = octalVal*8 + int(data[i]-'0')
					if i+1 < len(data) && data[i+1] >= '0' && data[i+1] <= '7' {
						i++
						octalVal = octalVal*8 + int(data[i]-'0')
					}
				}
				dec.WriteByte(byte(octalVal))
			default:
				dec.WriteByte(b)
			}
			continue
		}

		if b == '\\' {
			escaped = true
			continue
		}

		if b == '(' {
			depth++
			dec.WriteByte(b)
		} else if b == ')' {
			depth--
			if depth == 0 {
				return data[start : i+1], dec.Bytes(), i + 1
			}
			dec.WriteByte(b)
		} else {
			dec.WriteByte(b)
		}
	}

	return data[start:], dec.Bytes(), len(data)
}

func parseHexString(data []byte, start int) (raw []byte, decoded []byte, nextPos int) {
	end := bytes.IndexByte(data[start:], '>')
	if end == -1 {
		return data[start:], nil, len(data)
	}
	hexBytes := data[start+1 : start+end]
	var cleaned []byte
	for _, b := range hexBytes {
		if !isWhitespace(b) {
			cleaned = append(cleaned, b)
		}
	}
	if len(cleaned)%2 != 0 {
		cleaned = append(cleaned, '0')
	}

	dec, _ := hex.DecodeString(string(cleaned))
	return data[start : start+end+1], dec, start + end + 1
}

func parseArray(data []byte, start int) (raw []byte, nextPos int) {
	depth := 1
	for i := start + 1; i < len(data); i++ {
		if data[i] == '[' {
			depth++
		} else if data[i] == ']' {
			depth--
			if depth == 0 {
				return data[start : i+1], i + 1
			}
		}
	}
	return data[start:], len(data)
}

func isWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' || b == 0
}

func isContentStream(dictHeader []byte) bool {
	if bytes.Contains(dictHeader, []byte("/Subtype /Image")) || bytes.Contains(dictHeader, []byte("/Subtype/Image")) {
		return false
	}
	if bytes.Contains(dictHeader, []byte("/Type /Font")) || bytes.Contains(dictHeader, []byte("/Type/Font")) {
		return false
	}
	if bytes.Contains(dictHeader, []byte("/Type /FontDescriptor")) || bytes.Contains(dictHeader, []byte("/Type/FontDescriptor")) {
		return false
	}
	if bytes.Contains(dictHeader, []byte("/FontFile")) || bytes.Contains(dictHeader, []byte("/Length1")) {
		return false
	}
	if bytes.Contains(dictHeader, []byte("/Type /CMap")) || bytes.Contains(dictHeader, []byte("/Type/CMap")) {
		return false
	}
	if bytes.Contains(dictHeader, []byte("/Type /Metadata")) || bytes.Contains(dictHeader, []byte("/Type/Metadata")) {
		return false
	}
	if bytes.Contains(dictHeader, []byte("/Type /XRef")) || bytes.Contains(dictHeader, []byte("/Type/XRef")) {
		return false
	}
	if bytes.Contains(dictHeader, []byte("/Type /ObjStm")) || bytes.Contains(dictHeader, []byte("/Type/ObjStm")) {
		return false
	}
	return true
}

func updateStreamLength(dictHeader []byte, newLen int) []byte {
	reLen := regexp.MustCompile(`(?s)/Length\s+(\d+|\d+\s+\d+\s+R)`)
	newLenStr := fmt.Sprintf("/Length %d", newLen)
	if reLen.Match(dictHeader) {
		return reLen.ReplaceAll(dictHeader, []byte(newLenStr))
	}
	// If /Length is missing, inject it right before >>
	idx := bytes.LastIndex(dictHeader, []byte(">>"))
	if idx != -1 {
		var b bytes.Buffer
		b.Write(dictHeader[:idx])
		b.WriteString(" " + newLenStr + " ")
		b.Write(dictHeader[idx:])
		return b.Bytes()
	}
	return dictHeader
}

// parsePDF scans indirect objects and trailer from a PDF byte slice.
func parsePDF(data []byte) ([]pdfObject, string, error) {
	var objects []pdfObject
	idxByID := make(map[int]int)
	rootRef := ""

	// Find trailer /Root if present
	trailerIdx := bytes.LastIndex(data, []byte("trailer"))
	if trailerIdx != -1 {
		trailerBlock := string(data[trailerIdx:])
		reRoot := regexp.MustCompile(`/Root\s+(\d+\s+\d+\s+R)`)
		if m := reRoot.FindStringSubmatch(trailerBlock); len(m) > 1 {
			rootRef = m[1]
		}
	}

	reObjHeader := regexp.MustCompile(`(\d+)\s+(\d+)\s+obj\b`)
	locs := reObjHeader.FindAllIndex(data, -1)
	if len(locs) == 0 {
		return nil, "", errors.New("no PDF objects found")
	}

	for i := 0; i < len(locs); i++ {
		start := locs[i][0]
		headerMatch := reObjHeader.FindSubmatch(data[start:locs[i][1]])
		id, _ := strconv.Atoi(string(headerMatch[1]))
		gen, _ := strconv.Atoi(string(headerMatch[2]))

		// Scan end of object
		var objEnd int
		if i+1 < len(locs) {
			objEnd = locs[i+1][0]
		} else {
			objEnd = len(data)
		}

		objBytes := data[start:objEnd]
		endObjIdx := bytes.Index(objBytes, []byte("endobj"))
		if endObjIdx != -1 {
			objBytes = objBytes[:endObjIdx+len("endobj")]
		}

		// Check for stream
		streamTag := []byte("stream")
		sPos := bytes.Index(objBytes, streamTag)

		var parsed pdfObject
		if sPos == -1 {
			// Non-stream object
			headerPart := objBytes[len(headerMatch[0]):]
			if idx := bytes.Index(headerPart, []byte("endobj")); idx != -1 {
				headerPart = headerPart[:idx]
			}
			parsed = pdfObject{
				ID:         id,
				Gen:        gen,
				DictHeader: bytes.TrimSpace(headerPart),
				HasStream:  false,
			}
		} else {
			dictPart := objBytes[len(headerMatch[0]):sPos]
			streamStart := sPos + len(streamTag)
			if streamStart < len(objBytes) && objBytes[streamStart] == '\r' {
				streamStart++
			}
			if streamStart < len(objBytes) && objBytes[streamStart] == '\n' {
				streamStart++
			}

			var streamData []byte
			reLen := regexp.MustCompile(`/Length\s+(\d+)`)
			if m := reLen.FindSubmatch(dictPart); len(m) > 1 {
				if length, err := strconv.Atoi(string(m[1])); err == nil && length >= 0 && streamStart+length <= len(objBytes) {
					streamData = objBytes[streamStart : streamStart+length]
				}
			}

			if streamData == nil {
				endstreamTag := []byte("endstream")
				ePos := bytes.Index(objBytes[streamStart:], endstreamTag)
				if ePos != -1 {
					rawEnd := streamStart + ePos
					// PDF spec §7.3.8: strip at most one EOL sequence immediately preceding endstream
					if rawEnd > streamStart && objBytes[rawEnd-1] == '\n' {
						rawEnd--
						if rawEnd > streamStart && objBytes[rawEnd-1] == '\r' {
							rawEnd--
						}
					} else if rawEnd > streamStart && objBytes[rawEnd-1] == '\r' {
						rawEnd--
					}
					streamData = objBytes[streamStart:rawEnd]
				} else {
					streamData = objBytes[streamStart:]
				}
			}

			compressed := bytes.Contains(dictPart, []byte("/FlateDecode"))

			parsed = pdfObject{
				ID:         id,
				Gen:        gen,
				DictHeader: bytes.TrimSpace(dictPart),
				StreamData: streamData,
				HasStream:  true,
				Compressed: compressed,
			}
		}
		if prevIdx, exists := idxByID[id]; exists {
			objects[prevIdx] = parsed
		} else {
			idxByID[id] = len(objects)
			objects = append(objects, parsed)
		}
	}

	if freed := parseXrefFreedIDs(data); len(freed) > 0 {
		filtered := objects[:0]
		for _, obj := range objects {
			if !freed[obj.ID] {
				filtered = append(filtered, obj)
			}
		}
		objects = filtered
	}

	// Fallback for rootRef: search parsed objects for /Type /Catalog
	if rootRef == "" {
		for _, obj := range objects {
			if bytes.Contains(obj.DictHeader, []byte("/Type /Catalog")) || bytes.Contains(obj.DictHeader, []byte("/Type/Catalog")) {
				rootRef = fmt.Sprintf("%d %d R", obj.ID, obj.Gen)
				break
			}
		}
		if rootRef == "" {
			rootRef = "1 0 R"
		}
	}

	return objects, rootRef, nil
}

// parseXrefFreedIDs scans classic PDF xref tables in order and returns object IDs
// whose latest state is freed ('f').
func parseXrefFreedIDs(data []byte) map[int]bool {
	freed := make(map[int]bool)
	reXrefHeader := regexp.MustCompile(`(?m)^xref\s*$`)
	reSubHeader := regexp.MustCompile(`^(\d+)\s+(\d+)$`)
	reEntry := regexp.MustCompile(`^\d{10}\s+\d{5}\s+([fn])\b`)

	for _, loc := range reXrefHeader.FindAllIndex(data, -1) {
		rest := string(data[loc[1]:])
		lines := strings.Split(rest, "\n")
		curID := 0
		remaining := 0
		for _, rawLine := range lines {
			line := strings.TrimSpace(rawLine)
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "trailer") || strings.HasPrefix(line, "startxref") || strings.HasPrefix(line, "%%EOF") {
				break
			}
			if remaining == 0 {
				if m := reSubHeader.FindStringSubmatch(line); len(m) == 3 {
					startID, err1 := strconv.Atoi(m[1])
					count, err2 := strconv.Atoi(m[2])
					if err1 == nil && err2 == nil && count >= 0 {
						curID = startID
						remaining = count
						continue
					}
				}
				break
			}
			if m := reEntry.FindStringSubmatch(line); len(m) == 2 {
				if curID > 0 {
					freed[curID] = m[1] == "f"
				}
				curID++
				remaining--
				continue
			}
			break
		}
	}
	return freed
}

// writePDF generates a valid PDF conforming to the PDF specification with an
// updated cross-reference table and trailer.
func writePDF(w io.Writer, objects []pdfObject, rootRef string) error {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")

	// Sort objects by ID
	sort.SliceStable(objects, func(i, j int) bool {
		return objects[i].ID < objects[j].ID
	})

	maxID := 0
	offsets := make(map[int]int)
	gens := make(map[int]int)

	for _, obj := range objects {
		if obj.ID > maxID {
			maxID = obj.ID
		}
		offsets[obj.ID] = buf.Len()
		gens[obj.ID] = obj.Gen

		fmt.Fprintf(&buf, "%d %d obj\n", obj.ID, obj.Gen)
		if len(obj.DictHeader) > 0 {
			buf.Write(obj.DictHeader)
			buf.WriteString("\n")
		}
		if obj.HasStream {
			buf.WriteString("stream\n")
			buf.Write(obj.StreamData)
			buf.WriteString("\nendstream\n")
		}
		buf.WriteString("endobj\n")
	}

	startXref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", maxID+1)
	buf.WriteString("0000000000 65535 f \n")

	for id := 1; id <= maxID; id++ {
		if offset, ok := offsets[id]; ok {
			fmt.Fprintf(&buf, "%010d %05d n \n", offset, gens[id])
		} else {
			buf.WriteString("0000000000 65535 f \n")
		}
	}

	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root %s >>\nstartxref\n%d\n%%%%EOF\n", maxID+1, rootRef, startXref)

	_, err := w.Write(buf.Bytes())
	return err
}

const (
	maxPDFStreamDecompressed = 64 * 1024 * 1024 // 64 MB per stream
	maxCMapRangeSpan         = 65536
)

type pdfCMap struct {
	mapping   map[uint32]string
	codeBytes int
}

func parseCMapStream(data []byte) *pdfCMap {
	cmap := &pdfCMap{
		mapping:   make(map[uint32]string),
		codeBytes: 2,
	}

	reCodeSpace := regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	csIdx := bytes.Index(data, []byte("begincodespacerange"))
	if csIdx != -1 {
		csEnd := bytes.Index(data[csIdx:], []byte("endcodespacerange"))
		if csEnd != -1 {
			csBlock := data[csIdx : csIdx+csEnd]
			if m := reCodeSpace.FindSubmatch(csBlock); len(m) > 1 {
				cmap.codeBytes = len(m[1]) / 2
				if cmap.codeBytes <= 0 {
					cmap.codeBytes = 2
				}
			}
		}
	}

	reBfCharSection := regexp.MustCompile(`(?s)\d+\s+beginbfchar\s+(.*?)\s+endbfchar`)
	for _, m := range reBfCharSection.FindAllSubmatch(data, -1) {
		lines := strings.Split(string(m[1]), "\n")
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			rePairs := regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
			for _, p := range rePairs.FindAllStringSubmatch(line, -1) {
				srcHex := p[1]
				dstHex := p[2]
				srcVal, err := strconv.ParseUint(srcHex, 16, 32)
				if err == nil {
					cmap.mapping[uint32(srcVal)] = decodeHexUTF16(dstHex)
				}
			}
		}
	}

	reBfRangeSection := regexp.MustCompile(`(?s)\d+\s+beginbfrange\s+(.*?)\s+endbfrange`)
	for _, m := range reBfRangeSection.FindAllSubmatch(data, -1) {
		lines := strings.Split(string(m[1]), "\n")
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.Contains(line, "[") {
				reArr := regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*\[(.*?)\]`)
				if arrMatch := reArr.FindStringSubmatch(line); len(arrMatch) > 3 {
					startVal, err1 := strconv.ParseUint(arrMatch[1], 16, 32)
					endVal, err2 := strconv.ParseUint(arrMatch[2], 16, 32)
					if err1 == nil && err2 == nil && endVal >= startVal {
						reHex := regexp.MustCompile(`<([0-9A-Fa-f]+)>`)
						dstMatches := reHex.FindAllStringSubmatch(arrMatch[3], -1)
						for i, dm := range dstMatches {
							srcCode := uint32(startVal) + uint32(i)
							if srcCode <= uint32(endVal) {
								cmap.mapping[srcCode] = decodeHexUTF16(dm[1])
							}
						}
					}
				}
				continue
			}

			reRange := regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
			if rMatch := reRange.FindStringSubmatch(line); len(rMatch) > 3 {
				startVal, err1 := strconv.ParseUint(rMatch[1], 16, 32)
				endVal, err2 := strconv.ParseUint(rMatch[2], 16, 32)
				dstStartVal, err3 := strconv.ParseUint(rMatch[3], 16, 32)
				if err1 == nil && err2 == nil && err3 == nil && endVal >= startVal && endVal-startVal < maxCMapRangeSpan {
					count := int(endVal - startVal)
					for i := 0; i <= count; i++ {
						srcCode := uint32(startVal) + uint32(i)
						dstCode := uint32(dstStartVal) + uint32(i)
						cmap.mapping[srcCode] = string(utf16.Decode([]uint16{uint16(dstCode)}))
					}
				}
			}
		}
	}

	return cmap
}

func decodeHexUTF16(hexStr string) string {
	if len(hexStr)%2 != 0 {
		hexStr = "0" + hexStr
	}
	raw, err := hex.DecodeString(hexStr)
	if err != nil || len(raw) == 0 {
		return ""
	}
	if len(raw)%2 != 0 {
		raw = append([]byte{0}, raw...)
	}
	u16s := make([]uint16, len(raw)/2)
	for i := 0; i < len(u16s); i++ {
		u16s[i] = binary.BigEndian.Uint16(raw[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16s))
}

func (cm *pdfCMap) decodeHex(hexStr string) string {
	if cm == nil || len(cm.mapping) == 0 {
		return decodeHexUTF16(hexStr)
	}
	var sb strings.Builder
	step := cm.codeBytes * 2
	if step <= 0 {
		step = 4
	}
	for i := 0; i+step <= len(hexStr); i += step {
		chunk := hexStr[i : i+step]
		code, err := strconv.ParseUint(chunk, 16, 32)
		if err == nil {
			if s, ok := cm.mapping[uint32(code)]; ok {
				sb.WriteString(s)
			} else {
				if code == 3 || code == 32 {
					sb.WriteString(" ")
				}
			}
		}
	}
	return sb.String()
}

func extractFontCMaps(objMap map[int]*pdfObject) (map[string]*pdfCMap, *pdfCMap) {
	fontCMaps, defaultCMap, _ := extractFontCMapsChecked(objMap)
	return fontCMaps, defaultCMap
}

func extractFontCMapsChecked(objMap map[int]*pdfObject) (map[string]*pdfCMap, *pdfCMap, error) {
	cmaps := make(map[int]*pdfCMap)
	for id, obj := range objMap {
		if !obj.HasStream || len(obj.StreamData) == 0 {
			continue
		}
		streamData := obj.StreamData
		if obj.Compressed {
			zr, err := zlib.NewReader(bytes.NewReader(streamData))
			if err == nil {
				decomp, readErr := io.ReadAll(io.LimitReader(zr, maxPDFStreamDecompressed+1))
				_ = zr.Close()
				if readErr == nil {
					if len(decomp) > maxPDFStreamDecompressed {
						return nil, nil, errPDFStreamTooLarge
					}
					streamData = decomp
				}
			}
		}
		if bytes.Contains(streamData, []byte("begincmap")) {
			cmaps[id] = parseCMapStream(streamData)
		}
	}

	fontCMaps := make(map[string]*pdfCMap)
	reFontInRes := regexp.MustCompile(`/([A-Za-z0-9_-]+)\s+(\d+)\s+0\s+R`)
	reFontDict := regexp.MustCompile(`(?s)/Font\s*<<([^>]*)>>`)
	reToUnicode := regexp.MustCompile(`/ToUnicode\s+(\d+)\s+0\s+R`)

	for _, obj := range objMap {
		if fm := reFontDict.FindStringSubmatch(string(obj.DictHeader)); len(fm) > 1 {
			for _, item := range reFontInRes.FindAllStringSubmatch(fm[1], -1) {
				fontName := item[1]
				fontObjID, _ := strconv.Atoi(item[2])
				if fObj, ok := objMap[fontObjID]; ok {
					if tuMatch := reToUnicode.FindStringSubmatch(string(fObj.DictHeader)); len(tuMatch) > 1 {
						tuID, _ := strconv.Atoi(tuMatch[1])
						if cm, ok := cmaps[tuID]; ok {
							fontCMaps[fontName] = cm
						}
					}
				}
			}
		}
	}

	var defaultCMap *pdfCMap
	for _, cm := range cmaps {
		defaultCMap = cm
		break
	}

	return fontCMaps, defaultCMap, nil
}

func decodePDFString(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		u16 := make([]uint16, (len(raw)-2)/2)
		for j := 0; j < len(u16); j++ {
			u16[j] = binary.BigEndian.Uint16(raw[2+j*2:])
		}
		return string(utf16.Decode(u16))
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	hasHighBytes := false
	for _, b := range raw {
		if b >= 0x80 {
			hasHighBytes = true
			break
		}
	}
	if hasHighBytes {
		if cp1251, err := charmap.Windows1251.NewDecoder().Bytes(raw); err == nil && utf8.Valid(cp1251) {
			return string(cp1251)
		}
	}
	return string(raw)
}

// maxExtractedPDFText caps the text extracted from one PDF for inspection.
const maxExtractedPDFText = 10 * 1024 * 1024 // 10 MB

// PDFPageText is the text of one PDF page. Page 0 holds text from content
// streams that no page references.
type PDFPageText struct {
	Page int
	Text string
}

// ExtractPDFPageTexts extracts text page by page, in page order, with CMap decoding.
func ExtractPDFPageTexts(pdfBytes []byte) ([]PDFPageText, error) {
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		return nil, errors.New("invalid PDF: missing %PDF- header")
	}

	objects, _, err := parsePDF(pdfBytes)
	if err != nil {
		return nil, err
	}

	objMap := make(map[int]*pdfObject, len(objects))
	for i := range objects {
		objMap[objects[i].ID] = &objects[i]
	}
	fontCMaps, defaultCMap := extractFontCMaps(objMap)

	var pages []PDFPageText
	total := 0
	used := make(map[int]bool)
	for _, p := range getPDFPageTree(pdfBytes, objMap, objects) {
		var sb strings.Builder
		for _, id := range p.ContentRefs {
			obj, ok := objMap[id]
			if !ok || used[id] || total+sb.Len() >= maxExtractedPDFText {
				continue
			}
			used[id] = true
			appendContentStreamText(&sb, obj, fontCMaps, defaultCMap)
		}
		total += sb.Len()
		pages = append(pages, PDFPageText{Page: p.Num, Text: strings.TrimSpace(sb.String())})
	}

	var orphan strings.Builder
	for i := range objects {
		if used[objects[i].ID] || total+orphan.Len() >= maxExtractedPDFText {
			continue
		}
		appendContentStreamText(&orphan, &objects[i], fontCMaps, defaultCMap)
	}
	if text := strings.TrimSpace(orphan.String()); text != "" {
		pages = append(pages, PDFPageText{Page: 0, Text: text})
	}

	return pages, nil
}

// decodeLiteralWithFont decodes a literal string shown with a font. Simple
// TrueType subsets (macOS cupsfilter, Quartz) store Cyrillic as single-byte
// codes of the subset; their /ToUnicode CMap is the only way to read them.
func decodeLiteralWithFont(raw []byte, fontCMap *pdfCMap) string {
	if fontCMap != nil && len(fontCMap.mapping) > 0 && len(raw) > 0 {
		if txt := fontCMap.decodeHex(hex.EncodeToString(raw)); txt != "" {
			return txt
		}
	}
	return decodeText(raw)
}

// appendContentStreamText decodes the text-showing operators of one content
// stream into sb, separating strings with spaces and ending with a newline.
func appendContentStreamText(sb *strings.Builder, obj *pdfObject, fontCMaps map[string]*pdfCMap, defaultCMap *pdfCMap) {
	if !obj.HasStream || len(obj.StreamData) == 0 || !isContentStream(obj.DictHeader) {
		return
	}

	streamData := obj.StreamData
	if obj.Compressed {
		zr, err := zlib.NewReader(bytes.NewReader(obj.StreamData))
		if err == nil {
			decomp, readErr := io.ReadAll(io.LimitReader(zr, 20*1024*1024))
			_ = zr.Close()
			if readErr == nil {
				streamData = decomp
			}
		}
	}

	// ToUnicode CMaps are streams too; their hex pairs are not page text.
	if bytes.Contains(streamData, []byte("begincmap")) {
		return
	}

	// Consecutive text-showing operators continue at the current text position,
	// so a word split across fonts ("г" + "." in cupsfilter output) stays whole.
	// A separator goes in only where the text position moves or a text object ends.
	needSep := false
	emit := func(txt string) {
		if txt == "" {
			return
		}
		if needSep && sb.Len() > 0 {
			sb.WriteString(" ")
		}
		needSep = false
		sb.WriteString(txt)
	}

	currentFont := ""
	i := 0
	n := len(streamData)
	for i < n {
		b := streamData[i]
		if b == '/' {
			end := i + 1
			for end < n && !isWhitespace(streamData[end]) && streamData[end] != '/' && streamData[end] != '[' && streamData[end] != '(' {
				end++
			}
			name := string(streamData[i+1 : end])
			look := end
			for look < n && (isWhitespace(streamData[look]) || (streamData[look] >= '0' && streamData[look] <= '9') || streamData[look] == '.') {
				look++
			}
			if look+2 <= n && streamData[look] == 'T' && streamData[look+1] == 'f' {
				currentFont = name
			}
			i = end
			continue
		}

		if b == '(' {
			_, decoded, next := parseLiteralString(streamData, i)
			emit(decodeLiteralWithFont(decoded, fontCMaps[currentFont]))
			i = next
			continue
		}

		if b == '<' {
			if i+1 < n && streamData[i+1] == '<' {
				i += 2
				continue
			}
			rawHex, decoded, next := parseHexString(streamData, i)
			activeCMap := defaultCMap
			if cm, ok := fontCMaps[currentFont]; ok && cm != nil {
				activeCMap = cm
			}
			if activeCMap != nil && len(rawHex) >= 2 {
				hexStr := string(rawHex[1 : len(rawHex)-1])
				emit(activeCMap.decodeHex(hexStr))
			} else {
				emit(decodePDFString(decoded))
			}
			i = next
			continue
		}

		if b == '[' {
			rawArr, next := parseArray(streamData, i)
			activeCMap := defaultCMap
			if cm, ok := fontCMaps[currentFont]; ok && cm != nil {
				activeCMap = cm
			}
			var arrText strings.Builder
			arrIdx := 0
			arrLen := len(rawArr)
			for arrIdx < arrLen {
				ab := rawArr[arrIdx]
				if ab == '(' {
					_, d, nxt := parseLiteralString(rawArr, arrIdx)
					arrText.WriteString(decodeLiteralWithFont(d, fontCMaps[currentFont]))
					arrIdx = nxt
				} else if ab == '<' {
					if arrIdx+1 < arrLen && rawArr[arrIdx+1] == '<' {
						arrIdx += 2
						continue
					}
					rHex, d, nxt := parseHexString(rawArr, arrIdx)
					if activeCMap != nil && len(rHex) >= 2 {
						arrText.WriteString(activeCMap.decodeHex(string(rHex[1 : len(rHex)-1])))
					} else {
						arrText.WriteString(decodePDFString(d))
					}
					arrIdx = nxt
				} else {
					arrIdx++
				}
			}
			emit(arrText.String())
			i = next
			continue
		}

		if isPDFOperatorStart(streamData, i) {
			end := i + 1
			for end < n && !isWhitespace(streamData[end]) && !isPDFDelimiter(streamData[end]) {
				end++
			}
			switch string(streamData[i:end]) {
			case "Td", "TD", "Tm", "T*", "BT", "ET", "'", "\"":
				needSep = true
			}
			i = end
			continue
		}

		i++
	}
	sb.WriteString("\n")
}

// isPDFOperatorStart reports whether an operator token (Td, ET, T*, ', ...) starts at i.
func isPDFOperatorStart(data []byte, i int) bool {
	b := data[i]
	if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '*' || b == '\'' || b == '"') {
		return false
	}
	return i == 0 || isWhitespace(data[i-1]) || isPDFDelimiter(data[i-1])
}

func isPDFDelimiter(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}
