package desktop_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"dep_service/internal/desktop"
	"dep_service/internal/domain"
	"dep_service/internal/service/inspector"
	"dep_service/internal/service/keymanager"
	"dep_service/internal/service/preview"
	"dep_service/internal/service/processor"
	"dep_service/internal/service/restorer"
	"dep_service/internal/version"
	"dep_service/pkg/audit"
)

func newTestApp() *desktop.DesktopApp {
	insp := inspector.New()
	prev := preview.New()
	km := keymanager.New()
	proc := processor.New(km, insp)
	rest := restorer.New(km)
	return desktop.New(insp, prev, proc, rest, km)
}

func TestDesktopAppInitialization(t *testing.T) {
	app := newTestApp()
	info := app.GetAppInfo()
	expectedVersion := "v" + version.Version
	if info["version"] != expectedVersion {
		t.Errorf("expected %s, got %s", expectedVersion, info["version"])
	}
	if info["os"] == "" {
		t.Errorf("expected non-empty os, got empty")
	}
	if info["arch"] == "" {
		t.Errorf("expected non-empty arch, got empty")
	}

	// Also test New with nil parameters (defensive defaults)
	fallbackApp := desktop.New(nil, nil, nil, nil, nil)
	fallbackInfo := fallbackApp.GetAppInfo()
	if fallbackInfo["version"] != info["version"] {
		t.Errorf("expected matching version, got %s", fallbackInfo["version"])
	}
}

func TestDesktopApp_InspectFile(t *testing.T) {
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "test.csv")
	content := "ФИО,СНИЛС\nИванов Иван Иванович,112-233-445 95\n"
	if err := os.WriteFile(csvPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	app := newTestApp()
	info, err := app.InspectFile(csvPath)
	if err != nil {
		t.Fatalf("InspectFile failed: %v", err)
	}
	if info.RowCount != 1 {
		t.Errorf("expected 1 row, got %d", info.RowCount)
	}
	if len(info.Headers) != 2 {
		t.Errorf("expected 2 headers, got %d", len(info.Headers))
	}
}

func TestDesktopApp_GetTableRows(t *testing.T) {
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "test_rows.csv")
	content := "Имя,Телефон\nИван,+7 999 111-22-33\nПетр,+7 999 222-33-44\n"
	if err := os.WriteFile(csvPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	app := newTestApp()
	rows, err := app.GetSheetRows(csvPath, "", 0, 10, "test-salt", nil)
	if err != nil {
		t.Fatalf("GetTableRows failed: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if len(rows[0].After) != 2 {
		t.Errorf("expected 2 columns in preview row, got %d", len(rows[0].After))
	}
}

func TestDesktopApp_ProcessAndRestore(t *testing.T) {
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "test_proc.csv")
	outPath := filepath.Join(tmpDir, "test_proc_anon.csv")
	keyPath := filepath.Join(tmpDir, "test_proc.depmap")
	restPath := filepath.Join(tmpDir, "test_proc_restored.csv")

	content := "ФИО,СНИЛС\nИванов Иван Иванович,112-233-445 95\n"
	if err := os.WriteFile(csvPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	app := newTestApp()

	// Process with key creation
	procRes, err := processFileTo(app, csvPath, outPath, "test-salt", nil, true, "Secret123Pass!", keyPath, false)
	if err != nil {
		t.Fatalf("ProcessFileTo failed: %v", err)
	}
	if !procRes.Success {
		t.Fatalf("expected Success=true")
	}

	// Verify anonymized file exists and differs
	anonBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("failed to read anon file: %v", err)
	}
	if strings.Contains(string(anonBytes), "Иванов Иван Иванович") {
		t.Errorf("anonymized file still contains original name: %s", string(anonBytes))
	}

	// Inspect key file with valid password
	keyInfo, err := app.InspectKeyFile(keyPath, "Secret123Pass!")
	if err != nil {
		t.Fatalf("InspectKeyFile failed: %v", err)
	}
	if !keyInfo.Valid {
		t.Fatalf("expected keyInfo.Valid=true, got error: %s", keyInfo.Error)
	}

	// Inspect key file with invalid password
	keyInfoWrong, err := app.InspectKeyFile(keyPath, "WrongPassword#123")
	if err != nil {
		t.Fatalf("InspectKeyFile with wrong password returned error instead of invalid info: %v", err)
	}
	if keyInfoWrong.Valid {
		t.Errorf("expected keyInfoWrong.Valid=false")
	}

	// Restore file
	restRes, err := app.RestoreFileTo(outPath, keyPath, "Secret123Pass!", restPath)
	if err != nil {
		t.Fatalf("RestoreFileTo failed: %v", err)
	}
	if !restRes.Success {
		t.Fatalf("expected restore Success=true")
	}

	restBytes, err := os.ReadFile(restPath)
	if err != nil {
		t.Fatalf("failed to read restored file: %v", err)
	}
	if !strings.Contains(string(restBytes), "Иванов Иван Иванович") {
		t.Errorf("restored file missing original name: %s", string(restBytes))
	}
}

