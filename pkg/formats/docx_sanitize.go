package formats

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
)

var (
	reDocxMailtoURL = regexp.MustCompile(`(?i)mailto:[^\s"<>]+`)
	reDocxTelURL    = regexp.MustCompile(`(?i)tel:[^\s"<>]+`)
)

func escapeXMLAttr(v string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(v))
	return b.String()
}

func formatXMLStartTag(rawTag []byte, attrs []xml.Attr) []byte {
	s := string(rawTag)
	selfClosing := strings.HasSuffix(strings.TrimSpace(s), "/>")
	// Extract original tag name (preserving namespace prefix such as w:ins or Relationship)
	trimmed := strings.TrimPrefix(strings.TrimSpace(s), "<")
	nameEnd := strings.IndexAny(trimmed, " \t\r\n/>")
	tagName := trimmed
	if nameEnd > 0 {
		tagName = trimmed[:nameEnd]
	}

	var b bytes.Buffer
	b.WriteByte('<')
	b.WriteString(tagName)
	for _, a := range attrs {
		b.WriteByte(' ')
		if a.Name.Space != "" {
			if prefix := findAttrPrefix(s, a.Name.Local); prefix != "" {
				b.WriteString(prefix)
				b.WriteByte(':')
			}
		}
		b.WriteString(a.Name.Local)
		b.WriteString(`="`)
		b.WriteString(escapeXMLAttr(a.Value))
		b.WriteByte('"')
	}
	if selfClosing {
		b.WriteString("/>")
	} else {
		b.WriteByte('>')
	}
	return b.Bytes()
}

func findAttrPrefix(rawTag, local string) string {
	idx := strings.Index(rawTag, ":"+local+"=")
	if idx <= 0 {
		return ""
	}
	start := idx - 1
	for start >= 0 {
		ch := rawTag[start]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			start++
			break
		}
		start--
	}
	if start < 0 {
		start = 0
	}
	return rawTag[start:idx]
}

func sanitizeDocxLeafElements(data []byte, shouldClear func(name xml.Name) bool) []byte {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var reps []textReplacement
	type stackEntry struct {
		name     xml.Name
		clear    bool
		hasChild bool
		charFrom int
		charTo   int
	}
	var stack []stackEntry

	for {
		offBefore := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		offAfter := int(dec.InputOffset())

		switch t := tok.(type) {
		case xml.StartElement:
			if len(stack) > 0 {
				stack[len(stack)-1].hasChild = true
			}
			stack = append(stack, stackEntry{
				name:  t.Name,
				clear: shouldClear(t.Name),
			})
		case xml.CharData:
			if len(stack) > 0 {
				top := &stack[len(stack)-1]
				if top.clear && !top.hasChild {
					if top.charFrom == 0 {
						top.charFrom = offBefore
					}
					top.charTo = offAfter
				}
			}
		case xml.EndElement:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if top.clear && !top.hasChild && top.charTo > top.charFrom {
					reps = append(reps, textReplacement{
						start:   top.charFrom,
						end:     top.charTo,
						newText: nil,
					})
				}
			}
		}
	}
	if len(reps) == 0 {
		return data
	}
	return applyReplacements(data, reps)
}

func sanitizeDocxCoreProps(data []byte) []byte {
	targets := map[string]bool{
		"creator": true, "lastModifiedBy": true, "title": true,
		"subject": true, "description": true, "keywords": true,
		"category": true, "contentStatus": true,
	}
	return sanitizeDocxLeafElements(data, func(n xml.Name) bool {
		return targets[n.Local]
	})
}

func sanitizeDocxAppProps(data []byte) []byte {
	targets := map[string]bool{
		"Template": true, "Manager": true, "Company": true, "HyperlinkBase": true,
	}
	return sanitizeDocxLeafElements(data, func(n xml.Name) bool {
		return targets[n.Local]
	})
}

func sanitizeDocxCustomProps(data []byte) []byte {
	return sanitizeDocxLeafElements(data, func(n xml.Name) bool {
		return strings.Contains(n.Space, "docPropsVTypes")
	})
}

