package formats

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// Hidden data of OpenDocument packages (ODT, ODS): document properties, the
// first-page thumbnail, authors of annotations and tracked changes, and
// mailto:/tel: link targets. None of it goes to the key: it is cleared, not
// tokenized, and stays cleared after restore.

const (
	odfAuthorName     = "Автор"
	odfAuthorInitials = "А"
)

// isODFThumbnail reports whether a package entry is the preview image, a
// rendering of the first page with the original data.
func isODFThumbnail(name string) bool {
	return strings.HasPrefix(name, "Thumbnails/")
}

// odfAuthorReplacement returns the text that replaces the content of an
// annotation or change-info child element, and whether the element holds an
// author at all. dc:date stays: it is no personal data.
func odfAuthorReplacement(space, local string) (string, bool) {
	switch local {
	case "creator":
		if odfIsDCNamespace(space) {
			return odfAuthorName, true
		}
	case "creator-initials", "sender-initials":
		if strings.Contains(space, "meta") || strings.Contains(space, "loext") {
			return odfAuthorInitials, true
		}
	}
	return "", false
}

func odfIsDCNamespace(space string) bool {
	return space == "dc" || strings.Contains(space, "purl.org/dc/")
}

// isODFAuthorElement reports whether an element inside an annotation holds its
// author metadata (author, date, initials) rather than annotation text.
func isODFAuthorElement(name xml.Name) bool {
	if name.Local == "date" {
		return odfIsDCNamespace(name.Space)
	}
	_, ok := odfAuthorReplacement(name.Space, name.Local)
	return ok
}

// odfStripLink reports whether a link target must be replaced with "#".
func odfStripLink(target string, stripEmail, stripPhone bool) bool {
	lower := strings.ToLower(strings.TrimSpace(target))
	return (stripEmail && strings.HasPrefix(lower, "mailto:")) ||
		(stripPhone && strings.HasPrefix(lower, "tel:"))
}

// sanitizeODFMeta clears the people and descriptions in meta.xml. The
// generator, dates and statistics stay. User-defined fields are removed whole:
// their names can name people too, and an emptied typed value (date, float,
// boolean) would not be valid.
func sanitizeODFMeta(data []byte) []byte {
	targets := map[string]bool{
		"creator": true, "initial-creator": true, "title": true, "subject": true,
		"description": true, "keyword": true, "printed-by": true,
	}
	data = sanitizeDocxLeafElements(data, func(n xml.Name) bool { return targets[n.Local] })
	data = removeXMLElements(data, func(se xml.StartElement) bool { return se.Name.Local == "user-defined" })
	// The template path and title often name the user (/home/ivanov/...).
	return rewriteODFStartTags(data, func(se xml.StartElement) ([]xml.Attr, bool) {
		if se.Name.Local != "template" {
			return nil, false
		}
		attrs := make([]xml.Attr, 0, len(se.Attr))
		changed := false
		for _, a := range se.Attr {
			if a.Name.Local == "href" || a.Name.Local == "title" {
				a.Value = ""
				changed = true
			}
			attrs = append(attrs, a)
		}
		return attrs, changed
	})
}

// sanitizeODFManifest drops the manifest entries of the removed thumbnail, so
// the package stays consistent and opens without a repair prompt.
func sanitizeODFManifest(data []byte) []byte {
	return removeXMLElements(data, func(se xml.StartElement) bool {
		if se.Name.Local != "file-entry" {
			return false
		}
		for _, a := range se.Attr {
			if a.Name.Local == "full-path" && isODFThumbnail(a.Value) {
				return true
			}
		}
		return false
	})
}

