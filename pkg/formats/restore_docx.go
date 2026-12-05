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
	"strings"

	"dep_service/pkg/depmap"
)

type tokenOrigPair struct {
	token string
	orig  string
}

// RestoreDOCX reads an anonymized DOCX document from r, replaces semantic tokens with their original
// values according to dm, writes the restored document to w, and returns the count of restored entities.
func RestoreDOCX(ctx context.Context, r io.ReaderAt, size int64, w io.Writer, dm *depmap.DepMap) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	default:
	}

	if dm == nil {
		return 0, errors.New("depmap cannot be nil")
	}
	if r == nil {
		return 0, errors.New("reader cannot be nil")
	}
	if w == nil {
		return 0, errors.New("writer cannot be nil")
	}
	if size <= 0 {
		return 0, errors.New("invalid file size")
	}

	zr, err := zip.NewReader(r, size)
	if err != nil {
		return 0, fmt.Errorf("failed to open docx zip: %w", err)
	}

	// Collect token-to-original mappings
	mapping := make(map[string]string)
	if dm.Mapping != nil {
		for k, v := range dm.Mapping {
			if k != "" {
				mapping[k] = v
			}
		}
	}

	var pairs []tokenOrigPair
	for k, v := range mapping {
		pairs = append(pairs, tokenOrigPair{token: k, orig: v})
	}

	// Sort tokens by length descending, then alphabetically for determinism
	sort.Slice(pairs, func(i, j int) bool {
		if len(pairs[i].token) == len(pairs[j].token) {
			return pairs[i].token < pairs[j].token
		}
		return len(pairs[i].token) > len(pairs[j].token)
	})

	restoredCount := 0
	updatedXMLs := make(map[string][]byte)

	for _, f := range zr.File {
		select {
		case <-ctx.Done():
			return restoredCount, ctx.Err()
		default:
		}

		if !isDocumentXML(f.Name) {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return restoredCount, fmt.Errorf("failed to open %s: %w", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return restoredCount, fmt.Errorf("failed to read %s: %w", f.Name, err)
		}

		blocks, err := parseDocxXML(data)
		if err != nil {
			return restoredCount, fmt.Errorf("failed to parse %s: %w", f.Name, err)
		}

		paras := extractParagraphsFromBlocks(blocks)
		var replacements []textReplacement

		for _, p := range paras {
			if len(p.nodes) == 0 || len(pairs) == 0 {
				continue
			}
			origTexts := make([]string, len(p.nodes))
			for i, n := range p.nodes {
				origTexts[i] = n.text
			}
			newTexts, count := restoreRunSplitTokens(origTexts, pairs)
			if count == 0 {
				continue
			}
			restoredCount += count
			for i, n := range p.nodes {
				if newTexts[i] == n.text {
					continue
				}
				var replBytes []byte
				if newTexts[i] == "" {
					replBytes = []byte("<w:t></w:t>")
				} else {
					var escBuf bytes.Buffer
					_ = xml.EscapeText(&escBuf, []byte(newTexts[i]))
					replBytes = []byte(fmt.Sprintf(`<w:t xml:space="preserve">%s</w:t>`, escBuf.String()))
				}
				replacements = append(replacements, textReplacement{
					start:   n.startOffset,
					end:     n.endOffset,
					newText: replBytes,
				})
			}
		}

		newXML := applyReplacements(data, replacements)
		updatedXMLs[f.Name] = newXML
	}

	// Repack output zip
	zw := zip.NewWriter(w)
	for _, f := range zr.File {
		select {
		case <-ctx.Done():
			_ = zw.Close()
			return restoredCount, ctx.Err()
		default:
		}

		if updatedData, ok := updatedXMLs[f.Name]; ok {
			h := &zip.FileHeader{
				Name:   f.Name,
				Method: zip.Deflate,
			}
			fw, err := zw.CreateHeader(h)
			if err != nil {
				return restoredCount, fmt.Errorf("failed to create zip entry %s: %w", f.Name, err)
			}
			if _, err := fw.Write(updatedData); err != nil {
				return restoredCount, fmt.Errorf("failed to write zip entry %s: %w", f.Name, err)
			}
		} else {
			if err := zw.Copy(f); err != nil {
				return restoredCount, fmt.Errorf("failed to copy untouched zip entry %s: %w", f.Name, err)
			}
		}
	}

	if err := zw.Close(); err != nil {
		return restoredCount, fmt.Errorf("failed to close restored docx zip writer: %w", err)
	}

	return restoredCount, nil
}