func TestDesktopApp_Cancellation(t *testing.T) {
	app := newTestApp()

	// Verify calling cancel when no operation is running doesn't panic
	app.CancelCurrentOperation()

	// Test cancellation of long-running process
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "test_large.csv")
	outPath := filepath.Join(tmpDir, "test_large_out.csv")

	var sb strings.Builder
	sb.WriteString("ФИО,СНИЛС,Телефон\n")
	for i := 0; i < 50000; i++ {
		sb.WriteString("Иванов Иван Иванович,112-233-445 95,+7 999 111-22-33\n")
	}
	if err := os.WriteFile(csvPath, []byte(sb.String()), 0644); err != nil {
		t.Fatalf("failed to write test csv: %v", err)
	}

	var wg sync.WaitGroup
	var procErr error
	wg.Add(1)

	go func() {
		defer wg.Done()
		time.Sleep(2 * time.Millisecond)
		app.CancelCurrentOperation()
	}()

	_, procErr = processFileTo(app, csvPath, outPath, "test-salt", nil, false, "", "", false)
	wg.Wait()

	if procErr == nil {
		// In case machine is exceptionally fast and finished before cancel, it's not a fatal error
		t.Logf("Process finished before cancel triggered")
	} else if !strings.Contains(procErr.Error(), "canceled") && !strings.Contains(procErr.Error(), "context canceled") {
		t.Errorf("expected context cancellation error, got %v", procErr)
	}
}

func TestDesktopApp_ConcurrentOperationRejected(t *testing.T) {
	app := newTestApp()
	app.SetRunningForTest(true)
	defer app.SetRunningForTest(false)

	_, err := app.RestoreFileTo("in.xlsx", "key.depmap", "pass", "out.xlsx")
	if err == nil || !strings.Contains(err.Error(), "операция уже выполняется") {
		t.Errorf("expected 'операция уже выполняется' error, got %v", err)
	}

	_, err = app.ProcessFileWithOptions(domain.ProcessOptions{InputPath: "in.xlsx"})
	if err == nil || !strings.Contains(err.Error(), "операция уже выполняется") {
		t.Errorf("expected 'операция уже выполняется' error, got %v", err)
	}
}

func TestDesktopApp_Dialogs_NilContext(t *testing.T) {
	app := newTestApp()

	if _, err := app.SelectFile(); err == nil {
		t.Errorf("expected error for SelectFile with nil ctx")
	}
	if _, err := app.SaveFileDialog("out.csv"); err == nil {
		t.Errorf("expected error for SaveFileDialog with nil ctx")
	}
	if _, err := app.SelectKeyFile(); err == nil {
		t.Errorf("expected error for SelectKeyFile with nil ctx")
	}
	if _, err := app.SaveKeyFileDialog("key.depmap"); err == nil {
		t.Errorf("expected error for SaveKeyFileDialog with nil ctx")
	}
	if _, err := app.SaveAuditFileDialog("audit.jsonl"); err == nil {
		t.Errorf("expected error for SaveAuditFileDialog with nil ctx")
	}
	if err := app.OpenContainingFolder(""); err == nil {
		t.Errorf("expected error for OpenContainingFolder with empty path")
	}
}

func TestDesktopApp_StartupAndContext(t *testing.T) {
	app := newTestApp()
	app.Startup(context.Background())
	// Ensure calling Startup sets context without error
}

