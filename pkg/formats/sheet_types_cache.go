package formats

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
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
	key, ok := makeSheetTypesCacheKey(path, sheetName)
	if !ok || len(types) == 0 {
		return
	}
	cp := make([]ColumnType, len(types))
	copy(cp, types)

	sheetTypesCacheMu.Lock()
	defer sheetTypesCacheMu.Unlock()
	for i := range sheetTypesCacheEntries {
		if sheetTypesCacheEntries[i].key == key {
			sheetTypesCacheEntries[i].types = cp
			return
		}
	}
	if len(sheetTypesCacheEntries) >= sheetTypesCacheMaxEntries {
		copy(sheetTypesCacheEntries, sheetTypesCacheEntries[1:])
		sheetTypesCacheEntries[len(sheetTypesCacheEntries)-1] = sheetTypesCacheEntry{key: key, types: cp}
		return
	}
	sheetTypesCacheEntries = append(sheetTypesCacheEntries, sheetTypesCacheEntry{key: key, types: cp})
}
