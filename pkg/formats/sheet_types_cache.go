package formats

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const sheetTypesCacheMaxEntries = 32

type sheetTypesCacheKey struct {
	path      string
	sha256Hex string
	size      int64
	sheetName string
}

type sheetTypesCacheEntry struct {
	key   sheetTypesCacheKey
	types []ColumnType
	// hints are the free-text hints found together with types; hasHints tells an entry
	// stored by SetCachedSheetColumnInfo from one that has types only.
	hints    []ColumnTextHint
	hasHints bool
}

var (
	sheetTypesCacheMu      sync.Mutex
	sheetTypesCacheEntries []sheetTypesCacheEntry
)

func makeSheetTypesCacheKey(path, sheetName string) (sheetTypesCacheKey, bool) {
	if path == "" {
		return sheetTypesCacheKey{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return sheetTypesCacheKey{}, false
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return sheetTypesCacheKey{}, false
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sheetTypesCacheKey{}, false
	}
	return sheetTypesCacheKey{
		path:      filepath.Clean(path),
		sha256Hex: hex.EncodeToString(h.Sum(nil)),
		size:      stat.Size(),
		sheetName: sheetName,
	}, true
}

// GetCachedSheetColumnTypes returns cached column types for an unmodified file+sheet,
// storing only []ColumnType metadata (never cell values).
func GetCachedSheetColumnTypes(path, sheetName string) ([]ColumnType, bool) {
	key, ok := makeSheetTypesCacheKey(path, sheetName)
	if !ok {
		return nil, false
	}
	sheetTypesCacheMu.Lock()
	defer sheetTypesCacheMu.Unlock()
	for i := len(sheetTypesCacheEntries) - 1; i >= 0; i-- {
		if sheetTypesCacheEntries[i].key == key {
			cp := make([]ColumnType, len(sheetTypesCacheEntries[i].types))
			copy(cp, sheetTypesCacheEntries[i].types)
			return cp, true
		}
	}
	return nil, false
}

// SetCachedSheetColumnTypes caches resolved column types for an unmodified file+sheet.
func SetCachedSheetColumnTypes(path, sheetName string, types []ColumnType) {
	setCachedSheetEntry(path, sheetName, types, nil, false)
}

// GetCachedSheetColumnInfo returns the cached column types and free-text hints of an
// unmodified file+sheet; ok is false when the entry was stored without hints.
func GetCachedSheetColumnInfo(path, sheetName string) ([]ColumnType, []ColumnTextHint, bool) {
	key, ok := makeSheetTypesCacheKey(path, sheetName)
	if !ok {
		return nil, nil, false
	}
	sheetTypesCacheMu.Lock()
	defer sheetTypesCacheMu.Unlock()
	for i := len(sheetTypesCacheEntries) - 1; i >= 0; i-- {
		if e := sheetTypesCacheEntries[i]; e.key == key {
			if !e.hasHints {
				return nil, nil, false
			}
			return slices.Clone(e.types), cloneHints(e.hints), true
		}
	}
	return nil, nil, false
}

// SetCachedSheetColumnInfo caches column types with their free-text hints (counts and
// categories only, never cell values).
func SetCachedSheetColumnInfo(path, sheetName string, types []ColumnType, hints []ColumnTextHint) {
	setCachedSheetEntry(path, sheetName, types, hints, true)
}

func cloneHints(hints []ColumnTextHint) []ColumnTextHint {
	if hints == nil {
		return nil
	}
	out := make([]ColumnTextHint, len(hints))
	for i, h := range hints {
		h.Categories = slices.Clone(h.Categories)
		out[i] = h
	}
	return out
}

func setCachedSheetEntry(path, sheetName string, types []ColumnType, hints []ColumnTextHint, hasHints bool) {
	key, ok := makeSheetTypesCacheKey(path, sheetName)
	if !ok || len(types) == 0 {
		return
	}
	entry := sheetTypesCacheEntry{key: key, types: slices.Clone(types), hints: cloneHints(hints), hasHints: hasHints}

	sheetTypesCacheMu.Lock()
	defer sheetTypesCacheMu.Unlock()
	for i := range sheetTypesCacheEntries {
		if sheetTypesCacheEntries[i].key == key {
			sheetTypesCacheEntries[i] = entry
			return
		}
	}
	if len(sheetTypesCacheEntries) >= sheetTypesCacheMaxEntries {
		copy(sheetTypesCacheEntries, sheetTypesCacheEntries[1:])
		sheetTypesCacheEntries[len(sheetTypesCacheEntries)-1] = entry
		return
	}
	sheetTypesCacheEntries = append(sheetTypesCacheEntries, entry)
}