// replaceTokensSinglePass replaces tokens with original values in a single pass,
// ensuring that restored original text is never subject to subsequent token matching (preventing cascade replacement).
func replaceTokensSinglePass(text string, pairs []tokenOrigPair) (string, int) {
	if len(pairs) == 0 || len(text) == 0 {
		return text, 0
	}

	type match struct {
		start int
		end   int
		orig  string
	}

	var matches []match
	for _, p := range pairs {
		if len(p.token) == 0 {
			continue
		}
		start := 0
		for {
			idx := strings.Index(text[start:], p.token)
			if idx == -1 {
				break
			}
			mStart := start + idx
			mEnd := mStart + len(p.token)
			matches = append(matches, match{
				start: mStart,
				end:   mEnd,
				orig:  p.orig,
			})
			start = mEnd
		}
	}

	if len(matches) == 0 {
		return text, 0
	}

	// Sort matches: earlier start first, then longer match first
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].start == matches[j].start {
			return matches[i].end > matches[j].end
		}
		return matches[i].start < matches[j].start
	})

	// Filter overlapping matches
	var deduped []match
	lastEnd := -1
	for _, m := range matches {
		if m.start >= lastEnd {
			deduped = append(deduped, m)
			lastEnd = m.end
		}
	}

	var b strings.Builder
	b.Grow(len(text))
	lastIdx := 0
	restored := 0
	for _, m := range deduped {
		b.WriteString(text[lastIdx:m.start])
		b.WriteString(m.orig)
		lastIdx = m.end
		restored++
	}
	b.WriteString(text[lastIdx:])

	return b.String(), restored
}

// restoreRunSplitTokens performs single-pass token replacement across a slice of
// contiguous XML text-run strings, handling tokens split across multiple runs.
func restoreRunSplitTokens(nodeTexts []string, pairs []tokenOrigPair) ([]string, int) {
	if len(nodeTexts) == 0 || len(pairs) == 0 {
		return nodeTexts, 0
	}

	nodeStarts := make([]int, len(nodeTexts))
	nodeEnds := make([]int, len(nodeTexts))
	var fullBuf strings.Builder
	for i, t := range nodeTexts {
		nodeStarts[i] = fullBuf.Len()
		fullBuf.WriteString(t)
		nodeEnds[i] = fullBuf.Len()
	}
	fullText := fullBuf.String()
	if len(fullText) == 0 {
		return nodeTexts, 0
	}

	type match struct {
		start int
		end   int
		orig  string
	}
	var matches []match
	for _, p := range pairs {
		if len(p.token) == 0 {
			continue
		}
		start := 0
		for {
			idx := strings.Index(fullText[start:], p.token)
			if idx == -1 {
				break
			}
			mStart := start + idx
			mEnd := mStart + len(p.token)
			matches = append(matches, match{start: mStart, end: mEnd, orig: p.orig})
			start = mEnd
		}
	}
	if len(matches) == 0 {
		return nodeTexts, 0
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].start == matches[j].start {
			return matches[i].end > matches[j].end
		}
		return matches[i].start < matches[j].start
	})

	var deduped []match
	lastEnd := -1
	for _, m := range matches {
		if m.start >= lastEnd {
			deduped = append(deduped, m)
			lastEnd = m.end
		}
	}

	updated := make([]string, len(nodeTexts))
	copy(updated, nodeTexts)

	for i := len(deduped) - 1; i >= 0; i-- {
		m := deduped[i]
		firstIdx := -1
		lastIdx := -1
		for ni := range nodeTexts {
			if nodeStarts[ni] == nodeEnds[ni] {
				continue
			}
			if firstIdx == -1 && m.start < nodeEnds[ni] {
				firstIdx = ni
			}
			if m.end <= nodeEnds[ni] {
				lastIdx = ni
				break
			}
		}
		if firstIdx == -1 || lastIdx == -1 {
			continue
		}
		localStart := m.start - nodeStarts[firstIdx]
		localEnd := m.end - nodeStarts[lastIdx]
		if firstIdx == lastIdx {
			updated[firstIdx] = updated[firstIdx][:localStart] + m.orig + updated[firstIdx][localEnd:]
		} else {
			updated[firstIdx] = updated[firstIdx][:localStart] + m.orig
			for k := firstIdx + 1; k < lastIdx; k++ {
				updated[k] = ""
			}
			updated[lastIdx] = updated[lastIdx][localEnd:]
		}
	}

	return updated, len(deduped)
}
