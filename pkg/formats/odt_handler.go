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
	"unicode/utf8"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// ODTHandler handles inspection and anonymization of OpenDocument Text (.odt) documents.
type ODTHandler struct {
	Anon *anonymizer.Anonymizer
}

// NewODTHandler creates a new ODTHandler with the given Anonymizer.
func NewODTHandler(anon *anonymizer.Anonymizer) *ODTHandler {
	return &ODTHandler{Anon: anon}
}

// SupportedExtensions returns file extensions supported by this handler.
func (h *ODTHandler) SupportedExtensions() []string {
	return []string{".odt"}
}

// isODTTextXML returns true for XML files in an ODT package containing text content.
func isODTTextXML(name string) bool {
	return name == "content.xml" || name == "styles.xml"
}

type odtTextNode struct {
	startOffset int64
	endOffset   int64
	text        string
	isElement   bool
}

type odtParagraph struct {
	nodes     []odtTextNode
	isHeading bool
	// split: an earlier part of this paragraph went out as a segment of its own,
	// see splitODTParagraph.
	split bool
}

type odtCell struct {
	paragraphs []odtParagraph
}

type odtRow struct {
	cells    []odtCell
	isHeader bool
}

type odtTable struct {
	rows []odtRow
}

type odtBlockType int

const (
	odtBlockTypeParagraph odtBlockType = iota
	odtBlockTypeHeading
	odtBlockTypeTable
)

type odtBlock struct {
	blockType odtBlockType
	paragraph odtParagraph
	table     odtTable
}

var (
	maxODTSpaceRepeat    = 4096
	maxODTExpandedSpaces = 1024 * 1024 // 1 MiB total expanded spaces per ODT XML
)