func TestDesktopApp_InspectKeyFile_EdgeCases(t *testing.T) {
	app := newTestApp()

	// Empty path
	_, err := app.InspectKeyFile("", "pass")
	if err == nil {
		t.Errorf("expected error for empty keyPath")
	}

	// Non-existent file
	_, err = app.InspectKeyFile("/path/does/not/exist.depmap", "pass")
	if err == nil {
		t.Errorf("expected error for missing key file")
	}

	// Corrupted file
	tmpDir := t.TempDir()
	corrupted := filepath.Join(tmpDir, "corrupted.depmap")
	if err := os.WriteFile(corrupted, []byte("NOT_A_KEY"), 0644); err != nil {
		t.Fatalf("failed to write corrupted key file: %v", err)
	}

	info, err := app.InspectKeyFile(corrupted, "pass")
	if err != nil {
		t.Fatalf("InspectKeyFile with corrupted key file returned error instead of invalid info: %v", err)
	}
	if info.Valid {
		t.Errorf("expected info.Valid=false for corrupted key file")
	}
}

func TestDesktopApp_AuditIntegration(t *testing.T) {
	tmpDir := t.TempDir()
	auditPath := filepath.Join(tmpDir, "audit.jsonl")
	al, err := audit.NewLogger(auditPath)
	if err != nil {
		t.Fatalf("failed to create audit logger: %v", err)
	}

	insp := inspector.New()
	prev := preview.New()
	km := keymanager.New()
	proc := processor.New(km, insp)
	rest := restorer.New(km)
	app := desktop.New(insp, prev, proc, rest, km, al)

	csvPath := filepath.Join(tmpDir, "input.csv")
	outPath := filepath.Join(tmpDir, "output.csv")
	keyPath := filepath.Join(tmpDir, "output.depmap")
	restPath := filepath.Join(tmpDir, "restored.csv")

	content := "ФИО,Телефон\nИванов Иван,+7 999 123-45-67\n"
	if err := os.WriteFile(csvPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write csv: %v", err)
	}

	// 1. Process
	procRes, err := processFileTo(app, csvPath, outPath, "audit-salt", nil, true, "Secret123Pass!", keyPath, false)
	if err != nil {
		t.Fatalf("ProcessFileTo failed: %v", err)
	}
	if !procRes.Success {
		t.Fatalf("ProcessFileTo reported failure")
	}

	// Check GetAuditRecords
	records, err := app.GetAuditRecords(10)
	if err != nil {
		t.Fatalf("GetAuditRecords failed: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	if records[0].Operation != "depersonalize" || records[0].Status != "success" {
		t.Errorf("unexpected record: %+v", records[0])
	}

	// 2. Restore
	restRes, err := app.RestoreFileTo(outPath, keyPath, "Secret123Pass!", restPath)
	if err != nil {
		t.Fatalf("RestoreFileTo failed: %v", err)
	}
	if !restRes.Success {
		t.Fatalf("RestoreFileTo reported failure")
	}

	// Check GetAuditRecords with limit 1 and limit 10
	records, err = app.GetAuditRecords(1)
	if err != nil {
		t.Fatalf("GetAuditRecords failed: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record for limit=1, got %d", len(records))
	}
	if records[0].Operation != "restore" {
		t.Errorf("expected newest record to be 'restore', got %s", records[0].Operation)
	}

	allRecords, err := app.GetAuditRecords(10)
	if err != nil {
		t.Fatalf("GetAuditRecords failed: %v", err)
	}
	if len(allRecords) != 2 {
		t.Fatalf("expected 2 records, got %d", len(allRecords))
	}

	// 3. Export
	exportPath := filepath.Join(tmpDir, "exported_audit.jsonl")
	if err := app.ExportAuditLog(exportPath); err != nil {
		t.Fatalf("ExportAuditLog failed: %v", err)
	}

	exportData, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("failed to read export: %v", err)
	}
	if !strings.Contains(string(exportData), "depersonalize") || !strings.Contains(string(exportData), "restore") {
		t.Errorf("exported audit log missing expected entries: %s", string(exportData))
	}
}

