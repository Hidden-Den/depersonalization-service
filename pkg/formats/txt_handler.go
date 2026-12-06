package formats

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

const maxTXTLineBytes = 10 * 1024 * 1024 // 10 MB per line

// maxTXTIndexBufferBytes caps buffering when building PersonIndex on non-seekable text streams.
var maxTXTIndexBufferBytes int64 = 64 * 1024 * 1024

func indexTXTReader(ctx context.Context, r io.Reader) (*detector.PersonIndex, error) {
	idx := detector.NewPersonIndex()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), maxTXTLineBytes)
	for sc.Scan() {
		if ctx != nil {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			default:
			}
		}
		idx.AddText(sc.Text())
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("error scanning text stream for person index: %w", err)
	}
	return idx, nil
}

func buildTXTPersonIndexAndReset(ctx context.Context, r io.Reader, buildIdx bool) (io.Reader, *detector.PersonIndex, error) {
	if !buildIdx {
		return r, nil, nil
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		startPos, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			idx, scanErr := indexTXTReader(ctx, rs)
			if scanErr != nil {
				return nil, nil, scanErr
			}
			if _, seekErr := rs.Seek(startPos, io.SeekStart); seekErr != nil {
				return nil, nil, fmt.Errorf("error rewinding text stream: %w", seekErr)
			}
			return rs, idx, nil
		}
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, io.LimitReader(r, maxTXTIndexBufferBytes+1)); err != nil {
		return nil, nil, fmt.Errorf("error buffering text stream: %w", err)
	}
	data := buf.Bytes()
	if int64(len(data)) > maxTXTIndexBufferBytes {
		return nil, nil, fmt.Errorf("non-seekable text stream exceeds %d-byte limit for person indexing", maxTXTIndexBufferBytes)
	}
	idx, err := indexTXTReader(ctx, bytes.NewReader(data))
	if err != nil {
		return nil, nil, err
	}
	return bytes.NewReader(data), idx, nil
}

// TXTHandler processes plain text (.txt) files with DLP-safe semantic tokenization.
type TXTHandler struct {
	Anon *anonymizer.Anonymizer
}

// NewTXTHandler creates a new TXTHandler with the given Anonymizer.
func NewTXTHandler(anon *anonymizer.Anonymizer) *TXTHandler {
	return &TXTHandler{Anon: anon}
}

// SupportedExtensions returns extensions handled by TXTHandler.
func (h *TXTHandler) SupportedExtensions() []string {
	return []string{".txt", ".text"}
}

// Process reads plain text line-by-line, detects PII entities, replaces them with semantic tokens, and writes to w.
func (h *TXTHandler) Process(ctx context.Context, r io.Reader, w io.Writer, options map[string]interface{}) error {
	if ctx == nil {
		ctx = context.Background()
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
	if dm != nil {
		dm.Mode = string(domain.StrategySemanticTokens)
	}

	disabled := getDisabledEntityTypes(options)

	passReader, personIdx, err := buildTXTPersonIndexAndReset(ctx, r, !disabled["FIO"])
	if err != nil {
		return err
	}

	scanner := bufio.NewScanner(passReader)
	scanner.Buffer(make([]byte, 64*1024), maxTXTLineBytes)
	writer := bufio.NewWriter(w)
	defer writer.Flush()

	firstLine := true
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		line := scanner.Text()
		matches := detector.FindTextMatchesInContext(line, disabled, personIdx)
		if len(matches) == 0 {
			if !firstLine {
				if _, err := writer.WriteString("\n"); err != nil {
					return err
				}
			}
			if _, err := writer.WriteString(line); err != nil {
				return err
			}
			firstLine = false
			continue
		}

		// Sort matches descending by start to replace without invalidating offsets
		sort.Slice(matches, func(i, j int) bool {
			return matches[i].Start > matches[j].Start
		})

		newLine := line
		for _, m := range matches {
			if m.Start < 0 || m.End > len(newLine) || m.Start >= m.End {
				continue
			}
			origVal := newLine[m.Start:m.End]
			tokenType := entityTypeToTokenType(string(m.EntityType))
			replacement := ts.GenerateToken(tokenType, origVal)
			if dm != nil {
				dm.Put(replacement, origVal)
			}

			newLine = newLine[:m.Start] + replacement + newLine[m.End:]
		}

		if !firstLine {
			if _, err := writer.WriteString("\n"); err != nil {
				return err
			}
		}
		if _, err := writer.WriteString(newLine); err != nil {
			return err
		}
		firstLine = false
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("error reading text stream: %w", err)
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("error flushing text stream: %w", err)
	}

	return nil
}

// Inspect reads plain text line-by-line, detects PII entities, counts them, and builds structured previews.
func (h *TXTHandler) Inspect(r io.Reader) (int, []EntityCount, []DocxTextSnippet, []TextParagraphPreview, []TextDocumentBlock, error) {
	if r == nil {
		return 0, nil, nil, nil, nil, errors.New("reader cannot be nil")
	}

	passReader, personIdx, err := buildTXTPersonIndexAndReset(context.Background(), r, true)
	if err != nil {
		return 0, nil, nil, nil, nil, err
	}

	ts := anonymizer.NewTokenSession("")
	scanner := bufio.NewScanner(passReader)
	scanner.Buffer(make([]byte, 64*1024), maxTXTLineBytes)
	lineCount := 0
	counts := make(map[string]int)
	var snippets []DocxTextSnippet
	var paragraphPreviews []TextParagraphPreview
	var documentBlocks []TextDocumentBlock

	for scanner.Scan() {
		line := scanner.Text()
		lineCount++

		matches := findDocxSensitiveMatches(line, personIdx)
		for _, m := range matches {
			counts[m.entityType]++
			if len(snippets) < 50 {
				tokenVal := ts.GenerateToken(EntityTypeToTokenType(m.entityType), m.value)
				snippets = append(snippets, DocxTextSnippet{
					Original:   m.value,
					Anonymized: tokenVal,
					Type:       m.entityType,
				})
			}
		}

		segments := buildParagraphSegments(line, matches, ts)
		preview := TextParagraphPreview{
			Index:    lineCount,
			Segments: segments,
		}
		paragraphPreviews = append(paragraphPreviews, preview)
		documentBlocks = append(documentBlocks, TextDocumentBlock{
			Type:     "paragraph",
			Index:    lineCount,
			Segments: segments,
		})
	}

	if err := scanner.Err(); err != nil {
		return 0, nil, nil, nil, nil, fmt.Errorf("error reading text stream: %w", err)
	}

	var entitiesCounts []EntityCount
	for t, c := range counts {
		entitiesCounts = append(entitiesCounts, EntityCount{
			Type:  t,
			Count: c,
		})
	}
	sort.Slice(entitiesCounts, func(i, j int) bool {
		if entitiesCounts[i].Count != entitiesCounts[j].Count {
			return entitiesCounts[i].Count > entitiesCounts[j].Count
		}
		return entitiesCounts[i].Type < entitiesCounts[j].Type
	})

	return lineCount, entitiesCounts, snippets, paragraphPreviews, documentBlocks, nil
}