// parseODTXML parses an ODT XML file (content.xml or styles.xml) and extracts document blocks
// (paragraphs and tables) along with their inner character data nodes and byte offsets.
func parseODTXML(data []byte) ([]odtBlock, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var blocks []odtBlock
	var curPara *odtParagraph
	inParaDepth := 0
	inHeaderRowsDepth := 0
	expandedSpaces := 0

	tblDepth := 0
	trDepth := 0
	tcDepth := 0
	// authorText counts open author elements of annotations (dc:creator, dc:date,
	// initials): their text is metadata, not paragraph text.
	authorText := 0

	var curTable odtTable
	var curRow odtRow
	var curCell odtCell

	// Text nested in a paragraph — a text box (draw:text-box) or the title and description
	// of a frame (svg:title, svg:desc) — becomes a paragraph of its own. Glued to the outer
	// text, a match could run across the boundary ("страницыПетров") and leave part of a
	// name open, or a replacement could be spread over the wrong nodes.
	type outerPara struct {
		para  *odtParagraph
		depth int
	}
	var outer []outerPara

	emitParagraph := func() {
		p := *curPara
		if tblDepth > 0 && tcDepth > 0 {
			curCell.paragraphs = append(curCell.paragraphs, p)
		} else {
			bType := odtBlockTypeParagraph
			if p.isHeading {
				bType = odtBlockTypeHeading
			} else if tblDepth == 0 {
				var sb strings.Builder
				for _, n := range p.nodes {
					sb.WriteString(n.text)
				}
				if isDocxHeadingText(strings.TrimSpace(sb.String())) {
					bType = odtBlockTypeHeading
				}
			}
			blocks = append(blocks, odtBlock{
				blockType: bType,
				paragraph: p,
			})
		}
	}

	for {
		startOffset := dec.InputOffset()
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("xml decode error: %w", err)
		}
		endOffset := dec.InputOffset()

		switch t := tok.(type) {
		case xml.StartElement:
			if inParaDepth > 0 && isODFAuthorElement(t.Name) {
				authorText++
			}
			if t.Name.Local == "table-header-rows" {
				inHeaderRowsDepth++
			} else if t.Name.Local == "table" {
				if tblDepth == 0 {
					curTable = odtTable{}
				}
				tblDepth++
			} else if t.Name.Local == "table-row" {
				if tblDepth > 0 && trDepth == 0 {
					curRow = odtRow{isHeader: inHeaderRowsDepth > 0}
				}
				trDepth++
			} else if t.Name.Local == "table-cell" {
				if tblDepth > 0 && trDepth > 0 && tcDepth == 0 {
					curCell = odtCell{}
				}
				tcDepth++
			} else if (t.Name.Local == "p" || t.Name.Local == "h") && (t.Name.Space == "urn:oasis:names:tc:opendocument:xmlns:text:1.0" || strings.HasPrefix(t.Name.Space, "http") || t.Name.Space == "" || t.Name.Space == "text") {
				if inParaDepth > 0 {
					curPara = splitODTParagraph(curPara, emitParagraph)
					outer = append(outer, outerPara{curPara, inParaDepth})
					inParaDepth = 0
				}
				curPara = &odtParagraph{isHeading: (t.Name.Local == "h")}
				inParaDepth++
			} else if inParaDepth > 0 && authorText == 0 && isODFFrameText(t.Name) {
				curPara = splitODTParagraph(curPara, emitParagraph)
				outer = append(outer, outerPara{curPara, inParaDepth})
				curPara = &odtParagraph{}
				inParaDepth = 1
			} else if inParaDepth > 0 && (t.Name.Local == "line-break" || t.Name.Local == "tab" || t.Name.Local == "s") {
				textVal := "\n"
				if t.Name.Local == "tab" {
					textVal = "\t"
				} else if t.Name.Local == "s" {
					count := 1
					for _, attr := range t.Attr {
						if attr.Name.Local == "c" {
							if c, err := strconv.Atoi(attr.Value); err == nil && c > 0 {
								count = c
							}
						}
					}
					if count > maxODTSpaceRepeat || expandedSpaces+count > maxODTExpandedSpaces {
						return nil, fmt.Errorf("odt text:s space expansion exceeds allowed limit (%d)", count)
					}
					expandedSpaces += count
					textVal = strings.Repeat(" ", count)
				}
				if curPara != nil {
					curPara.nodes = append(curPara.nodes, odtTextNode{
						startOffset: startOffset,
						endOffset:   endOffset,
						text:        textVal,
						isElement:   true,
					})
				}
				inParaDepth++
			} else if inParaDepth > 0 {
				inParaDepth++
			}

		case xml.EndElement:
			if authorText > 0 && isODFAuthorElement(t.Name) {
				authorText--
			}
			if inParaDepth > 0 {
				inParaDepth--
				if inParaDepth == 0 && curPara != nil {
					// A paragraph whose text all went to earlier segments adds nothing.
					if !curPara.split || len(curPara.nodes) > 0 {
						emitParagraph()
					}
					curPara = nil
					if n := len(outer); n > 0 {
						curPara, inParaDepth = outer[n-1].para, outer[n-1].depth
						outer = outer[:n-1]
					}
				}
			} else if t.Name.Local == "table-header-rows" {
				inHeaderRowsDepth--
			} else if t.Name.Local == "table-cell" {
				tcDepth--
				if tcDepth == 0 && tblDepth > 0 && trDepth > 0 {
					curRow.cells = append(curRow.cells, curCell)
					curCell = odtCell{}
				}
			} else if t.Name.Local == "table-row" {
				trDepth--
				if trDepth == 0 && tblDepth > 0 {
					curTable.rows = append(curTable.rows, curRow)
					curRow = odtRow{}
				}
			} else if t.Name.Local == "table" {
				tblDepth--
				if tblDepth == 0 {
					blocks = append(blocks, odtBlock{
						blockType: odtBlockTypeTable,
						table:     curTable,
					})
					curTable = odtTable{}
				}
			}

		case xml.CharData:
			if inParaDepth > 0 && curPara != nil && authorText == 0 {
				textVal := string(t)
				curPara.nodes = append(curPara.nodes, odtTextNode{
					startOffset: startOffset,
					endOffset:   endOffset,
					text:        textVal,
				})
			}
		}
	}

	return blocks, nil
}