// removeXMLElements removes the elements match selects, with their content
// and the whitespace before them. Malformed XML is returned as it is.
func removeXMLElements(data []byte, match func(xml.StartElement) bool) []byte {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var reps []textReplacement
	depth, from := 0, 0
	for {
		off := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth > 0 {
				depth++
			} else if match(t) {
				depth, from = 1, off
				for from > 0 && isXMLSpace(data[from-1]) {
					from--
				}
			}
		case xml.EndElement:
			if depth > 0 {
				depth--
				if depth == 0 {
					reps = append(reps, textReplacement{start: from, end: int(dec.InputOffset())})
				}
			}
		}
	}
	if len(reps) == 0 {
		return data
	}
	return applyReplacements(data, reps)
}

// odfPersonalSettings are the settings.xml items that name people or their
// files: the printer (its name and driver setup, often with a network path or
// the user's name) and the mail-merge data source.
var odfPersonalSettings = map[string]bool{
	"PrinterName":               true,
	"PrintFaxName":              true,
	"PrinterSetup":              true,
	"CurrentDatabaseDataSource": true,
	"CurrentDatabaseCommand":    true,
}

// sanitizeODFSettings empties the personal items of settings.xml. All of them
// are strings or base64Binary, for which an empty value is valid.
func sanitizeODFSettings(data []byte) []byte {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var reps []textReplacement
	clear, from, to := false, 0, 0
	for {
		off := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		switch t := tok.(type) {
		case xml.StartElement:
			clear, from, to = false, 0, 0
			if t.Name.Local == "config-item" {
				for _, a := range t.Attr {
					if a.Name.Local == "name" && odfPersonalSettings[a.Value] {
						clear = true
					}
				}
			}
		case xml.CharData:
			if clear {
				if to == 0 {
					from = off
				}
				to = int(dec.InputOffset())
			}
		case xml.EndElement:
			if clear && to > from {
				reps = append(reps, textReplacement{start: from, end: to})
			}
			clear = false
		}
	}
	if len(reps) == 0 {
		return data
	}
	return applyReplacements(data, reps)
}

// sanitizeODFPackageEntry returns the cleaned bytes of a package entry that
// carries hidden data, or ok=false for entries copied as they are.
func sanitizeODFPackageEntry(name string, data []byte) ([]byte, bool) {
	switch name {
	case "meta.xml":
		return sanitizeODFMeta(data), true
	case "META-INF/manifest.xml":
		return sanitizeODFManifest(data), true
	case "settings.xml":
		return sanitizeODFSettings(data), true
	}
	return nil, false
}

// isODFSanitizedEntry reports whether sanitizeODFPackageEntry rewrites name.
func isODFSanitizedEntry(name string) bool {
	return name == "meta.xml" || name == "META-INF/manifest.xml" || name == "settings.xml"
}

// sanitizeODFXML replaces authors of annotations and tracked changes and the
// mailto:/tel: link targets in an ODT content.xml or styles.xml. On malformed
// XML the data is returned as it is: parsing the same part already succeeded.
func sanitizeODFXML(data []byte, stripEmail, stripPhone bool) []byte {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var reps []textReplacement
	type frame struct {
		repl     string
		set      bool
		hasChild bool
		from, to int
	}
	var stack []frame
	authorScope := 0 // open office:annotation and office:change-info elements

	for {
		off := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		end := int(dec.InputOffset())

		switch t := tok.(type) {
		case xml.StartElement:
			if len(stack) > 0 {
				stack[len(stack)-1].hasChild = true
			}
			if t.Name.Local == "annotation" || t.Name.Local == "change-info" {
				authorScope++
			}
			var f frame
			if authorScope > 0 {
				f.repl, f.set = odfAuthorReplacement(t.Name.Space, t.Name.Local)
			}
			stack = append(stack, f)

			if (stripEmail || stripPhone) && end > off && data[off] == '<' {
				attrs := make([]xml.Attr, len(t.Attr))
				copy(attrs, t.Attr)
				changed := false
				for i := range attrs {
					if attrs[i].Name.Local == "href" && odfStripLink(attrs[i].Value, stripEmail, stripPhone) {
						attrs[i].Value = "#"
						changed = true
					}
				}
				if changed {
					reps = append(reps, textReplacement{start: off, end: end, newText: formatXMLStartTag(data[off:end], attrs)})
				}
			}
		case xml.CharData:
			if n := len(stack); n > 0 && stack[n-1].set && !stack[n-1].hasChild {
				if stack[n-1].to == 0 {
					stack[n-1].from = off
				}
				stack[n-1].to = end
			}
		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if t.Name.Local == "annotation" || t.Name.Local == "change-info" {
				authorScope--
			}
			if f.set && !f.hasChild && f.to > f.from {
				reps = append(reps, textReplacement{start: f.from, end: f.to, newText: []byte(escapeXMLAttr(f.repl))})
			}
		}
	}
	if len(reps) == 0 {
		return data
	}
	return applyReplacements(data, reps)
}