func TestDesktopApp_ProcessFileWithSheets_ShuffleRows(t *testing.T) {
	app := newTestApp()
	tmpDir := t.TempDir()

	inPath := filepath.Join(tmpDir, "app_shuffle.csv")
	outPath := filepath.Join(tmpDir, "app_shuffled.csv")

	var sb strings.Builder
	sb.WriteString("ID,Отдел\n")
	for i := 1; i <= 10; i++ {
		sb.WriteString(fmt.Sprintf("%d,Отдел_%d\n", i, i))
	}
	if err := os.WriteFile(inPath, []byte(sb.String()), 0644); err != nil {
		t.Fatalf("failed to write input file: %v", err)
	}

	res, err := processFileWithSheets(app, inPath, outPath, "app-salt", nil, nil, false, "", "", true)
	if err != nil {
		t.Fatalf("ProcessFileWithSheets with shuffleRows failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected res.Success to be true")
	}

	outData, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("failed reading output: %v", err)
	}

	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(outData), "\ufeff")))
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("failed reading csv: %v", err)
	}

	if len(rows) != 11 {
		t.Fatalf("expected 11 rows, got %d", len(rows))
	}

	// Verify Header
	if rows[0][0] != "ID" || rows[0][1] != "Отдел" {
		t.Errorf("header changed: %v", rows[0])
	}

	// Verify rows are shuffled
	shuffledIDs := make([]string, 10)
	for i := 1; i <= 10; i++ {
		shuffledIDs[i-1] = rows[i][0]
	}
	sequential := true
	for i := 1; i <= 10; i++ {
		if shuffledIDs[i-1] != fmt.Sprintf("%d", i) {
			sequential = false
			break
		}
	}
	if sequential {
		t.Errorf("expected shuffled IDs, got sequential: %v", shuffledIDs)
	}
}

func TestDesktopApp_WailsArgumentTypes(t *testing.T) {
	appType := reflect.TypeOf(&desktop.DesktopApp{})

	// Processing goes through one entry point that takes the whole options object.
	m, ok := appType.MethodByName("ProcessFileWithOptions")
	if !ok || m.Type.NumIn() != 2 || m.Type.In(1) != reflect.TypeOf(domain.ProcessOptions{}) {
		t.Fatalf("expected ProcessFileWithOptions(domain.ProcessOptions)")
	}
	for _, removed := range []string{"ProcessFile", "ProcessFileTo", "ProcessFileWithSheets", "GetTableRows", "IsOperationRunning"} {
		if _, ok := appType.MethodByName(removed); ok {
			t.Errorf("%s must not be bound: the interface does not use it", removed)
		}
	}

	// GetSheetRows and GetSheetRowsWithModes take no strategy argument
	if mPrev, ok := appType.MethodByName("GetSheetRows"); !ok || mPrev.Type.NumIn() != 7 {
		t.Fatalf("expected GetSheetRows with 7 inputs (including receiver)")
	}
	if mModes, ok := appType.MethodByName("GetSheetRowsWithModes"); !ok || mModes.Type.NumIn() != 8 {
		t.Fatalf("expected GetSheetRowsWithModes with 8 inputs (including receiver)")
	}
}

func TestDesktopApp_PreviewAndProcessUseTokens(t *testing.T) {
	app := newTestApp()
	tmpDir := t.TempDir()

	csvPath := filepath.Join(tmpDir, "test_app_tokens.csv")
	outPath := filepath.Join(tmpDir, "test_app_tokens_out.csv")
	content := "ID,ФИО,Телефон\n1,Иванов Иван Иванович,+7 999 123-45-67\n"
	if err := os.WriteFile(csvPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test csv: %v", err)
	}

	rows, err := app.GetSheetRows(csvPath, "", 0, 10, "test-salt", nil)
	if err != nil {
		t.Fatalf("GetSheetRows failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0].After[1] != "[ФИО_0001]" || rows[0].After[2] != "[Тел_0001]" {
		t.Errorf("expected tokens in preview, got %v", rows[0].After)
	}

	res, err := processFileWithSheets(app, csvPath, outPath, "test-salt", nil, nil, false, "", "", false)
	if err != nil {
		t.Fatalf("ProcessFileWithSheets failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true")
	}

	outBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("failed to read out file: %v", err)
	}
	out := string(outBytes)
	if !strings.Contains(out, "[ФИО_0001]") || !strings.Contains(out, "[Тел_0001]") || strings.Contains(out, "Иванов") {
		t.Errorf("expected only tokens in out file, got %s", out)
	}
}