func extractODTParagraphsFromBlocks(blocks []odtBlock) []odtParagraph {
	var paras []odtParagraph
	for _, b := range blocks {
		if b.blockType == odtBlockTypeParagraph || b.blockType == odtBlockTypeHeading {
			paras = append(paras, b.paragraph)
		} else if b.blockType == odtBlockTypeTable {
			for _, row := range b.table.rows {
				for _, cell := range row.cells {
					paras = append(paras, cell.paragraphs...)
				}
			}
		}
	}
	return paras
}

type odtParsedPart struct {
	name   string
	data   []byte
	blocks []odtBlock
	paras  []odtParagraph
}

func loadODTParts(ctx context.Context, files []*zip.File, keepData bool) ([]odtParsedPart, error) {
	parts := make([]odtParsedPart, 0, len(files))
	remainingXML := maxArchiveTotalXMLBytes
	for _, f := range files {
		if ctx != nil {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			default:
			}
		}
		if !isODTTextXML(f.Name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("failed to open %s: %w", f.Name, err)
		}
		data, err := readLimitedWithBudget(rc, maxArchiveEntryBytes, &remainingXML, f.Name)
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", f.Name, err)
		}
		blocks, err := parseODTXML(data)
		if err != nil {
			return nil, fmt.Errorf("failed to parse %s: %w", f.Name, err)
		}
		paras := extractODTParagraphsFromBlocks(blocks)
		var storedData []byte
		if keepData {
			storedData = data
		}
		parts = append(parts, odtParsedPart{
			name:   f.Name,
			data:   storedData,
			blocks: blocks,
			paras:  paras,
		})
	}
	return parts, nil
}

func buildODTPersonIndex(parts []odtParsedPart) *detector.PersonIndex {
	idx := detector.NewPersonIndex()
	var buf strings.Builder
	for _, part := range parts {
		for _, p := range part.paras {
			if len(p.nodes) == 0 {
				continue
			}
			buf.Reset()
			for _, n := range p.nodes {
				buf.WriteString(n.text)
			}
			idx.AddText(buf.String())
		}
	}
	return idx
}