// rewriteODFStartTags rewrites the attributes of the start tags fn changes.
func rewriteODFStartTags(data []byte, fn func(xml.StartElement) ([]xml.Attr, bool)) []byte {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var reps []textReplacement
	for {
		off := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		end := int(dec.InputOffset())
		se, ok := tok.(xml.StartElement)
		// A self-closing tag yields a start and an end at the same offset: only
		// the first token covers the tag bytes.
		if !ok || end <= off || data[off] != '<' {
			continue
		}
		if attrs, changed := fn(se); changed {
			reps = append(reps, textReplacement{start: off, end: end, newText: formatXMLStartTag(data[off:end], attrs)})
		}
	}
	if len(reps) == 0 {
		return data
	}
	return applyReplacements(data, reps)
}

// odsHiddenEdits finds hidden data in a streamed ODS content.xml. The scanner
// feeds it every token; it queues edits in document order, which the stream
// rewriter applies as it writes the bytes out.
type odsHiddenEdits struct {
	authors bool // replace annotation authors with odfAuthorName
	// dropTrackedChanges removes table:tracked-changes, the change history
	// with the authors of changes and the previous cell contents.
	dropTrackedChanges bool
	stripEmail         bool
	stripPhone         bool
	// annotationText maps the text of an annotation paragraph to its new
	// text; nil leaves annotation text as it is.
	annotationText func(text string) (string, bool)

	queue []textReplacement

	annDepth   int    // open office:annotation elements
	authorRepl string // replacement for the author element being read
	inAuthor   bool
	annPDepth  int // open text:p (and children) inside an annotation
	annPStart  int
	annPText   []byte
	annPCDATA  bool

	inTracked    bool
	trackedStart int
}

// observe inspects the current token of t.
func (h *odsHiddenEdits) observe(t *odsTokenizer) {
	if h.dropTrackedChanges {
		// The whole history goes as one edit; no other edit may start inside it.
		if h.inTracked {
			if t.kind == odsTokEnd && t.is("table", "tracked-changes") {
				h.inTracked = false
				h.queue = append(h.queue, textReplacement{start: h.trackedStart, end: t.end})
			}
			return
		}
		if t.kind == odsTokStart && t.is("table", "tracked-changes") {
			if t.selfClose {
				h.queue = append(h.queue, textReplacement{start: t.start, end: t.end})
			} else {
				h.inTracked, h.trackedStart = true, t.start
			}
			return
		}
	}
	switch t.kind {
	case odsTokStart:
		// Most start tags are cells: look for href before parsing attributes.
		if (h.stripEmail || h.stripPhone) && bytes.Contains(t.attrs, []byte("href")) {
			h.observeLink(t)
		}
		switch {
		case t.is("office", "annotation"):
			if !t.selfClose {
				h.annDepth++
			}
		case h.annDepth == 0:
		case h.annPDepth > 0:
			if !t.selfClose {
				h.annPDepth++
			}
		case t.is("text", "p") && !t.selfClose:
			h.annPDepth = 1
			h.annPStart = t.end
			h.annPText = h.annPText[:0]
			h.annPCDATA = false
		default:
			if repl, ok := odfAuthorReplacement(string(t.prefix), string(t.local)); ok && !t.selfClose && h.authors {
				h.authorRepl, h.inAuthor = repl, true
			}
		}
	case odsTokText:
		switch {
		case h.inAuthor:
			// The first text token takes the replacement, any further one is emptied.
			h.queue = append(h.queue, textReplacement{start: t.start, end: t.end, newText: []byte(h.authorRepl)})
			h.authorRepl = ""
		case h.annPDepth > 0:
			if t.cdata {
				h.annPCDATA = true
			}
			h.annPText = append(h.annPText, t.text...)
		}
	case odsTokEnd:
		switch {
		case h.annDepth == 0:
		case h.annPDepth > 0:
			h.annPDepth--
			if h.annPDepth == 0 {
				h.endAnnotationParagraph(t.start)
			}
		case t.is("office", "annotation"):
			h.annDepth--
		default:
			h.inAuthor = false
		}
	}
}