func TestDesktopApp_ValidateKeyPassword(t *testing.T) {
	app := newTestApp()

	// Empty password is valid (auto-generation)
	emptyRes := app.ValidateKeyPassword("")
	if !emptyRes.Valid {
		t.Errorf("expected empty password to be valid (auto-generation)")
	}

	// Short password
	shortRes := app.ValidateKeyPassword("Short1!")
	if shortRes.Valid {
		t.Errorf("expected short password to be invalid")
	}
	if shortRes.MinLength {
		t.Errorf("expected MinLength=false")
	}

	// Strong password
	strongRes := app.ValidateKeyPassword("StrongPass#2026!")
	if !strongRes.Valid {
		t.Errorf("expected strong password to be valid, got errors: %v", strongRes.Errors)
	}
	if strongRes.Score != 4 {
		t.Errorf("expected score 4, got %d", strongRes.Score)
	}
	if !strongRes.OnlyLatin {
		t.Errorf("expected OnlyLatin=true for strong latin password")
	}

	// Cyrillic password should be invalid
	cyrillicRes := app.ValidateKeyPassword("СекретныйПароль2026!")
	if cyrillicRes.Valid {
		t.Errorf("expected cyrillic password to be invalid")
	}
	if cyrillicRes.OnlyLatin {
		t.Errorf("expected OnlyLatin=false for cyrillic password")
	}
}

func TestDesktopApp_ProcessWithInvalidPassword(t *testing.T) {
	app := newTestApp()
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "test.csv")
	outPath := filepath.Join(tmpDir, "out.csv")
	keyPath := filepath.Join(tmpDir, "key.depmap")
	_ = os.WriteFile(csvPath, []byte("ФИО,СНИЛС\nИванов Иван Иванович,112-233-445 95\n"), 0644)

	// Custom weak password should fail
	_, err := processFileWithSheets(app, csvPath, outPath, "salt", nil, nil, true, "weak", keyPath, false)
	if err == nil {
		t.Fatalf("expected error processing with weak password, got nil")
	}

	// Empty password should succeed with auto-generation
	res, err := processFileWithSheets(app, csvPath, outPath, "salt", nil, nil, true, "", keyPath, false)
	if err != nil {
		t.Fatalf("expected empty password to succeed via auto-generation, got: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true")
	}
	if !res.KeyPasswordGenerated || res.EffectivePassword == "" {
		t.Fatalf("expected generated effective password")
	}
	// Verify effective password complies with policy
	if valRes := app.ValidateKeyPassword(res.EffectivePassword); !valRes.Valid {
		t.Fatalf("generated effective password %q does not comply with policy: %v", res.EffectivePassword, valRes.Errors)
	}
}