// Inspect reads an ODT document from r and returns paragraph count, detected entity counts, preview snippets, paragraph previews, and full document blocks.
func (h *ODTHandler) Inspect(r io.ReaderAt, size int64) (int, []EntityCount, []DocxTextSnippet, []TextParagraphPreview, []TextDocumentBlock, error) {
	if r == nil {
		return 0, nil, nil, nil, nil, errors.New("reader cannot be nil")
	}
	if size <= 0 {
		return 0, nil, nil, nil, nil, errors.New("invalid file size")
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return 0, nil, nil, nil, nil, fmt.Errorf("failed to open odt zip: %w", err)
	}

	totalParagraphs := 0
	entityTypeCounts := make(map[string]int)
	var snippets []DocxTextSnippet
	seenSnippets := make(map[string]bool)
	var paragraphPreviews []TextParagraphPreview
	var documentBlocks []TextDocumentBlock
	ts := anonymizer.NewTokenSession("")

	parts, err := loadODTParts(context.Background(), zr.File, false)
	if err != nil {
		return 0, nil, nil, nil, nil, err
	}
	personIdx := buildODTPersonIndex(parts)

	for _, part := range parts {
		blocks := part.blocks
		totalParagraphs += len(part.paras)

		isMainBody := (part.name == "content.xml")

		for _, b := range blocks {
			if b.blockType == odtBlockTypeParagraph || b.blockType == odtBlockTypeHeading {
				if len(b.paragraph.nodes) == 0 {
					continue
				}

				var paraTextBuf strings.Builder
				for _, n := range b.paragraph.nodes {
					paraTextBuf.WriteString(n.text)
				}
				pStr := paraTextBuf.String()
				trimmedP := strings.TrimSpace(pStr)
				if trimmedP == "" {
					continue
				}

				matches := findDocxSensitiveMatches(pStr, personIdx)
				for _, m := range matches {
					entityTypeCounts[m.entityType]++

					if len(snippets) < 20 && !seenSnippets[m.value] {
						seenSnippets[m.value] = true
						tok := ts.GenerateToken(TokenTypeForMatch(m.entityType, m.value), m.value)
						snippets = append(snippets, DocxTextSnippet{
							Original:   m.value,
							Anonymized: tok,
							Type:       m.entityType,
						})
					}
				}

				if isMainBody {
					segments := buildParagraphSegments(pStr, matches, ts)

					paragraphPreviews = append(paragraphPreviews, TextParagraphPreview{
						Index:    len(paragraphPreviews) + 1,
						Segments: segments,
					})

					blockType := "paragraph"
					if b.blockType == odtBlockTypeHeading {
						blockType = "heading"
					}

					documentBlocks = append(documentBlocks, TextDocumentBlock{
						Type:     blockType,
						Index:    len(documentBlocks) + 1,
						Segments: segments,
					})
				}
			} else if b.blockType == odtBlockTypeTable {
				var rowPreviews []TextTableRowPreview
				for _, r := range b.table.rows {
					var cellPreviews []TextTableCellPreview
					for _, c := range r.cells {
						var cellText strings.Builder
						for pIdx, cp := range c.paragraphs {
							if pIdx > 0 {
								cellText.WriteString("\n")
							}
							for _, n := range cp.nodes {
								cellText.WriteString(n.text)
							}
						}
						cStr := cellText.String()
						matches := findDocxSensitiveMatches(cStr, personIdx)
						for _, m := range matches {
							entityTypeCounts[m.entityType]++

							if len(snippets) < 20 && !seenSnippets[m.value] {
								seenSnippets[m.value] = true
								tok := ts.GenerateToken(TokenTypeForMatch(m.entityType, m.value), m.value)
								snippets = append(snippets, DocxTextSnippet{
									Original:   m.value,
									Anonymized: tok,
									Type:       m.entityType,
								})
							}
						}

						if isMainBody {
							var segments []TextParagraphSegment
							if strings.TrimSpace(cStr) == "" {
								segments = []TextParagraphSegment{{Text: cStr, IsEntity: false}}
							} else {
								segments = buildParagraphSegments(cStr, matches, ts)
								paragraphPreviews = append(paragraphPreviews, TextParagraphPreview{
									Index:    len(paragraphPreviews) + 1,
									Segments: segments,
								})
							}

							cellPreviews = append(cellPreviews, TextTableCellPreview{
								Segments: segments,
							})
						}
					}
					if isMainBody {
						rowPreviews = append(rowPreviews, TextTableRowPreview{
							IsHeader: r.isHeader,
							Cells:    cellPreviews,
						})
					}
				}

				if isMainBody {
					documentBlocks = append(documentBlocks, TextDocumentBlock{
						Type:  "table",
						Index: len(documentBlocks) + 1,
						Table: &TextTablePreview{
							Rows: rowPreviews,
						},
					})
				}
			}
		}
	}

	var entities []EntityCount
	for k, v := range entityTypeCounts {
		entities = append(entities, EntityCount{Type: k, Count: v})
	}
	sort.Slice(entities, func(i, j int) bool {
		if entities[i].Count != entities[j].Count {
			return entities[i].Count > entities[j].Count
		}
		return entities[i].Type < entities[j].Type
	})

	return totalParagraphs, entities, snippets, paragraphPreviews, documentBlocks, nil
}

