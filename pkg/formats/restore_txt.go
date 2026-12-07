package formats

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"dep_service/pkg/depmap"
)

var reTXTBracketToken = regexp.MustCompile(`\[[А-ЯЁа-яёA-Za-z0-9_]+\]`)

// RestoreTXT restores de-identified plain text files by looking up tokens in dm.Mapping.
func RestoreTXT(ctx context.Context, r io.Reader, w io.Writer, dm *depmap.DepMap) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if dm == nil {
		return 0, errors.New("depmap cannot be nil")
	}

	src, err := newTXTStreamSourceWithMode(r, false)
	if err != nil {
		return 0, err
	}
	decodedReader, err := src.openReader()
	if err != nil {
		return 0, err
	}

	scanner := bufio.NewScanner(decodedReader)
	scanner.Buffer(make([]byte, 64*1024), maxTXTLineBytes)
	writer := bufio.NewWriter(w)
	defer writer.Flush()

	restoredCount := 0
	firstLine := true

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return restoredCount, ctx.Err()
		default:
		}

		line := scanner.Text()
		newLine := line
		lineRestored := 0

		if matches := reTXTBracketToken.FindAllStringIndex(line, -1); len(matches) > 0 {
			var b strings.Builder
			lastIdx := 0
			for _, m := range matches {
				tok := line[m[0]:m[1]]
				if orig, ok := dm.Get(tok); ok {
					if b.Cap() == 0 {
						b.Grow(len(line))
					}
					b.WriteString(line[lastIdx:m[0]])
					b.WriteString(orig)
					lastIdx = m[1]
					lineRestored++
				}
			}
			if lineRestored > 0 {
				b.WriteString(line[lastIdx:])
				newLine = b.String()
				restoredCount += lineRestored
			}
		}
		if lineRestored == 0 {
			if orig, ok := dm.Get(line); ok {
				newLine = orig
				restoredCount++
			}
		}

		if !firstLine {
			if _, err := writer.WriteString("\n"); err != nil {
				return restoredCount, err
			}
		}
		if _, err := writer.WriteString(newLine); err != nil {
			return restoredCount, err
		}
		firstLine = false
	}

	if err := scanner.Err(); err != nil {
		return restoredCount, fmt.Errorf("error reading txt stream: %w", err)
	}
	if err := writer.Flush(); err != nil {
		return restoredCount, fmt.Errorf("error flushing restored txt stream: %w", err)
	}

	return restoredCount, nil
}
