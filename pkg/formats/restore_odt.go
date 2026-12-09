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

	"dep_service/pkg/depmap"
)

// RestoreODT reads an anonymized ODT document from r, replaces semantic tokens with their original
// values according to dm, writes the restored document to w, and returns the count of restored entities.
func RestoreODT(ctx context.Context, r io.ReaderAt, size int64, w io.Writer, dm *depmap.DepMap) (int, error) {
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
		return 0, fmt.Errorf("failed to open odt zip: %w", err)
	}

	pairs := odtRestorePairs(dm)

	restoredCount := 0
	updatedXMLs := make(map[string][]byte)
	remainingXML := maxArchiveTotalXMLBytes

	for _, f := range zr.File {
		select {
		case <-ctx.Done():
			return restoredCount, ctx.Err()
		default:
		}

		if !isODTTextXML(f.Name) {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			return restoredCount, fmt.Errorf("failed to open %s: %w", f.Name, err)
		}
		data, err := readLimitedWithBudget(rc, maxArchiveEntryBytes, &remainingXML, f.Name)
		_ = rc.Close()
		if err != nil {
			return restoredCount, fmt.Errorf("failed to read %s: %w", f.Name, err)
		}

		blocks, err := parseODTXML(data)
		if err != nil {
			return restoredCount, fmt.Errorf("failed to parse %s: %w", f.Name, err)
		}

		paras := extractODTParagraphsFromBlocks(blocks)
		replacements, count := restoreODTParagraphs(paras, pairs)
		restoredCount += count

		newXML := applyReplacements(data, replacements)
		updatedXMLs[f.Name] = newXML
	}

	// Repack output zip
	zw := zip.NewWriter(w)

	// mimetype must be first uncompressed
	for _, f := range zr.File {
		if f.Name == "mimetype" {
			rc, err := f.Open()
			if err != nil {
				_ = zw.Close()
				return restoredCount, fmt.Errorf("failed to open mimetype: %w", err)
			}
			mimeData, err := readLimited(rc, maxMimetypeEntryBytes, "mimetype")
			_ = rc.Close()
			if err != nil {
				_ = zw.Close()
				return restoredCount, fmt.Errorf("failed to read mimetype: %w", err)
			}
			h := &zip.FileHeader{
				Name:   "mimetype",
				Method: zip.Store,
			}
			fw, err := zw.CreateHeader(h)
			if err != nil {
				_ = zw.Close()
				return restoredCount, fmt.Errorf("failed to create mimetype header: %w", err)
			}
			if _, err := fw.Write(mimeData); err != nil {
				_ = zw.Close()
				return restoredCount, fmt.Errorf("failed to copy mimetype: %w", err)
			}
			break
		}
	}

	for _, f := range zr.File {
		select {
		case <-ctx.Done():
			_ = zw.Close()
			return restoredCount, ctx.Err()
		default:
		}

		if f.Name == "mimetype" {
			continue
		}

		if updatedData, ok := updatedXMLs[f.Name]; ok {
			h := &zip.FileHeader{
				Name:   f.Name,
				Method: zip.Deflate,
			}
			fw, err := zw.CreateHeader(h)
			if err != nil {
				_ = zw.Close()
				return restoredCount, fmt.Errorf("failed to create zip entry %s: %w", f.Name, err)
			}
			if _, err := fw.Write(updatedData); err != nil {
				_ = zw.Close()
				return restoredCount, fmt.Errorf("failed to write zip entry %s: %w", f.Name, err)
			}
		} else {
			if err := zw.Copy(f); err != nil {
				_ = zw.Close()
				return restoredCount, fmt.Errorf("failed to copy untouched zip entry %s: %w", f.Name, err)
			}
		}
	}

	if err := zw.Close(); err != nil {
		return restoredCount, fmt.Errorf("failed to close restored odt zip writer: %w", err)
	}

	return restoredCount, nil
}

// odtRestorePairs lists the key's tokens, longest first, so a token is never
// restored inside a longer one.
func odtRestorePairs(dm *depmap.DepMap) []tokenOrigPair {
	var pairs []tokenOrigPair
	for k, v := range dm.Mapping {
		if k != "" {
			pairs = append(pairs, tokenOrigPair{token: k, orig: v})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if len(pairs[i].token) == len(pairs[j].token) {
			return pairs[i].token < pairs[j].token
		}
		return len(pairs[i].token) > len(pairs[j].token)
	})
	return pairs
}

// restoreODTParagraphs returns the replacements that put the originals back
// into the text nodes of ODT paragraphs, and the number of tokens restored.
func restoreODTParagraphs(paras []odtParagraph, pairs []tokenOrigPair) ([]textReplacement, int) {
	var replacements []textReplacement
	restored := 0
	for _, p := range paras {
		if len(p.nodes) == 0 || len(pairs) == 0 {
			continue
		}
		// Process contiguous non-element text runs so element nodes (<text:s/>, <text:tab/>, etc.) stay intact.
		for start := 0; start < len(p.nodes); {
			if p.nodes[start].isElement {
				start++
				continue
			}
			end := start + 1
			for end < len(p.nodes) && !p.nodes[end].isElement {
				end++
			}
			spanNodes := p.nodes[start:end]
			origTexts := make([]string, len(spanNodes))
			for i, n := range spanNodes {
				origTexts[i] = n.text
			}
			newTexts, count := restoreRunSplitTokens(origTexts, pairs)
			if count > 0 {
				restored += count
				for i, n := range spanNodes {
					if newTexts[i] == n.text {
						continue
					}
					var escBuf bytes.Buffer
					_ = xml.EscapeText(&escBuf, []byte(newTexts[i]))
					replacements = append(replacements, textReplacement{
						start:   int(n.startOffset),
						end:     int(n.endOffset),
						newText: escBuf.Bytes(),
					})
				}
			}
			start = end
		}
	}
	return replacements, restored
}