// Process reads an ODT document from r, anonymizes detected sensitive personal data,
// writes the updated document to w, and returns the generated depmap container.
func (h *ODTHandler) Process(ctx context.Context, r io.ReaderAt, size int64, w io.Writer, options map[string]interface{}) (*depmap.DepMap, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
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

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("failed to open odt zip: %w", err)
	}

	disabledTypes := getDisabledEntityTypes(options)
	salt := ""
	if options != nil {
		if s, ok := options["salt"].(string); ok {
			salt = s
		}
	}
	ts := anonymizer.NewTokenSession(salt)

	origName := "document.odt"
	if options != nil {
		if s, ok := options["original_file_name"].(string); ok && s != "" {
			origName = s
		}
	}
	var dm *depmap.DepMap
	if d, ok := options["depmap"].(*depmap.DepMap); ok {
		dm = d
	} else if d, ok := options["depMap"].(*depmap.DepMap); ok {
		dm = d
	}
	if dm == nil {
		dm = depmap.New(origName)
	}
	dm.Mode = string(domain.StrategySemanticTokens)

	updatedXMLs := make(map[string][]byte)

	parts, err := loadODTParts(ctx, zr.File, true)
	if err != nil {
		return nil, err
	}
	var personIdx *detector.PersonIndex
	if !disabledTypes["FIO"] {
		personIdx = buildODTPersonIndex(parts)
	}

	for _, part := range parts {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		data := part.data
		paras := part.paras
		replacements := anonymizeODTParagraphs(paras, personIdx, disabledTypes, ts, dm)

		newXML := applyReplacements(data, replacements)
		updatedXMLs[part.name] = sanitizeODFXML(newXML, !disabledTypes["EMAIL"], !disabledTypes["PHONE"])
	}

	remainingPackageXML := maxArchiveTotalXMLBytes
	for _, f := range zr.File {
		if !isODFSanitizedEntry(f.Name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("failed to open %s: %w", f.Name, err)
		}
		raw, err := readLimitedWithBudget(rc, maxArchiveEntryBytes, &remainingPackageXML, f.Name)
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", f.Name, err)
		}
		updatedXMLs[f.Name], _ = sanitizeODFPackageEntry(f.Name, raw)
	}

	// Repack output zip
	zw := zip.NewWriter(w)

	// In ODF specification, mimetype must be the first file and stored uncompressed
	for _, f := range zr.File {
		if f.Name == "mimetype" {
			rc, err := f.Open()
			if err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("failed to open mimetype: %w", err)
			}
			mimeData, err := readLimited(rc, maxMimetypeEntryBytes, "mimetype")
			_ = rc.Close()
			if err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("failed to read mimetype: %w", err)
			}
			h := &zip.FileHeader{
				Name:   "mimetype",
				Method: zip.Store,
			}
			fw, err := zw.CreateHeader(h)
			if err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("failed to create mimetype header: %w", err)
			}
			if _, err := fw.Write(mimeData); err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("failed to copy mimetype: %w", err)
			}
			break
		}
	}

	for _, f := range zr.File {
		select {
		case <-ctx.Done():
			_ = zw.Close()
			return nil, ctx.Err()
		default:
		}

		if f.Name == "mimetype" || isODFThumbnail(f.Name) {
			continue // Already written, or a preview of the original first page
		}

		if updatedData, ok := updatedXMLs[f.Name]; ok {
			h := &zip.FileHeader{
				Name:   f.Name,
				Method: zip.Deflate,
			}
			fw, err := zw.CreateHeader(h)
			if err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("failed to create zip entry %s: %w", f.Name, err)
			}
			if _, err := fw.Write(updatedData); err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("failed to write zip entry %s: %w", f.Name, err)
			}
		} else {
			if err := zw.Copy(f); err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("failed to copy untouched zip entry %s: %w", f.Name, err)
			}
		}
	}

	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("failed to close odt zip writer: %w", err)
	}

	return dm, nil
}