func sanitizeDocxPeopleXML(data []byte) []byte {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var reps []textReplacement
	for {
		offBefore := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		offAfter := int(dec.InputOffset())
		if se, ok := tok.(xml.StartElement); ok {
			changed := false
			attrs := make([]xml.Attr, len(se.Attr))
			copy(attrs, se.Attr)
			for i := range attrs {
				switch attrs[i].Name.Local {
				case "author":
					attrs[i].Value = "Автор"
					changed = true
				case "userId":
					attrs[i].Value = ""
					changed = true
				}
			}
			if changed {
				reps = append(reps, textReplacement{
					start:   offBefore,
					end:     offAfter,
					newText: formatXMLStartTag(data[offBefore:offAfter], attrs),
				})
			}
		}
	}
	if len(reps) == 0 {
		return data
	}
	return applyReplacements(data, reps)
}

func sanitizeDocxAuthorsAndHyperlinks(data []byte, stripEmail, stripPhone bool) []byte {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var reps []textReplacement
	inInstrText := false
	var instrFrom, instrTo int
	var instrBuf strings.Builder

	for {
		offBefore := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		offAfter := int(dec.InputOffset())

		switch t := tok.(type) {
		case xml.StartElement:
			changed := false
			attrs := make([]xml.Attr, len(t.Attr))
			copy(attrs, t.Attr)
			for i := range attrs {
				switch attrs[i].Name.Local {
				case "author":
					attrs[i].Value = "Автор"
					changed = true
				case "initials":
					attrs[i].Value = "А"
					changed = true
				}
			}
			if changed {
				reps = append(reps, textReplacement{
					start:   offBefore,
					end:     offAfter,
					newText: formatXMLStartTag(data[offBefore:offAfter], attrs),
				})
			}
			if t.Name.Local == "instrText" && (stripEmail || stripPhone) {
				inInstrText = true
				instrFrom = 0
				instrTo = 0
				instrBuf.Reset()
			}
		case xml.CharData:
			if inInstrText {
				if instrFrom == 0 {
					instrFrom = offBefore
				}
				instrTo = offAfter
				instrBuf.Write(t)
			}
		case xml.EndElement:
			if inInstrText && t.Name.Local == "instrText" {
				inInstrText = false
				if instrTo > instrFrom {
					orig := instrBuf.String()
					updated := orig
					if stripEmail {
						updated = reDocxMailtoURL.ReplaceAllString(updated, "#")
					}
					if stripPhone {
						updated = reDocxTelURL.ReplaceAllString(updated, "#")
					}
					if updated != orig {
						reps = append(reps, textReplacement{
							start:   instrFrom,
							end:     instrTo,
							newText: []byte(escapeXMLAttr(updated)),
						})
					}
				}
			}
		}
	}
	if len(reps) == 0 {
		return data
	}
	return applyReplacements(data, reps)
}

func sanitizeDocxRels(data []byte, stripEmail, stripPhone bool) []byte {
	if !stripEmail && !stripPhone {
		return data
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	var reps []textReplacement
	for {
		offBefore := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return data
		}
		offAfter := int(dec.InputOffset())
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Relationship" {
			continue
		}
		var target string
		for _, a := range se.Attr {
			if a.Name.Local == "Target" {
				target = a.Value
				break
			}
		}
		lower := strings.ToLower(strings.TrimSpace(target))
		shouldStrip := (stripEmail && strings.HasPrefix(lower, "mailto:")) ||
			(stripPhone && strings.HasPrefix(lower, "tel:"))
		if !shouldStrip {
			continue
		}
		filtered := make([]xml.Attr, 0, len(se.Attr))
		for _, a := range se.Attr {
			if a.Name.Local == "TargetMode" {
				continue
			}
			if a.Name.Local == "Target" {
				a.Value = "#"
			}
			filtered = append(filtered, a)
		}
		// Consume matching EndElement if not self-closing so replacement covers the opening tag cleanly.
		rawTag := data[offBefore:offAfter]
		if !strings.HasSuffix(strings.TrimSpace(string(rawTag)), "/>") {
			// Ensure we still emit non-self-closing tag
			var b bytes.Buffer
			b.WriteString("<Relationship")
			for _, a := range filtered {
				b.WriteString(fmt.Sprintf(` %s="%s"`, a.Name.Local, escapeXMLAttr(a.Value)))
			}
			b.WriteByte('>')
			reps = append(reps, textReplacement{
				start:   offBefore,
				end:     offAfter,
				newText: b.Bytes(),
			})
			continue
		}
		reps = append(reps, textReplacement{
			start:   offBefore,
			end:     offAfter,
			newText: formatXMLStartTag(rawTag, filtered),
		})
	}
	if len(reps) == 0 {
		return data
	}
	return applyReplacements(data, reps)
}

