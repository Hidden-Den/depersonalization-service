package desktop

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	goruntime "runtime"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"dep_service/internal/domain"
	"dep_service/internal/service/inspector"
	"dep_service/internal/service/keymanager"
	"dep_service/internal/service/preview"
	"dep_service/internal/service/processor"
	"dep_service/internal/service/restorer"
	"dep_service/internal/version"
	"dep_service/pkg/audit"
	"dep_service/pkg/depmap"
	"dep_service/pkg/workload"
	"dep_service/pkg/ziputil"
)

// DesktopApp is the presentation adapter struct bound to the Wails runtime.
type DesktopApp struct {
	ctx         context.Context
	insp        *inspector.Inspector
	prev        *preview.PreviewService
	proc        *processor.Processor
	rest        *restorer.Restorer
	km          *keymanager.KeyManager
	audit       *audit.AuditLogger
	auditMu     sync.Mutex
	cancelMu    sync.Mutex
	cancel      context.CancelFunc
	isRunning   bool
	isCanceling bool
	catMu       sync.Mutex
	catSeq      uint64
	catCancels  map[uint64]context.CancelFunc
}

// New creates a new DesktopApp instance wired with the provided services.
func New(
	insp *inspector.Inspector,
	prev *preview.PreviewService,
	proc *processor.Processor,
	rest *restorer.Restorer,
	km *keymanager.KeyManager,
	al ...*audit.AuditLogger,
) *DesktopApp {
	if km == nil {
		km = keymanager.New()
	}
	if insp == nil {
		insp = inspector.New()
	}
	if prev == nil {
		prev = preview.New()
	}
	var auditLog *audit.AuditLogger
	if len(al) > 0 && al[0] != nil {
		auditLog = al[0]
	} else {
		auditLog, _ = audit.DefaultLogger()
	}

	if proc == nil {
		proc = processor.New(km, insp)
	}
	if auditLog != nil {
		proc.SetAuditLogger(auditLog)
	}

	if rest == nil {
		rest = restorer.New(km)
	}
	if auditLog != nil {
		rest.SetAuditLogger(auditLog)
	}

	return &DesktopApp{
		insp:  insp,
		prev:  prev,
		proc:  proc,
		rest:  rest,
		km:    km,
		audit: auditLog,
	}
}

// background runs a heavy operation at lowered thread priority so that the interface and other
// programs stay responsive.
func background[T any](fn func() (T, error)) (res T, err error) {
	workload.Run(func() { res, err = fn() })
	return res, err
}

// Startup is called at application startup by Wails.
func (a *DesktopApp) Startup(ctx context.Context) {
	a.ctx = ctx
}

// Shutdown clears in-memory PII caches when the application closes.
func (a *DesktopApp) Shutdown(ctx context.Context) {
	if a.prev != nil {
		a.prev.ClearCache()
	}
}

// ClearPreviewCache drops cached PersonIndex data from memory when a file is closed.
func (a *DesktopApp) ClearPreviewCache() {
	if a.prev != nil {
		a.prev.ClearCache()
	}
}

// GetAppInfo returns system environment metadata (current operating system, architecture, app version).
func (a *DesktopApp) GetAppInfo() map[string]string {
	return map[string]string{
		"version": "v" + version.Version,
		"os":      detectOS(),
		"arch":    goruntime.GOARCH,
	}
}

// InspectFile inspects the given file and returns its domain.FileInfo.
func (a *DesktopApp) InspectFile(path string) (*domain.FileInfo, error) {
	defer func() {
		// Return heap pages of the finished heavy operation to the OS (FreeOSMemory forces a GC).
		debug.FreeOSMemory()
	}()
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	info, err := background(func() (*domain.FileInfo, error) { return a.insp.Inspect(ctx, path) })
	if err == nil && a.prev != nil {
		a.prev.ClearCache()
	}
	return info, err
}

// GetFileBase64 reads the file at path and returns its contents encoded as a base64 string.
func (a *DesktopApp) GetFileBase64(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("failed to open file: %w", err)
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("failed to stat file: %w", err)
	}
	if stat.Size() > domain.MaxBase64PreviewFileSize {
		return "", fmt.Errorf("%w: размер файла превышает лимит безопасности для предпросмотра (100 МБ)", domain.ErrFileTooLarge)
	}

	limited := io.LimitReader(f, domain.MaxBase64PreviewFileSize+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}
	if int64(len(data)) > domain.MaxBase64PreviewFileSize {
		return "", fmt.Errorf("%w: размер файла превышает лимит безопасности для предпросмотра (100 МБ)", domain.ErrFileTooLarge)
	}

	return base64.StdEncoding.EncodeToString(data), nil
}