// anonymizeODTParagraphs finds personal data in ODT paragraphs (content.xml,
// styles.xml, or ODS styles.xml) and returns the replacements of their text
// nodes, keeping element nodes such as fields and spaces in place.
func anonymizeODTParagraphs(paras []odtParagraph, personIdx *detector.PersonIndex, disabledTypes map[string]bool, ts *anonymizer.TokenSession, dm *depmap.DepMap) []textReplacement {
	var replacements []textReplacement
	for _, p := range paras {
		if len(p.nodes) == 0 {
			continue
		}

		// 1. Build combined paragraph text and rune mapping
		var paraTextBuf strings.Builder
		nodeRuneStarts := make([]int, len(p.nodes))
		nodeRuneEnds := make([]int, len(p.nodes))

		curRuneIdx := 0
		for idx, n := range p.nodes {
			nodeRuneStarts[idx] = curRuneIdx
			rCount := utf8.RuneCountInString(n.text)
			nodeRuneEnds[idx] = curRuneIdx + rCount
			curRuneIdx += rCount
			paraTextBuf.WriteString(n.text)
		}

		paraText := paraTextBuf.String()
		paraRunes := []rune(paraText)
		totalRunes := len(paraRunes)

		// 2. Map byte offsets in paraText to rune offsets
		byteToRune := make([]int, len(paraText)+1)
		rIdx := 0
		for bIdx := range paraText {
			byteToRune[bIdx] = rIdx
			rIdx++
		}
		byteToRune[len(paraText)] = rIdx

		// 3. Find sensitive matches in paragraph text
		matches := findDocxSensitiveMatches(paraText, personIdx)

		type entityRuneSpan struct {
			runeStart   int
			runeEnd     int
			replacement string
		}

		var spans []entityRuneSpan
		for _, m := range matches {
			if disabledTypes[strings.ToUpper(m.entityType)] {
				continue
			}
			rStart := byteToRune[m.start]
			rEnd := byteToRune[m.end]
			if rStart >= rEnd || rStart >= totalRunes {
				continue
			}
			if rEnd > totalRunes {
				rEnd = totalRunes
			}

			origVal := string(paraRunes[rStart:rEnd])
			tokenType := entityTypeToTokenType(m.entityType)
			replVal := ts.GenerateToken(tokenType, origVal)
			dm.Put(replVal, origVal)

			spans = append(spans, entityRuneSpan{
				runeStart:   rStart,
				runeEnd:     rEnd,
				replacement: replVal,
			})
		}

		if len(spans) == 0 {
			continue
		}

		// 4. Project replacements onto nodes
		for idx, n := range p.nodes {
			if n.isElement {
				continue
			}
			nStart := nodeRuneStarts[idx]
			nEnd := nodeRuneEnds[idx]

			var newNodeBuf strings.Builder
			nodeModified := false

			for r := nStart; r < nEnd; r++ {
				spanIdx := -1
				for sIdx, sp := range spans {
					if r >= sp.runeStart && r < sp.runeEnd {
						spanIdx = sIdx
						break
					}
				}

				if spanIdx == -1 {
					newNodeBuf.WriteRune(paraRunes[r])
				} else {
					nodeModified = true
					if r == spans[spanIdx].runeStart {
						newNodeBuf.WriteString(spans[spanIdx].replacement)
					}
				}
			}

			if nodeModified {
				newText := newNodeBuf.String()
				var escBuf bytes.Buffer
				_ = xml.EscapeText(&escBuf, []byte(newText))

				replacements = append(replacements, textReplacement{
					start:   int(n.startOffset),
					end:     int(n.endOffset),
					newText: escBuf.Bytes(),
				})
			}
		}
	}
	return replacements
}

// isODFFrameText reports the text elements of a frame that are not paragraphs: its title
// and description (alternative text).
func isODFFrameText(name xml.Name) bool {
	return (name.Local == "title" || name.Local == "desc") &&
		(name.Space == "urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" || name.Space == "svg")
}

// splitODTParagraph emits the text of p collected so far as a segment of its own, so that
// text before and after a nested box or frame is not glued together ("Фото" + "Петров"),
// and returns the paragraph that collects the rest.
func splitODTParagraph(p *odtParagraph, emit func()) *odtParagraph {
	if p == nil {
		return nil
	}
	if len(p.nodes) > 0 {
		emit()
	}
	return &odtParagraph{isHeading: p.isHeading, split: true}
}