func docxTextTagReplacement(isDelText bool, newText string) []byte {
	tag := "w:t"
	if isDelText {
		tag = "w:delText"
	}
	if newText == "" {
		return []byte("<" + tag + "></" + tag + ">")
	}
	return []byte("<" + tag + ` xml:space="preserve">` + escapeXMLAttr(newText) + "</" + tag + ">")
}

const docxThumbnailRelType = "/metadata/thumbnail"

// isDocxDefaultThumbnail reports whether name is where Word stores the
// thumbnail, a render of the first page with the original data.
func isDocxDefaultThumbnail(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "docprops/thumbnail.")
}

// docxThumbnailParts returns the thumbnail parts of a DOCX: the targets of
// thumbnail relationships in _rels/.rels, and docProps/thumbnail.* whatever
// the relationships say.
func docxThumbnailParts(files []*zip.File) map[string]bool {
	parts := make(map[string]bool)
	for _, f := range files {
		if isDocxDefaultThumbnail(f.Name) {
			parts[f.Name] = true
		}
	}
	names := make(map[string]string, len(files)) // lower-cased name to zip name
	for _, f := range files {
		names[strings.ToLower(f.Name)] = f.Name
	}
	for _, f := range files {
		if f.Name != "_rels/.rels" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		data, err := readLimited(rc, maxArchiveEntryBytes, f.Name)
		_ = rc.Close()
		if err != nil {
			continue
		}
		dec := xml.NewDecoder(bytes.NewReader(data))
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			se, ok := tok.(xml.StartElement)
			if !ok || se.Name.Local != "Relationship" || !strings.HasSuffix(startTagAttr(se, "Type"), docxThumbnailRelType) {
				continue
			}
			target := startTagAttr(se, "Target")
			if unescaped, err := url.PathUnescape(target); err == nil {
				target = unescaped
			}
			name := strings.TrimPrefix(path.Clean("/"+target), "/")
			// A thumbnail is an image: a relationship that names an XML part
			// would make the package lose a part it needs.
			ext := strings.ToLower(path.Ext(name))
			if name == "" || ext == ".xml" || ext == ".rels" {
				continue
			}
			if zipName, ok := names[strings.ToLower(name)]; ok {
				parts[zipName] = true
			}
		}
	}
	return parts
}

func startTagAttr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// sanitizeDocxRootRels drops the thumbnail relationships of _rels/.rels.
func sanitizeDocxRootRels(data []byte) []byte {
	return removeXMLElements(data, func(se xml.StartElement) bool {
		return se.Name.Local == "Relationship" && strings.HasSuffix(startTagAttr(se, "Type"), docxThumbnailRelType)
	})
}

// sanitizeDocxContentTypes drops the content-type overrides of removed parts.
func sanitizeDocxContentTypes(data []byte, removed map[string]bool) []byte {
	return removeXMLElements(data, func(se xml.StartElement) bool {
		if se.Name.Local != "Override" {
			return false
		}
		part := strings.TrimPrefix(startTagAttr(se, "PartName"), "/")
		if unescaped, err := url.PathUnescape(part); err == nil {
			part = unescaped
		}
		if isDocxDefaultThumbnail(part) {
			return true
		}
		for name := range removed {
			if strings.EqualFold(name, part) {
				return true
			}
		}
		return false
	})
}
