package formats

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"dep_service/internal/domain"
	"dep_service/pkg/depmap"
)

var (
	maxArchiveEntryBytes    int64 = 1024 * 1024 * 1024               // 1 GiB per XML archive entry
	maxArchiveTotalXMLBytes int64 = 2 * 1024 * 1024 * 1024           // 2 GiB cumulative XML budget per archive
	maxMimetypeEntryBytes   int64 = 1024                             // 1 KiB for ODF mimetype
	maxPDFInputBytes        int64 = domain.MaxPDFInteractiveFileSize // 100 MiB
)

func readLimited(r io.Reader, maxBytes int64, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s exceeds maximum allowed size (%d bytes)", name, maxBytes)
	}
	return data, nil
}

func readLimitedWithBudget(r io.Reader, entryMax int64, remaining *int64, name string) ([]byte, error) {
	if remaining != nil && *remaining <= 0 {
		return nil, fmt.Errorf("%s exceeds maximum total archive XML size (%d bytes)", name, maxArchiveTotalXMLBytes)
	}
	limit := entryMax
	if remaining != nil && *remaining < limit {
		limit = *remaining
	}
	data, err := readLimited(r, limit, name)
	if err != nil {
		return nil, err
	}
	if remaining != nil {
		*remaining -= int64(len(data))
	}
	return data, nil
}

var reBracketedTokenInText = regexp.MustCompile(`\[[\p{L}\p{N}_]+\]`)

// reIssuedTokenInText matches only the token shape this app writes ("[ФИО_0001]",
// "[Грейд_8782]"): free-text search must skip those, but not "[at]" or "[dot]" inside
// an obfuscated e-mail.
var reIssuedTokenInText = regexp.MustCompile(`\[\p{L}[\p{L}\p{N}]*(?:_\p{L}[\p{L}\p{N}]*)*_\d{4,}\]`)

// RestoreCellString checks if val can be restored via dm.
// 1. Exact match: dm.Get(val) or dm.Get(trimmed)
// 2. Substring match: finds bracketed tokens [Type_XXXX] in val and replaces them with their original values if found in dm.
func RestoreCellString(val string, dm *depmap.DepMap) (string, bool) {
	if dm == nil || len(dm.Mapping) == 0 || val == "" {
		return val, false
	}

	// 1. Exact match
	if orig, ok := dm.Get(val); ok {
		return orig, true
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(val, "\ufeff"))
	if trimmed != val {
		if orig, ok := dm.Get(trimmed); ok {
			return orig, true
		}
	}

	// 2. Substring token replacement for bracketed tokens [Type_XXXX]
	matches := reBracketedTokenInText.FindAllString(val, -1)
	if len(matches) == 0 {
		return val, false
	}

	restored := val
	modified := false
	for _, m := range matches {
		if orig, ok := dm.Get(m); ok {
			restored = strings.ReplaceAll(restored, m, orig)
			modified = true
		}
	}
	return restored, modified
}