// GetSheetRows fetches a paginated window of rows for a specific sheet.
func (a *DesktopApp) GetSheetRows(path, sheetName string, offset, limit int, salt string, disabledCols []int) ([]domain.PreviewRow, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return background(func() ([]domain.PreviewRow, error) {
		return a.prev.GetSheetRows(ctx, path, sheetName, offset, limit, salt, disabledCols)
	})
}

// GetSheetRowsWithModes fetches a paginated window of rows for a specific sheet,
// applying both disabledCols and manual freeTextCols (1-based column indices).
func (a *DesktopApp) GetSheetRowsWithModes(path, sheetName string, offset, limit int, salt string, disabledCols, freeTextCols []int) ([]domain.PreviewRow, error) {
	return a.GetSheetRowsWithOptions(path, sheetName, offset, limit, salt, domain.PreviewOptions{
		DisabledCols: disabledCols,
		FreeTextCols: freeTextCols,
	})
}

// GetSheetRowsWithOptions fetches a paginated window of rows for a specific sheet,
// applying disabledCols, manual freeTextCols, and per-column free-text category exclusions.
func (a *DesktopApp) GetSheetRowsWithOptions(path, sheetName string, offset, limit int, salt string, opts domain.PreviewOptions) ([]domain.PreviewRow, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return background(func() ([]domain.PreviewRow, error) {
		return a.prev.GetSheetRowsWithOptions(ctx, path, sheetName, offset, limit, salt, opts)
	})
}

// GetFreeTextCategories scans every data row of colIndex (1-based) in sheetName
// and returns detected PII categories with fragment counts.
func (a *DesktopApp) GetFreeTextCategories(path, sheetName string, colIndex int) ([]domain.CategoryCount, error) {
	baseCtx := a.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	a.catMu.Lock()
	opCtx, cancel := context.WithCancel(baseCtx)
	a.catSeq++
	id := a.catSeq
	if a.catCancels == nil {
		a.catCancels = make(map[uint64]context.CancelFunc)
	}
	a.catCancels[id] = cancel
	a.catMu.Unlock()
	defer func() {
		a.catMu.Lock()
		delete(a.catCancels, id)
		a.catMu.Unlock()
		cancel()
	}()

	return background(func() ([]domain.CategoryCount, error) {
		return a.prev.GetFreeTextCategories(opCtx, path, sheetName, colIndex)
	})
}

// CancelFreeTextCategories cancels any in-flight GetFreeTextCategories scans.
func (a *DesktopApp) CancelFreeTextCategories() {
	a.catMu.Lock()
	defer a.catMu.Unlock()
	for id, cancel := range a.catCancels {
		cancel()
		delete(a.catCancels, id)
	}
}

// ProcessFileWithOptions processes the input file with full domain.ProcessOptions.
func (a *DesktopApp) ProcessFileWithOptions(opts domain.ProcessOptions) (*domain.ProcessResult, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	a.cancelMu.Lock()
	if a.isRunning {
		a.cancelMu.Unlock()
		return nil, fmt.Errorf("операция уже выполняется, дождитесь завершения или отмените её")
	}
	a.isRunning = true
	a.isCanceling = false
	opCtx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.cancelMu.Unlock()
	defer func() {
		a.cancelMu.Lock()
		a.isRunning = false
		a.isCanceling = false
		a.cancel = nil
		a.cancelMu.Unlock()
		cancel()
		// Return heap pages of the finished heavy operation to the OS (FreeOSMemory forces a GC).
		debug.FreeOSMemory()
	}()

	reporter := newProcessProgressReporter(a.ctx)
	return background(func() (*domain.ProcessResult, error) { return a.proc.Process(opCtx, opts, reporter) })
}

// CancelCurrentOperation cancels the currently active processing or restoration operation.
func (a *DesktopApp) CancelCurrentOperation() {
	a.cancelMu.Lock()
	defer a.cancelMu.Unlock()
	if a.cancel != nil {
		a.isCanceling = true
		a.cancel()
	}
}

// InspectKeyFile inspects a .depmap key file, validates its header, and tests password if provided.
func (a *DesktopApp) InspectKeyFile(keyPath, password string) (*domain.KeyFileInfo, error) {
	defer func() {
		// Return heap pages of the finished heavy operation to the OS (FreeOSMemory forces a GC).
		debug.FreeOSMemory()
	}()
	info, err := a.km.InspectKey(keyPath, password)
	if err != nil {
		if info != nil && !info.Valid {
			return info, nil
		}
		return nil, err
	}
	return info, nil
}