func TestDesktopApp_GetFileBase64_And_ProcessPDF_WithRedactionBoxes(t *testing.T) {
	app := newTestApp()

	pdfPath := filepath.Join("..", "..", "ETICKET_PLETNEV_I._31.05-04.06_GDZ-SVO-GDZ.PDF")
	if _, err := os.Stat(pdfPath); err != nil {
		t.Skip("ETICKET PDF not found in project root")
	}

	b64, err := app.GetFileBase64(pdfPath)
	if err != nil {
		t.Fatalf("GetFileBase64 failed: %v", err)
	}
	if len(b64) == 0 {
		t.Fatalf("expected non-empty base64 string")
	}

	tmpDir := t.TempDir()
	outPDF := filepath.Join(tmpDir, "redacted_ticket.pdf")

	opts := domain.ProcessOptions{
		InputPath:  pdfPath,
		OutputPath: outPDF,
		Salt:       "test-salt",
		PDFRedactionBoxes: []domain.PDFRedactionBox{
			{Page: 1, X: 150.0, Y: 400.0, Width: 200.0, Height: 25.0},
			{Page: 2, X: 120.0, Y: 350.0, Width: 180.0, Height: 20.0},
		},
	}

	res, err := app.ProcessFileWithOptions(opts)
	if err != nil {
		t.Fatalf("ProcessFileWithOptions failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true, got error: %s", res.Error)
	}

	outBytes, err := os.ReadFile(outPDF)
	if err != nil {
		t.Fatalf("failed to read outPDF: %v", err)
	}
	if !bytes.HasPrefix(outBytes, []byte("%PDF-")) {
		t.Errorf("expected valid PDF header")
	}

	decompStreams, err := extractAllStreamContents(outBytes)
	if err != nil {
		t.Fatalf("extractAllStreamContents failed: %v", err)
	}

	if !strings.Contains(decompStreams, "re f") {
		t.Errorf("expected vector blackout rectangles 're f' in redacted PDF output streams")
	}

	// 3. Test on Zayavlenie PDF (Identity-H fonts) if present
	zayavleniePath := filepath.Join("..", "..", "Плетнёв_ЯА_Оригинал_заявления (переход на ЭТК).pdf")
	if _, err := os.Stat(zayavleniePath); err == nil {
		outZayavlenie := filepath.Join(tmpDir, "redacted_zayavlenie.pdf")
		zOpts := domain.ProcessOptions{
			InputPath:  zayavleniePath,
			OutputPath: outZayavlenie,
			Salt:       "test-salt",
			PDFRedactionBoxes: []domain.PDFRedactionBox{
				{Page: 1, X: 100.0, Y: 500.0, Width: 150.0, Height: 20.0},
			},
		}
		zRes, err := app.ProcessFileWithOptions(zOpts)
		if err != nil || !zRes.Success {
			t.Fatalf("ProcessFileWithOptions failed for Zayavlenie: %v", err)
		}
		zBytes, err := os.ReadFile(outZayavlenie)
		if err != nil {
			t.Fatalf("failed to read outZayavlenie: %v", err)
		}
		zStreams, _ := extractAllStreamContents(zBytes)
		if !strings.Contains(zStreams, "re f") {
			t.Errorf("expected vector blackout rectangles 're f' in redacted Zayavlenie output streams")
		}
	}
}

func extractAllStreamContents(pdfData []byte) (string, error) {
	var combined strings.Builder
	idx := 0
	for {
		streamTag := []byte("stream")
		sPos := bytes.Index(pdfData[idx:], streamTag)
		if sPos == -1 {
			break
		}
		streamStart := idx + sPos + len(streamTag)
		if streamStart < len(pdfData) && pdfData[streamStart] == '\r' {
			streamStart++
		}
		if streamStart < len(pdfData) && pdfData[streamStart] == '\n' {
			streamStart++
		}

		endstreamTag := []byte("endstream")
		ePos := bytes.Index(pdfData[streamStart:], endstreamTag)
		if ePos == -1 {
			break
		}
		streamEnd := streamStart + ePos
		rawStream := bytes.TrimRight(pdfData[streamStart:streamEnd], "\r\n")

		zr, err := zlib.NewReader(bytes.NewReader(rawStream))
		if err == nil {
			decompressed, err := io.ReadAll(zr)
			_ = zr.Close()
			if err == nil {
				combined.Write(decompressed)
				combined.WriteString("\n")
				idx = streamEnd + len(endstreamTag)
				continue
			}
		}

		combined.Write(rawStream)
		combined.WriteString("\n")
		idx = streamEnd + len(endstreamTag)
	}
	return combined.String(), nil
}

func TestDesktopApp_SetClipboardText_UninitializedContext(t *testing.T) {
	app := newTestApp()
	ok, err := app.SetClipboardText("test-text")
	if ok || err == nil {
		t.Errorf("expected error when setting clipboard without initialized context, got ok=%v, err=%v", ok, err)
	}
}

