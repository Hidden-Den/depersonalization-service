package formats

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"

	"dep_service/pkg/depmap"
)

// RestoreTXT restores de-identified plain text files by looking up tokens in dm.Mapping.
func RestoreTXT(ctx context.Context, r io.Reader, w io.Writer, dm *depmap.DepMap) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if dm == nil {
		return 0, errors.New("depmap cannot be nil")
	}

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

	scanner := bufio.NewScanner(r)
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

		if len(pairs) > 0 {
			replaced, count := replaceTokensSinglePass(line, pairs)
			if count > 0 {
				newLine = replaced
				restoredCount += count
			} else if orig, ok := dm.Get(line); ok {
				newLine = orig
				restoredCount++
			}
		} else if orig, ok := dm.Get(line); ok {
			newLine = orig
			restoredCount++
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