// RestoreFileTo restores original personal data in inputPath using keyPath (.depmap),
// writing the restored file to destPath, and emitting restore-progress events.
func (a *DesktopApp) RestoreFileTo(inputPath, keyPath, password, destPath string) (*domain.RestoreResult, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}

	a.cancelMu.Lock()
	if a.isRunning {
		a.cancelMu.Unlock()
		return nil, fmt.Errorf("операция уже выполняется, дождитесь завершения или отмените её")
	}
	a.isRunning = true
	a.isCanceling = false
	opCtx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.cancelMu.Unlock()
	defer func() {
		a.cancelMu.Lock()
		a.isRunning = false
		a.isCanceling = false
		a.cancel = nil
		a.cancelMu.Unlock()
		cancel()
		// Return heap pages of the finished heavy operation to the OS (FreeOSMemory forces a GC).
		debug.FreeOSMemory()
	}()

	reporter := newRestoreProgressReporter(a.ctx)
	opts := domain.RestoreOptions{
		InputPath:  inputPath,
		KeyPath:    keyPath,
		Password:   password,
		OutputPath: destPath,
	}

	return background(func() (*domain.RestoreResult, error) { return a.rest.Restore(opCtx, opts, reporter) })
}

// SetClipboardText sets plain text to the OS clipboard using the Wails runtime.
func (a *DesktopApp) SetClipboardText(text string) (bool, error) {
	if a.ctx != nil {
		err := runtime.ClipboardSetText(a.ctx, text)
		if err != nil {
			return false, err
		}
		return true, nil
	}
	return false, fmt.Errorf("context not initialized")
}

func (a *DesktopApp) getAuditLogger() (*audit.AuditLogger, error) {
	a.auditMu.Lock()
	defer a.auditMu.Unlock()
	if a.audit == nil {
		al, err := audit.DefaultLogger()
		if err != nil {
			return nil, err
		}
		a.audit = al
	}
	return a.audit, nil
}

// GetAuditRecords returns the recent audit records up to limit (newest first).
func (a *DesktopApp) GetAuditRecords(limit int) ([]audit.AuditRecord, error) {
	al, err := a.getAuditLogger()
	if err != nil {
		return nil, err
	}
	return al.ReadRecent(limit)
}

// ExportAuditLog exports the entire audit log to destPath.
func (a *DesktopApp) ExportAuditLog(destPath string) error {
	al, err := a.getAuditLogger()
	if err != nil {
		return err
	}
	return al.ExportTo(destPath)
}

// ValidateKeyPassword checks password against key security policy requirements.
func (a *DesktopApp) ValidateKeyPassword(password string) domain.PasswordValidationResult {
	trimmed := strings.TrimSpace(password)
	if trimmed == "" {
		// Empty password is valid because it triggers secure auto-generation
		return domain.PasswordValidationResult{
			Valid: true,
			Score: 0,
		}
	}

	score, details := depmap.EvaluatePasswordStrength(password)
	var errs []string
	if !details.OnlyLatin {
		errs = append(errs, depmap.ErrPasswordOnlyLatin.Error())
	}
	if !details.MinLength {
		errs = append(errs, depmap.ErrPasswordTooShort.Error())
	}
	if !details.HasUppercase {
		errs = append(errs, depmap.ErrPasswordNoUppercase.Error())
	}
	if !details.HasLowercase {
		errs = append(errs, depmap.ErrPasswordNoLowercase.Error())
	}
	if !details.HasDigit {
		errs = append(errs, depmap.ErrPasswordNoDigit.Error())
	}
	if !details.HasSpecial {
		errs = append(errs, depmap.ErrPasswordNoSpecial.Error())
	}

	return domain.PasswordValidationResult{
		Valid:        len(errs) == 0,
		Score:        score,
		Errors:       errs,
		MinLength:    details.MinLength,
		HasUppercase: details.HasUppercase,
		HasLowercase: details.HasLowercase,
		HasDigit:     details.HasDigit,
		HasSpecial:   details.HasSpecial,
		OnlyLatin:    details.OnlyLatin,
	}
}

// GenerateArchivePassword generates a strong 16-character random password for archive encryption.
func (a *DesktopApp) GenerateArchivePassword() (string, error) {
	return depmap.GenerateRandomPassword(16)
}

// ValidateArchivePassword validates archive password against basic requirements (ASCII, >=4 chars, no spaces).
// It returns the validation error message, or an empty string when the password is acceptable.
// A single return value is required: Wails v2 delivers only the first of two non-error results to JS.
func (a *DesktopApp) ValidateArchivePassword(password string) string {
	if err := ziputil.ValidateArchivePassword(password); err != nil {
		return err.Error()
	}
	return ""
}