func TestDesktopApp_ArchiveMethods(t *testing.T) {
	app := newTestApp()

	// 1. GenerateArchivePassword
	pwd, err := app.GenerateArchivePassword()
	if err != nil {
		t.Fatalf("GenerateArchivePassword failed: %v", err)
	}
	if len(pwd) != 16 {
		t.Errorf("expected 16 chars password, got %d", len(pwd))
	}

	// 2. ValidateArchivePassword: empty message means the password is acceptable
	if errMsg := app.ValidateArchivePassword(pwd); errMsg != "" {
		t.Errorf("expected generated password to be valid, got %q", errMsg)
	}
	if app.ValidateArchivePassword("12") == "" {
		t.Errorf("expected short password to be invalid")
	}
	if app.ValidateArchivePassword("Пароль123") == "" {
		t.Errorf("expected cyrillic password to be invalid")
	}

	// 3. SaveArchiveFileDialog with uninitialized context
	_, err = app.SaveArchiveFileDialog("test.zip")
	if err == nil {
		t.Errorf("expected error for SaveArchiveFileDialog with nil context")
	}
}

// Wails v2 delivers only the first result to JS when a bound method returns two values
// and the second is not an error, so such signatures silently lose data in the frontend.
func TestDesktopApp_BoundMethodsReturnShape(t *testing.T) {
	errorType := reflect.TypeOf((*error)(nil)).Elem()
	appType := reflect.TypeOf(&desktop.DesktopApp{})
	for i := 0; i < appType.NumMethod(); i++ {
		m := appType.Method(i)
		switch out := m.Type.NumOut(); {
		case out > 2:
			t.Errorf("%s returns %d values; Wails supports at most (value, error)", m.Name, out)
		case out == 2 && !m.Type.Out(1).Implements(errorType):
			t.Errorf("%s returns (%v, %v); the second value must be error or it never reaches JS",
				m.Name, m.Type.Out(0), m.Type.Out(1))
		}
	}
}

func TestDesktop_GetSheetRowsWithModes(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "smoke.csv")
	content := "ФИО;Поле 2\nИванов Пётр Сергеевич;Звонил Иванов Пётр Сергеевич, тел. 8-916-123-45-67\n"
	if err := os.WriteFile(csvPath, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write csv: %v", err)
	}

	app := newTestApp()
	rows, err := app.GetSheetRowsWithModes(csvPath, "", 0, 10, "test-salt", nil, []int{2})
	if err != nil {
		t.Fatalf("GetSheetRowsWithModes failed: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	cell := rows[0].After[1]
	if !strings.Contains(cell, "[ФИО_") || !strings.Contains(cell, "[Тел_") || !strings.Contains(cell, "Звонил ") {
		t.Fatalf("expected name and phone tokenized inside the cell, got %q", cell)
	}
	if strings.Contains(cell, "8-916-123-45-67") || strings.Contains(cell, "Иванов") {
		t.Fatalf("original PII left in the cell: %q", cell)
	}
}

func TestDesktopApp_ConcurrentGetAuditRecords(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("USERPROFILE", tmpHome)

	app := desktop.New(
		inspector.New(),
		preview.New(),
		processor.New(keymanager.New()),
		restorer.New(keymanager.New()),
		keymanager.New(),
	)
	app.ClearAuditForTest()

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := app.GetAuditRecords(10)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent GetAuditRecords failed: %v", err)
		}
	}
}

func TestDesktopApp_FreeTextCategoriesAndPreviewOptions(t *testing.T) {
	app := newTestApp()
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "freetext_cats.csv")
	content := "ID,Комментарий\n1,\"Звонила 12.03.2026, тел. +7 (900) 000-00-11\"\n"
	if err := os.WriteFile(csvPath, []byte(content), 0644); err != nil {
		t.Fatalf("write csv: %v", err)
	}

	cats, err := app.GetFreeTextCategories(csvPath, "", 2)
	if err != nil {
		t.Fatalf("GetFreeTextCategories: %v", err)
	}
	if len(cats) < 2 {
		t.Fatalf("expected at least 2 categories, got %+v", cats)
	}

	rows, err := app.GetSheetRowsWithOptions(csvPath, "", 0, 10, "salt-app", domain.PreviewOptions{
		FreeTextCols:       []int{2},
		FreeTextExclusions: map[int][]string{2: {"DATE"}},
	})
	if err != nil {
		t.Fatalf("GetSheetRowsWithOptions: %v", err)
	}
	if len(rows) != 1 || rows[0].After[1] != "Звонила 12.03.2026, тел. [Тел_0001]" {
		t.Fatalf("unexpected preview row: %+v", rows)
	}
}