func (h *odsHiddenEdits) endAnnotationParagraph(end int) {
	// CDATA text is passed over: it is rare in annotations and its bytes would
	// need their own unescaping rules.
	if h.annotationText == nil || h.annPCDATA || end <= h.annPStart {
		return
	}
	newText, changed := h.annotationText(odsUnescape(h.annPText))
	if !changed {
		return
	}
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(newText))
	h.queue = append(h.queue, textReplacement{start: h.annPStart, end: end, newText: buf.Bytes()})
}

func (h *odsHiddenEdits) observeLink(t *odsTokenizer) {
	var name []byte
	t.eachAttr(func(prefix, local, raw []byte) {
		if name == nil && string(local) == "href" && odfStripLink(odsUnescape(raw), h.stripEmail, h.stripPhone) {
			name = append(append(append([]byte(nil), prefix...), ':'), local...)
			if len(prefix) == 0 {
				name = append([]byte(nil), local...)
			}
		}
	})
	if name == nil {
		return
	}
	newTag, ok := setTagAttrValue(t.slice(t.start, t.end), string(name), "#")
	if !ok {
		return
	}
	h.queue = append(h.queue, textReplacement{start: t.start, end: t.end, newText: newTag})
}

// setTagAttrValue returns a copy of a raw start tag with the value of attribute
// name set to value, allowing whitespace around '=' and either quote.
func setTagAttrValue(tag []byte, name, value string) ([]byte, bool) {
	re := regexp.MustCompile(`(\s` + regexp.QuoteMeta(name) + `\s*=\s*)("[^"]*"|'[^']*')`)
	loc := re.FindSubmatchIndex(tag)
	if loc == nil {
		return nil, false
	}
	out := make([]byte, 0, len(tag)+len(value))
	out = append(out, tag[:loc[4]]...)
	out = append(out, '"')
	out = append(out, xmlEscapeAttr(value)...)
	out = append(out, '"')
	out = append(out, tag[loc[5]:]...)
	return out, true
}

// newODSAnonymizeHiddenEdits clears hidden data while anonymizing an ODS:
// authors and link targets are replaced, annotation text is anonymized like
// document text and its tokens go to the key.
func newODSAnonymizeHiddenEdits(options map[string]interface{}, ts *anonymizer.TokenSession, dm *depmap.DepMap) *odsHiddenEdits {
	disabled := getDisabledEntityTypes(options)
	return &odsHiddenEdits{
		authors:            true,
		dropTrackedChanges: true,
		stripEmail:         !disabled["EMAIL"],
		stripPhone:         !disabled["PHONE"],
		annotationText: func(text string) (string, bool) {
			return anonymizeODFText(text, disabled, ts, dm)
		},
	}
}

