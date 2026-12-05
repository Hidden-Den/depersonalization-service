package restorer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"dep_service/internal/domain"
	"dep_service/internal/service/keymanager"
	"dep_service/pkg/audit"
	"dep_service/pkg/depmap"
	"dep_service/pkg/formats"
)

// Restorer handles reverse depersonalization of previously anonymized files using .depmap keys.
type Restorer struct {
	km    *keymanager.KeyManager
	audit *audit.AuditLogger
}

// RestorerService is an alias to Restorer for architectural consistency.
type RestorerService = Restorer

// New creates a new Restorer service.
func New(km ...*keymanager.KeyManager) *Restorer {
	var k *keymanager.KeyManager
	if len(km) > 0 && km[0] != nil {
		k = km[0]
	} else {
		k = keymanager.New()
	}
	al, _ := audit.DefaultLogger()
	return &Restorer{km: k, audit: al}
}

// SetAuditLogger sets the audit logger for the restorer.
func (r *Restorer) SetAuditLogger(l *audit.AuditLogger) {
	r.audit = l
}

// AuditLogger returns the configured audit logger.
func (r *Restorer) AuditLogger() *audit.AuditLogger {
	return r.audit
}

// Restore restores original sensitive data in inputPath using keyPath (.depmap),
// writing the restored file to destPath, and calling reporter with progress updates.
// It wraps invalid password with domain.ErrInvalidPassword and unsupported formats with domain.ErrUnsupportedFormat.
func (r *Restorer) Restore(ctx context.Context, opts domain.RestoreOptions, reporter domain.ProgressReporter) (res *domain.RestoreResult, err error) {
	inputPath := opts.InputPath
	keyPath := opts.KeyPath
	password := opts.Password
	destPath := opts.OutputPath

	var (
		sourceHash    string
		resultHash    string
		restoredCount int
	)

	defer func() {
		if r.audit == nil {
			return
		}
		status := "success"
		errMsg := ""
		if err != nil {
			if errors.Is(err, context.Canceled) || (ctx != nil && ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled)) {
				status = "canceled"
			} else {
				status = "error"
			}
			errMsg = err.Error()
		} else {
			if destPath != "" {
				resultHash, _ = audit.ComputeFileSHA256(destPath)
			}
		}

		_ = r.audit.Log(audit.AuditRecord{
			Operation:    "restore",
			SourceFile:   inputPath,
			SourceHash:   sourceHash,
			ResultFile:   destPath,
			ResultHash:   resultHash,
			RecordsCount: restoredCount,
			KeyCreated:   false,
			Status:       status,
			Error:        errMsg,
		})
	}()

	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if strings.TrimSpace(inputPath) == "" {
		return nil, errors.New("input file path cannot be empty")
	}
	if strings.TrimSpace(keyPath) == "" {
		return nil, errors.New("key file path cannot be empty")
	}

	inStat, err := os.Stat(inputPath)
	if err != nil {
		return nil, fmt.Errorf("input file not found: %w", err)
	}
	if inStat.IsDir() {
		return nil, fmt.Errorf("input path is a directory: %s", inputPath)
	}
	keyStat, err := os.Stat(keyPath)
	if err != nil {
		return nil, fmt.Errorf("key file not found: %w", err)
	}
	if keyStat.IsDir() {
		return nil, fmt.Errorf("key path is a directory: %s", keyPath)
	}

	sourceHash, _ = audit.ComputeFileSHA256(inputPath)

	ext := strings.ToLower(filepath.Ext(inputPath))
	if strings.TrimSpace(destPath) == "" {
		dir := filepath.Dir(inputPath)
		base := strings.TrimSuffix(filepath.Base(inputPath), filepath.Ext(inputPath))
		if strings.HasSuffix(base, "_anonymized") {
			base = strings.TrimSuffix(base, "_anonymized")
		}
		destPath = filepath.Join(dir, base+"_restored"+ext)
	}

	if restorePathsEqual(inputPath, destPath) {
		return nil, errors.New("output path cannot be the same as input path")
	}
	if restorePathsEqual(keyPath, destPath) {
		return nil, errors.New("output path cannot be the same as key path")
	}

	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	dm, err := depmap.LoadFile(keyPath, password)
	if err != nil {
		if errors.Is(err, depmap.ErrAuthenticationFailed) {
			return nil, fmt.Errorf("%w: %v", domain.ErrInvalidPassword, err)
		}
		return nil, fmt.Errorf("failed to load key file: %w", err)
	}

	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if ctx == nil {
		ctx = context.Background()
	}

	startTime := time.Now()

	// Detect magic bytes to prevent misrouting if file has an incorrect extension
	var header [4]byte
	if f, err := os.Open(inputPath); err == nil {
		_, _ = io.ReadFull(f, header[:])
		_ = f.Close()
	}
	isZip := bytes.Equal(header[:], []byte{'P', 'K', 0x03, 0x04})
	if (ext == ".csv" || ext == ".tsv" || ext == ".txt" || ext == ".text") && isZip {
		// File was saved with a text extension but contains a ZIP package (XLSX, ODS, or DOCX)
		origExt := strings.ToLower(filepath.Ext(dm.OriginalFileName))
		if origExt == ".xlsx" || origExt == ".xlsm" || origExt == ".xls" || origExt == ".xlsb" || origExt == "" {
			ext = ".xlsx"
		} else if origExt == ".ods" {
			ext = ".ods"
		} else if origExt == ".docx" {
			ext = ".docx"
		} else if origExt == ".odt" {
			ext = ".odt"
		} else {
			ext = ".xlsx"
		}
		// Adjust destPath extension if needed
		if filepath.Ext(destPath) != ext {
			destPath = strings.TrimSuffix(destPath, filepath.Ext(destPath)) + ext
		}
	}

	switch ext {
	case ".csv", ".tsv", ".xlsx", ".xlsm", ".xltx", ".xltm", ".ods", ".xods", ".docx", ".odt", ".txt", ".text":
	default:
		return nil, fmt.Errorf("%w: unsupported file extension for restoration: %s", domain.ErrUnsupportedFormat, ext)
	}

	destDir := filepath.Dir(destPath)
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create destination directory: %w", err)
	}
	tmpFile, err := os.CreateTemp(destDir, ".dep-restore-*"+ext)
	if err != nil {
		return nil, fmt.Errorf("failed to create temporary destination file: %w", err)
	}
	tmpDestPath := tmpFile.Name()
	tmpClosed := false
	closeTmp := func() error {
		if !tmpClosed {
			tmpClosed = true
			return tmpFile.Close()
		}
		return nil
	}
	cleanupTmp := func() {
		_ = closeTmp()
		_ = os.Remove(tmpDestPath)
	}

	switch ext {
	case ".csv", ".tsv":
		inFile, openErr := os.Open(inputPath)
		if openErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to open input file: %w", openErr)
		}
		defer inFile.Close()

		restoredCount, err = formats.RestoreCSV(ctx, inFile, tmpFile, dm, true)
		if err != nil {
			cleanupTmp()
			if errors.Is(err, context.Canceled) || (ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled)) {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("failed to restore csv: %w", err)
		}

	case ".xlsx", ".xlsm", ".xltx", ".xltm":
		if closeErr := closeTmp(); closeErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to prepare temporary file: %w", closeErr)
		}
		var onProg func(pct int, proc, total int)
		if reporter != nil {
			onProg = func(pct int, proc, total int) {
				reporter(proc, total, pct)
			}
		}
		restoredCount, err = formats.RestoreExcel(ctx, inputPath, tmpDestPath, dm, onProg)
		if err != nil {
			cleanupTmp()
			if errors.Is(err, context.Canceled) || (ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled)) {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("failed to restore excel: %w", err)
		}

	case ".ods", ".xods":
		inStat, statErr := os.Stat(inputPath)
		if statErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to stat input file: %w", statErr)
		}
		inFile, openErr := os.Open(inputPath)
		if openErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to open input file: %w", openErr)
		}
		defer inFile.Close()

		restoredCount, err = formats.RestoreODS(ctx, inFile, inStat.Size(), tmpFile, dm)
		if err != nil {
			cleanupTmp()
			if errors.Is(err, context.Canceled) || (ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled)) {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("failed to restore ods: %w", err)
		}

	case ".docx":
		inStat, statErr := os.Stat(inputPath)
		if statErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to stat input file: %w", statErr)
		}
		inFile, openErr := os.Open(inputPath)
		if openErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to open input file: %w", openErr)
		}
		defer inFile.Close()

		restoredCount, err = formats.RestoreDOCX(ctx, inFile, inStat.Size(), tmpFile, dm)
		if err != nil {
			cleanupTmp()
			if errors.Is(err, context.Canceled) || (ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled)) {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("failed to restore docx: %w", err)
		}

	case ".odt":
		inStat, statErr := os.Stat(inputPath)
		if statErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to stat input file: %w", statErr)
		}
		inFile, openErr := os.Open(inputPath)
		if openErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to open input file: %w", openErr)
		}
		defer inFile.Close()

		restoredCount, err = formats.RestoreODT(ctx, inFile, inStat.Size(), tmpFile, dm)
		if err != nil {
			cleanupTmp()
			if errors.Is(err, context.Canceled) || (ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled)) {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("failed to restore odt: %w", err)
		}

	case ".txt", ".text":
		inFile, openErr := os.Open(inputPath)
		if openErr != nil {
			cleanupTmp()
			return nil, fmt.Errorf("failed to open input file: %w", openErr)
		}
		defer inFile.Close()

		restoredCount, err = formats.RestoreTXT(ctx, inFile, tmpFile, dm)
		if err != nil {
			cleanupTmp()
			if errors.Is(err, context.Canceled) || (ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled)) {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("failed to restore txt: %w", err)
		}
	}

	if closeErr := closeTmp(); closeErr != nil {
		cleanupTmp()
		return nil, fmt.Errorf("failed to close destination file: %w", closeErr)
	}

	if ctx != nil && ctx.Err() != nil {
		cleanupTmp()
		return nil, ctx.Err()
	}

	if err := os.Rename(tmpDestPath, destPath); err != nil {
		cleanupTmp()
		return nil, fmt.Errorf("failed to finalize destination file: %w", err)
	}

	if reporter != nil {
		switch ext {
		case ".xlsx", ".xlsm", ".xltx", ".xltm":
			// RestoreExcel already reported 100% with accurate processed and total rows
		default:
			reporter(restoredCount, restoredCount, 100)
		}
	}

	durationMs := time.Since(startTime).Milliseconds()

	return &domain.RestoreResult{
		Success:       true,
		InputPath:     inputPath,
		KeyPath:       keyPath,
		OutputPath:    destPath,
		RestoredCells: restoredCount,
		DurationMs:    durationMs,
	}, nil
}

func restorePathsEqual(a, b string) bool {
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
