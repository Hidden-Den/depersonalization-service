package pathutil

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// PathsEqual reports whether a and b refer to the same file path,
// checking cleaned absolute paths (case-insensitively on Windows/macOS)
// and falling back to os.SameFile when both paths exist.
func PathsEqual(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if absA, err := filepath.Abs(ca); err == nil {
		ca = absA
	}
	if absB, err := filepath.Abs(cb); err == nil {
		cb = absB
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		if strings.EqualFold(ca, cb) {
			return true
		}
	} else if ca == cb {
		return true
	}
	sa, errA := os.Stat(ca)
	sb, errB := os.Stat(cb)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}