// anonymizeODFText replaces the personal data found in free text with tokens.
func anonymizeODFText(text string, disabled map[string]bool, ts *anonymizer.TokenSession, dm *depmap.DepMap) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return text, false
	}
	var personIdx *detector.PersonIndex
	if !disabled["FIO"] {
		personIdx = detector.NewPersonIndex()
		personIdx.AddText(text)
	}
	var b strings.Builder
	last := 0
	for _, m := range findDocxSensitiveMatches(text, personIdx) {
		if disabled[strings.ToUpper(m.entityType)] || m.start < last || m.end > len(text) || m.start >= m.end {
			continue
		}
		orig := text[m.start:m.end]
		tok := ts.GenerateToken(entityTypeToTokenType(m.entityType), orig)
		dm.Put(tok, orig)
		b.WriteString(text[last:m.start])
		b.WriteString(tok)
		last = m.end
	}
	if last == 0 {
		return text, false
	}
	b.WriteString(text[last:])
	return b.String(), true
}

// newODSRestoreHiddenEdits restores the tokens of annotation text.
func newODSRestoreHiddenEdits(dm *depmap.DepMap) *odsHiddenEdits {
	pairs := odtRestorePairs(dm)
	return &odsHiddenEdits{
		annotationText: func(text string) (string, bool) {
			out, n := restoreRunSplitTokens([]string{text}, pairs)
			return out[0], n > 0
		},
	}
}

// copyODFPackageEntries copies the entries of an ODF package to zw, except the
// skipped ones and the thumbnail, cleaning meta.xml, settings.xml and the
// manifest. styles, when set, rewrites styles.xml (headers and footers).
func copyODFPackageEntries(zr *zip.Reader, zw *zip.Writer, styles func([]byte) ([]byte, error), skip ...string) error {
	budget := maxArchiveTotalXMLBytes
	for _, f := range zr.File {
		if slices.Contains(skip, f.Name) || isODFThumbnail(f.Name) {
			continue
		}
		isStyles := styles != nil && f.Name == "styles.xml"
		if !isODFSanitizedEntry(f.Name) && !isStyles {
			if err := zw.Copy(f); err != nil {
				return fmt.Errorf("failed to copy entry %s: %w", f.Name, err)
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("failed to open %s: %w", f.Name, err)
		}
		data, err := readLimitedWithBudget(rc, maxArchiveEntryBytes, &budget, f.Name)
		_ = rc.Close()
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", f.Name, err)
		}
		if isStyles {
			if data, err = styles(data); err != nil {
				return fmt.Errorf("failed to process %s: %w", f.Name, err)
			}
		} else {
			data, _ = sanitizeODFPackageEntry(f.Name, data)
		}
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate})
		if err != nil {
			return fmt.Errorf("failed to create zip entry %s: %w", f.Name, err)
		}
		if _, err := fw.Write(data); err != nil {
			return fmt.Errorf("failed to write zip entry %s: %w", f.Name, err)
		}
	}
	return nil
}

// anonymizeODFStyles anonymizes the header and footer text of an ODS
// styles.xml like ODT text: fields such as the page number stay in place.
func anonymizeODFStyles(data []byte, disabled map[string]bool, ts *anonymizer.TokenSession, dm *depmap.DepMap) ([]byte, error) {
	blocks, err := parseODTXML(data)
	if err != nil {
		return nil, err
	}
	paras := extractODTParagraphsFromBlocks(blocks)
	var personIdx *detector.PersonIndex
	if !disabled["FIO"] {
		personIdx = buildODTPersonIndex([]odtParsedPart{{paras: paras}})
	}
	return applyReplacements(data, anonymizeODTParagraphs(paras, personIdx, disabled, ts, dm)), nil
}

// restoreODFStyles puts the originals back into the header and footer text
// and returns how many tokens it restored. styles.xml the parser cannot read
// is kept as it is: restore must not fail over a part that may hold no tokens.
func restoreODFStyles(data []byte, pairs []tokenOrigPair) ([]byte, int) {
	blocks, err := parseODTXML(data)
	if err != nil {
		return data, 0
	}
	reps, n := restoreODTParagraphs(extractODTParagraphsFromBlocks(blocks), pairs)
	return applyReplacements(data, reps), n
}
