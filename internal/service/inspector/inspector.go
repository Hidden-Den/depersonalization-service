package inspector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/detector"
	"dep_service/pkg/formats"
	"dep_service/pkg/workload"
)

const defaultPreviewSalt = "preview-salt-152fz"

const (
	// xlsxPreviewRowLimit is the number of before/after rows shown on the inspection screen.
	xlsxPreviewRowLimit = 10
)

// Inspector provides document analysis and inspection across supported formats.
type Inspector struct{}

// New creates a new Inspector instance.
func New() *Inspector {
	return &Inspector{}
}

// Inspect inspects CSV, XLSX, ODS, XLSB, XLS, DOCX, ODT, or PDF files:
// - Determines extension and row/page count.
// - Detects PII columns or entities using pkg/detector and pkg/formats.
// - Generates preview rows (first rows: headers, original before values, anonymized after values).
// - Returns domain.FileInfo.
func (i *Inspector) Inspect(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if strings.TrimSpace(path) == "" {
		return nil, errors.New("file path cannot be empty")
	}

	stat, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("file not found: %w", err)
	}
	if stat.IsDir() {
		return nil, fmt.Errorf("%w: path is a directory", domain.ErrUnsupportedFormat)
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".pdf" && stat.Size() > domain.MaxPDFInteractiveFileSize {
		return nil, fmt.Errorf("%w: размер PDF документа (%s) превышает допустимый лимит безопасности %s во избежание переполнения оперативной памяти при рендеринге",
			domain.ErrFileTooLarge,
			formatBytes(stat.Size()),
			formatBytes(domain.MaxPDFInteractiveFileSize),
		)
	}
	switch ext {
	case ".csv", ".tsv":
		return inspectCSV(ctx, path)
	case ".xlsx", ".xlsm", ".xltx", ".xltm":
		return inspectXLSX(ctx, path)
	case ".ods", ".xods":
		return inspectODS(ctx, path)
	case ".xlsb":
		return inspectXLSB(ctx, path)
	case ".xls":
		return inspectXLS(ctx, path)
	case ".docx":
		return inspectDOCX(ctx, path)
	case ".odt":
		return inspectODT(ctx, path)
	case ".txt", ".text":
		return inspectTXT(ctx, path)
	case ".pdf":
		return inspectPDF(ctx, path)
	default:
		return nil, fmt.Errorf("%w: %s", domain.ErrUnsupportedFormat, ext)
	}
}

// columnTypeDetails returns user-friendly metadata for each PII ColumnType.
func columnTypeDetails(colType formats.ColumnType) (typeName, desc, action string) {
	switch colType {
	case formats.ColFIO:
		return "FIO", "Фамилии, имена и отчества", "Обезличивание ФИО"
	case formats.ColLastName:
		return "LAST_NAME", "Фамилии", "Обезличивание фамилий"
	case formats.ColFirstName:
		return "FIRST_NAME", "Имена", "Обезличивание имён"
	case formats.ColPatronymic:
		return "PATRONYMIC", "Отчества", "Обезличивание отчеств"
	case formats.ColSNILS:
		return "SNILS", "Страховые номера РФ", "Обезличивание СНИЛС"
	case formats.ColINN:
		return "INN", "Идентификационный номер налогоплательщика", "Обезличивание ИНН"
	case formats.ColPassport:
		return "PASSPORT", "Серия и номер гражданина РФ", "Обезличивание паспортов"
	case formats.ColPhone:
		return "PHONE", "Мобильные операторы РФ", "Обезличивание телефонов"
	case formats.ColCard:
		return "BANK_CARD", "Банковские карты", "Обезличивание карт"
	case formats.ColDate:
		return "DATE", "Даты и периоды", "Обезличивание дат"
	case formats.ColEmail:
		return "EMAIL", "Корпоративная и личная почта", "Обезличивание email"
	case formats.ColAddress:
		return "ADDRESS", "Адреса проживания и регистрации", "Обезличивание адресов"
	case formats.ColGrade:
		return "GRADE", "Грейды и квалификационные разряды", "Обезличивание грейдов"
	case formats.ColEmployeeID:
		return "EMPLOYEE_ID", "Табельные номера сотрудников", "Обезличивание табельных номеров"
	case formats.ColFreeText:
		return "FREE_TEXT", "Свободный текст: заменяются только найденные ПДн", "Токены внутри текста"
	case formats.ColOMS:
		return "OMS", "Единый номер полиса ОМС", "Обезличивание полисов ОМС"
	case formats.ColIDDoc:
		return "ID_DOC", "Загранпаспорт, ВУ, свидетельство о рождении, военный билет, ВНЖ", "Обезличивание документов"
	case formats.ColOGRNIP:
		return "OGRNIP", "Регистрационный номер ИП", "Обезличивание ОГРНИП"
	case formats.ColVehicle:
		return "VEHICLE", "Госномер и VIN", "Обезличивание номеров ТС"
	case formats.ColNetID:
		return "NET_ID", "Сетевые адреса устройств", "Обезличивание сетевых адресов"
	case formats.ColAccount:
		return "ACCOUNT", "Ники в мессенджерах и ссылки на профили", "Обезличивание аккаунтов"
	case formats.ColSpecial:
		return "SPECIAL", "Здоровье, национальность, убеждения, судимость (ст. 10 152-ФЗ)", "Обезличивание особых категорий"
	case formats.ColSalary:
		return "SALARY", "Оклад, премии, надбавки и другие выплаты", "Обезличивание зарплаты"
	case formats.ColHidden:
		return "HIDDEN", "Столбец скрыт вручную", "Замена каждого значения"
	case formats.ColBankAccount:
		return "BANK_ACCOUNT", "Номера банковских счетов", "Обезличивание счетов"
	case formats.ColOrgName:
		return "ORG_NAME", "Названия организаций: заменяется только ФИО индивидуальных предпринимателей", "Замена ФИО после «ИП»"
	default:
		return "UNKNOWN", "Обычное поле", "Без изменений"
	}
}

func inspectCSV(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open csv file: %w", err)
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to stat file: %w", err)
	}

	csvReader, _, err := formats.NewEncodingAwareCSVReader(file, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to open csv reader: %w", err)
	}

	var sample [][]string
	var fill formats.SampleFill
	for !fill.Full() {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rec, err := csvReader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			break
		}
		sample = append(sample, rec)
		fill.Add(rec)
	}

	if len(sample) == 0 {
		return nil, errors.New("csv file is empty")
	}

	bounds := formats.DetectHeaderBounds(sample, nil)
	headers := formats.BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}

	var sampleData [][]string
	if bounds.DataStartIdx < len(sample) {
		sampleData = sample[bounds.DataStartIdx:]
	}
	colTypes, hints, cached := formats.GetCachedSheetColumnInfo(path, "")
	if !cached {
		colTypes, hints, err = formats.ResolveSheetColumnTypesAndHints(ctx, headers, sampleData)
		if err != nil {
			return nil, err
		}
		formats.SetCachedSheetColumnInfo(path, "", colTypes, hints)
	}
	var entities []domain.EntityInfo
	for i, ct := range colTypes {
		if ct != formats.ColUnknown {
			typeName, desc, action := columnTypeDetails(ct)
			colName := ""
			if i < len(headers) {
				colName = headers[i]
			}
			entities = append(entities, domain.EntityInfo{
				ColumnIndex: i + 1,
				ColumnName:  colName,
				Type:        typeName,
				Description: desc,
				Action:      action,
			})
		}
	}

	ts := anonymizer.NewTokenSession(defaultPreviewSalt)
	var previewInputs [][]string
	needsPersonIdx := formats.SheetNeedsPersonIndex(colTypes, nil, nil, nil)
	var personIdx *detector.PersonIndex
	if needsPersonIdx {
		personIdx = detector.NewPersonIndex()
	}
	rowCount := 0

	for i := bounds.DataStartIdx; i < len(sample); i++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rowCount++
		if needsPersonIdx {
			formats.IndexSheetRow(personIdx, colTypes, nil, sample[i])
		}
		if len(previewInputs) < 10 {
			previewInputs = append(previewInputs, sample[i])
		}
	}

	for {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		record, err := csvReader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("failed to read csv row: %w", err)
		}
		rowCount++
		if needsPersonIdx {
			formats.IndexSheetRow(personIdx, colTypes, nil, record)
		}
		if len(previewInputs) < 10 {
			previewInputs = append(previewInputs, record)
		}
	}

	var previewRows []domain.PreviewRow
	for idx, cols := range previewInputs {
		before := make([]string, len(headers))
		after := make([]string, len(headers))
		for j := 0; j < len(headers); j++ {
			val := ""
			if j < len(cols) {
				val = cols[j]
			}
			before[j] = val
			ct := formats.ColUnknown
			if j < len(colTypes) {
				ct = colTypes[j]
			}
			after[j], _ = formats.ApplyCellExcludingInContext(ts, ct, val, nil, nil, personIdx)
		}
		previewRows = append(previewRows, domain.PreviewRow{
			Index:  idx + 1,
			Before: before,
			After:  after,
		})
	}

	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."),
		FileType:               "table",
		Format:                 "csv",
		SupportedExportFormats: []string{"csv"},
		Size:                   stat.Size(),
		RowCount:               rowCount,
		PageCount:              1,
		Entities:               entities,
		TextHints:              toDomainHints(hints),
		UnsampledColumns:       formats.UnsampledColumns(headers, colTypes, sample, bounds.DataStartIdx),
		Headers:                headers,
		PreviewRows:            previewRows,
	}, nil
}

func inspectSingleSheet(ctx context.Context, path string, xl *formats.XLSXFile, sheetName string, sheetIndex int, anon *anonymizer.Anonymizer) (*domain.SheetInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Sample the leading rows (see formats.SampleFill) to find the header row (skipping preamble metadata if present)
	sampleIter, err := xl.Rows(sheetName)
	if err != nil {
		return nil, fmt.Errorf("failed to read rows from sheet %s: %w", sheetName, err)
	}
	var sample [][]string
	var fill formats.SampleFill
	for !fill.Full() && sampleIter.Next() {
		if ctx != nil && ctx.Err() != nil {
			_ = sampleIter.Close()
			return nil, ctx.Err()
		}
		cols, err := sampleIter.Columns()
		if err != nil {
			_ = sampleIter.Close()
			return nil, fmt.Errorf("failed to read row %d of sheet %s: %w", len(sample)+1, sheetName, err)
		}
		sample = append(sample, cols)
		fill.Add(cols)
	}
	// A short sample must mean the sheet really ended, not that reading failed.
	if err := sampleIter.Error(); err != nil {
		_ = sampleIter.Close()
		return nil, fmt.Errorf("failed to read rows from sheet %s: %w", sheetName, err)
	}
	_ = sampleIter.Close()

	if len(sample) == 0 {
		return &domain.SheetInfo{
			Name:        sheetName,
			Index:       sheetIndex,
			RowCount:    0,
			Headers:     nil,
			Entities:    nil,
			PreviewRows: nil,
		}, nil
	}

	merges, err := formats.ExtractMergeRanges(xl, sheetName, sample)
	if err != nil {
		return nil, err
	}
	bounds := formats.DetectHeaderBounds(sample, merges)
	headers := formats.BuildHierarchicalHeaders(sample, bounds.LeafHeaderIdx, merges)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}

	var sampleData [][]string
	if bounds.DataStartIdx < len(sample) {
		sampleData = sample[bounds.DataStartIdx:]
	}
	colTypes, hints, cached := formats.GetCachedSheetColumnInfo(path, sheetName)
	if !cached {
		colTypes, hints, err = formats.ResolveSheetColumnTypesAndHints(ctx, headers, sampleData)
		if err != nil {
			return nil, err
		}
		formats.SetCachedSheetColumnInfo(path, sheetName, colTypes, hints)
	}
	var entities []domain.EntityInfo
	for i, ct := range colTypes {
		if ct != formats.ColUnknown {
			typeName, desc, action := columnTypeDetails(ct)
			colName := ""
			if i < len(headers) {
				colName = headers[i]
			}
			entities = append(entities, domain.EntityInfo{
				ColumnIndex: i + 1,
				ColumnName:  colName,
				Type:        typeName,
				Description: desc,
				Action:      action,
			})
		}
	}

	ts := anonymizer.NewTokenSession(defaultPreviewSalt)
	var previewRows []domain.PreviewRow
	var previewInputs [][]string
	needsPersonIdx := formats.SheetNeedsPersonIndex(colTypes, nil, nil, nil)
	var personIdx *detector.PersonIndex
	if needsPersonIdx {
		personIdx = detector.NewPersonIndex()
	}

	sheetInfo := func(rowCount int) *domain.SheetInfo {
		for _, cols := range previewInputs {
			before := make([]string, len(headers))
			after := make([]string, len(headers))
			for j := 0; j < len(headers); j++ {
				val := ""
				if j < len(cols) {
					val = cols[j]
				}
				before[j] = val
				ct := formats.ColUnknown
				if j < len(colTypes) {
					ct = colTypes[j]
				}
				after[j], _ = formats.ApplyCellExcludingInContext(ts, ct, val, nil, nil, personIdx)
			}
			previewRows = append(previewRows, domain.PreviewRow{
				Index:  len(previewRows) + 1,
				Before: before,
				After:  after,
			})
		}
		return &domain.SheetInfo{
			Name:             sheetName,
			Index:            sheetIndex,
			RowCount:         rowCount,
			Headers:          headers,
			Entities:         entities,
			PreviewRows:      previewRows,
			TextHints:        toDomainHints(hints),
			UnsampledColumns: formats.UnsampledColumns(headers, colTypes, sample, bounds.DataStartIdx),
		}
	}

	// Preview rows from the already-read sample.
	for i := bounds.DataStartIdx; i < len(sample); i++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if needsPersonIdx {
			formats.IndexSheetRow(personIdx, colTypes, nil, sample[i])
		}
		if len(previewInputs) < xlsxPreviewRowLimit {
			previewInputs = append(previewInputs, sample[i])
		}
	}

	sampleDataRows := len(sample) - bounds.DataStartIdx
	if sampleDataRows < 0 {
		sampleDataRows = 0
	}
	rowCount := sampleDataRows

	// The sample stopped before it was full: the whole sheet is already read.
	if !fill.Full() {
		return sheetInfo(rowCount), nil
	}

	dimLastRow := worksheetDimensionLastRow(xl, sheetName)
	dimensionTrusted := dimLastRow >= len(sample)
	if dimensionTrusted {
		rowCount = dimLastRow - bounds.DataStartIdx
		if len(previewInputs) >= xlsxPreviewRowLimit && !needsPersonIdx {
			return sheetInfo(rowCount), nil
		}
	}

	// Read past the sample: fill preview, build PersonIndex if free-text exists,
	// and count exact rows when the dimension cannot be trusted.
	var need func(col int) bool
	if len(previewInputs) >= xlsxPreviewRowLimit {
		need = formats.PersonColumns(colTypes, nil)
	}
	iter, err := xl.RowsOf(sheetName, need)
	if err != nil {
		return sheetInfo(rowCount), nil
	}
	defer iter.Close()
	extraRows := 0
	for rowIdx := 0; iter.Next(); rowIdx++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if rowIdx < len(sample) {
			continue
		}
		extraRows++
		needCols := len(previewInputs) < xlsxPreviewRowLimit || needsPersonIdx
		if needCols {
			cols, colErr := iter.Columns()
			if colErr != nil {
				return nil, fmt.Errorf("failed to read row %d of sheet %s: %w", rowIdx+1, sheetName, colErr)
			}
			if needsPersonIdx {
				formats.IndexSheetRow(personIdx, colTypes, nil, cols)
			}
			if len(previewInputs) < xlsxPreviewRowLimit {
				previewInputs = append(previewInputs, cols)
			}
		} else if dimensionTrusted {
			break
		}
	}
	if err := iter.Error(); err != nil {
		return nil, fmt.Errorf("failed to read rows from sheet %s: %w", sheetName, err)
	}
	if !dimensionTrusted {
		rowCount = sampleDataRows + extraRows
	}

	return sheetInfo(rowCount), nil
}

// worksheetDimensionLastRow returns the last row of the sheet's <dimension> ref
// (e.g. 120000 for "A1:K120000"), or 0 when the ref is absent or a single cell.
func worksheetDimensionLastRow(xl *formats.XLSXFile, sheetName string) int {
	dim, err := xl.GetSheetDimension(sheetName)
	if err != nil {
		return 0
	}
	parts := strings.Split(dim, ":")
	if len(parts) != 2 {
		return 0
	}
	_, lastRow, err := excelize.SplitCellName(parts[1])
	if err != nil {
		return 0
	}
	return lastRow
}

func inspectXLSX(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	stat, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("failed to stat file: %w", err)
	}

	xl, err := formats.OpenXLSX(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open xlsx file: %w", err)
	}
	defer xl.Close()

	sheets := xl.GetSheetList()
	if len(sheets) == 0 {
		return nil, errors.New("xlsx file has no sheets")
	}

	anon := anonymizer.New(defaultPreviewSalt)
	var allSheets []domain.SheetInfo
	type inspected struct {
		info *domain.SheetInfo
		err  error
	}
	var sheetErr error
	// Sheets are independent of each other.
	_ = workload.Ordered(min(workload.Workers(), len(sheets)), func(emit func(int) bool) error {
		for idx := range sheets {
			if !emit(idx) {
				break
			}
		}
		return nil
	}, func(idx int) (r inspected) {
		r.info, r.err = inspectSingleSheet(ctx, path, xl, sheets[idx], idx, anon)
		return r
	}, func(r inspected) bool {
		if sheetErr = r.err; sheetErr != nil {
			return false
		}
		allSheets = append(allSheets, *r.info)
		return true
	})
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if sheetErr != nil {
		return nil, sheetErr
	}
	if len(allSheets) == 0 {
		return nil, errors.New("xlsx file has no readable sheets")
	}

	primarySheet := allSheets[0]

	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."),
		FileType:               "table",
		Format:                 "xlsx",
		SupportedExportFormats: []string{"xlsx"},
		Size:                   stat.Size(),
		RowCount:               primarySheet.RowCount,
		PageCount:              len(sheets),
		Entities:               primarySheet.Entities,
		TextHints:              primarySheet.TextHints,
		UnsampledColumns:       primarySheet.UnsampledColumns,
		Headers:                primarySheet.Headers,
		PreviewRows:            primarySheet.PreviewRows,
		Sheets:                 allSheets,
		ActiveSheet:            primarySheet.Name,
	}, nil
}

func buildSheetInfoFromRows(sheetName string, sheetIndex int, rowCount int, sampleRows [][]string, resolvedColTypes []formats.ColumnType, resolvedHints []formats.ColumnTextHint, anon *anonymizer.Anonymizer) domain.SheetInfo {
	if len(sampleRows) == 0 {
		return domain.SheetInfo{
			Name:        sheetName,
			Index:       sheetIndex,
			RowCount:    rowCount,
			Headers:     nil,
			Entities:    nil,
			PreviewRows: nil,
		}
	}

	bounds := formats.DetectHeaderBounds(sampleRows, nil)
	headers := formats.BuildHierarchicalHeaders(sampleRows, bounds.LeafHeaderIdx, nil)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}
	// The handlers count every physical row; the UI shows data rows, as for
	// XLSX and CSV, so the header block is not part of the count.
	rowCount -= bounds.DataStartIdx
	if rowCount < 0 {
		rowCount = 0
	}

	var sampleData [][]string
	if bounds.DataStartIdx < len(sampleRows) {
		sampleData = sampleRows[bounds.DataStartIdx:]
	}
	colTypes, hints := resolvedColTypes, resolvedHints
	if len(colTypes) == 0 {
		colTypes, hints = formats.ResolveColumnTypesAndHints(headers, sampleData, nil)
	}
	var entities []domain.EntityInfo
	for i, ct := range colTypes {
		if ct != formats.ColUnknown {
			typeName, desc, action := columnTypeDetails(ct)
			colName := ""
			if i < len(headers) {
				colName = headers[i]
			}
			entities = append(entities, domain.EntityInfo{
				ColumnIndex: i + 1,
				ColumnName:  colName,
				Type:        typeName,
				Description: desc,
				Action:      action,
			})
		}
	}

	ts := anonymizer.NewTokenSession(defaultPreviewSalt)
	personIdx := formats.BuildSheetPersonIndex(colTypes, nil, nil, nil, sampleData)
	var previewRows []domain.PreviewRow
	limit := 10
	currRow := 0
	for i := bounds.DataStartIdx; i < len(sampleRows); i++ {
		currRow++
		if len(previewRows) < limit {
			cols := sampleRows[i]
			before := make([]string, len(headers))
			after := make([]string, len(headers))
			for j := 0; j < len(headers); j++ {
				val := ""
				if j < len(cols) {
					val = cols[j]
				}
				before[j] = val
				ct := formats.ColUnknown
				if j < len(colTypes) {
					ct = colTypes[j]
				}
				after[j], _ = formats.ApplyCellExcludingInContext(ts, ct, val, nil, nil, personIdx)
			}
			previewRows = append(previewRows, domain.PreviewRow{
				Index:  currRow,
				Before: before,
				After:  after,
			})
		}
	}

	return domain.SheetInfo{
		Name:             sheetName,
		Index:            sheetIndex,
		RowCount:         rowCount,
		Headers:          headers,
		Entities:         entities,
		PreviewRows:      previewRows,
		TextHints:        toDomainHints(hints),
		UnsampledColumns: formats.UnsampledColumns(headers, colTypes, sampleRows, bounds.DataStartIdx),
	}
}

// toDomainHints converts the free-text hints of formats into the domain model.
func toDomainHints(hints []formats.ColumnTextHint) []domain.ColumnTextHint {
	if len(hints) == 0 {
		return nil
	}
	out := make([]domain.ColumnTextHint, len(hints))
	for i, h := range hints {
		out[i] = domain.ColumnTextHint{
			ColumnIndex: h.ColumnIndex,
			Cells:       h.Cells,
			Sampled:     h.Sampled,
			Categories:  h.Categories,
		}
	}
	return out
}

func inspectODS(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open ods file: %w", err)
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to stat ods file: %w", err)
	}

	anon := anonymizer.New(defaultPreviewSalt)
	handler := formats.NewODSHandler(anon)
	sheets, samples, err := handler.InspectRows(file, stat.Size(), 0)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect ods file: %w", err)
	}
	if len(sheets) == 0 {
		return nil, errors.New("ods file has no sheets")
	}

	var allSheets []domain.SheetInfo
	for _, s := range sheets {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sampleRows := samples[s.Name]
		colTypes, hints, err := formats.ResolveSheetTypesViaStream(ctx, path, s.Name, sampleRows, func(oh formats.SheetHeaderFunc, or func([]string) error) error {
			return handler.ForEachSheetDataRow(ctx, file, stat.Size(), s.Name, oh, or)
		})
		if err != nil {
			return nil, err
		}
		sInfo := buildSheetInfoFromRows(s.Name, s.Index, s.RowCount, sampleRows, colTypes, hints, anon)
		allSheets = append(allSheets, sInfo)
	}

	primarySheet := allSheets[0]
	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              "ods",
		FileType:               "table",
		Format:                 "ods",
		SupportedExportFormats: []string{"ods", "xlsx"},
		Size:                   stat.Size(),
		RowCount:               primarySheet.RowCount,
		PageCount:              len(allSheets),
		Entities:               primarySheet.Entities,
		TextHints:              primarySheet.TextHints,
		UnsampledColumns:       primarySheet.UnsampledColumns,
		Headers:                primarySheet.Headers,
		PreviewRows:            primarySheet.PreviewRows,
		Sheets:                 allSheets,
		ActiveSheet:            primarySheet.Name,
	}, nil
}

func inspectXLSB(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	stat, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("failed to stat xlsb file: %w", err)
	}

	anon := anonymizer.New(defaultPreviewSalt)
	handler := formats.NewXLSBHandler(anon)
	sheets, samples, err := handler.InspectRows(path, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect xlsb file: %w", err)
	}
	if len(sheets) == 0 {
		return nil, errors.New("xlsb file has no sheets")
	}

	var allSheets []domain.SheetInfo
	for _, s := range sheets {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sampleRows := samples[s.Name]
		colTypes, hints, err := formats.ResolveSheetTypesViaStream(ctx, path, s.Name, sampleRows, func(oh formats.SheetHeaderFunc, or func([]string) error) error {
			return handler.ForEachSheetDataRow(ctx, path, s.Name, oh, or)
		})
		if err != nil {
			return nil, err
		}
		sInfo := buildSheetInfoFromRows(s.Name, s.Index, s.RowCount, sampleRows, colTypes, hints, anon)
		allSheets = append(allSheets, sInfo)
	}

	primarySheet := allSheets[0]
	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              "xlsb",
		FileType:               "table",
		Format:                 "xlsb",
		SupportedExportFormats: []string{"xlsx"},
		Size:                   stat.Size(),
		RowCount:               primarySheet.RowCount,
		PageCount:              len(allSheets),
		Entities:               primarySheet.Entities,
		TextHints:              primarySheet.TextHints,
		UnsampledColumns:       primarySheet.UnsampledColumns,
		Headers:                primarySheet.Headers,
		PreviewRows:            primarySheet.PreviewRows,
		Sheets:                 allSheets,
		ActiveSheet:            primarySheet.Name,
	}, nil
}

func inspectXLS(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	stat, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("failed to stat xls file: %w", err)
	}

	anon := anonymizer.New(defaultPreviewSalt)
	handler := formats.NewXLSHandler(anon)
	sheets, samples, err := handler.InspectRows(path, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect xls file: %w", err)
	}
	if len(sheets) == 0 {
		return nil, errors.New("xls file has no sheets")
	}

	var allSheets []domain.SheetInfo
	for _, s := range sheets {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sampleRows := samples[s.Name]
		colTypes, hints, err := formats.ResolveSheetTypesViaStream(ctx, path, s.Name, sampleRows, func(oh formats.SheetHeaderFunc, or func([]string) error) error {
			return handler.ForEachSheetDataRow(ctx, path, s.Name, oh, or)
		})
		if err != nil {
			return nil, err
		}
		sInfo := buildSheetInfoFromRows(s.Name, s.Index, s.RowCount, sampleRows, colTypes, hints, anon)
		allSheets = append(allSheets, sInfo)
	}

	primarySheet := allSheets[0]
	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              "xls",
		FileType:               "table",
		Format:                 "xls",
		SupportedExportFormats: []string{"xlsx"},
		Size:                   stat.Size(),
		RowCount:               primarySheet.RowCount,
		PageCount:              len(allSheets),
		Entities:               primarySheet.Entities,
		TextHints:              primarySheet.TextHints,
		UnsampledColumns:       primarySheet.UnsampledColumns,
		Headers:                primarySheet.Headers,
		PreviewRows:            primarySheet.PreviewRows,
		Sheets:                 allSheets,
		ActiveSheet:            primarySheet.Name,
	}, nil
}

func textEntityTypeName(t string) string {
	switch t {
	case "FIO":
		return "ФИО"
	case "LAST_NAME":
		return "Фамилия"
	case "FIRST_NAME":
		return "Имя"
	case "PATRONYMIC":
		return "Отчество"
	case "SNILS":
		return "СНИЛС"
	case "PASSPORT":
		return "Паспорт РФ"
	case "PHONE":
		return "Телефон"
	case "INN":
		return "ИНН"
	case "BANK_CARD":
		return "Банковская карта"
	case "DATE":
		return "Дата"
	case "EMAIL":
		return "Email"
	case "ADDRESS":
		return "Адрес"
	case "GRADE":
		return "Грейд"
	case "EMPLOYEE_ID":
		return "Табельный номер"
	case "OMS":
		return "Полис ОМС"
	case "ID_DOC":
		return "Документы личности"
	case "OGRNIP":
		return "ОГРНИП"
	case "VEHICLE":
		return "Транспорт"
	case "NET_ID":
		return "IP и MAC"
	case "ACCOUNT":
		return "Аккаунты"
	case "SPECIAL":
		return "Особые категории"
	case "SALARY":
		return "Зарплата"
	case "HIDDEN":
		return "Скрыто"
	case "ORG_NAME":
		return "ИП в названиях"
	case "BANK_ACCOUNT":
		return "Банковский счёт"
	default:
		return t
	}
}

func textEntityDetails(t string) (desc, action string) {
	switch t {
	case "FIO":
		return "Фамилии, имена и отчества", "Обезличивание ФИО"
	case "LAST_NAME":
		return "Фамилии", "Обезличивание фамилий"
	case "FIRST_NAME":
		return "Имена", "Обезличивание имён"
	case "PATRONYMIC":
		return "Отчества", "Обезличивание отчеств"
	case "SNILS":
		return "Страховые номера РФ (модуль 101)", "Обезличивание СНИЛС"
	case "PASSPORT":
		return "Серия и номер гражданина РФ", "Обезличивание паспортов"
	case "PHONE":
		return "Мобильные операторы РФ", "Обезличивание телефонов"
	case "INN":
		return "ИНН физлица (алгоритм ФНС)", "Обезличивание ИНН"
	case "BANK_CARD":
		return "Номера банковских карт", "Обезличивание карт"
	case "DATE":
		return "Даты и периоды", "Обезличивание дат"
	case "EMAIL":
		return "Корпоративная и личная почта", "Обезличивание email"
	case "ADDRESS":
		return "Адреса проживания и регистрации", "Обезличивание адресов"
	case "GRADE":
		return "Грейды и квалификационные разряды", "Обезличивание грейдов"
	case "EMPLOYEE_ID":
		return "Табельные номера сотрудников", "Обезличивание табельных номеров"
	case "OMS":
		return "Единый номер полиса ОМС", "Обезличивание полисов ОМС"
	case "ID_DOC":
		return "Загранпаспорт, ВУ, свидетельство о рождении, военный билет, ВНЖ", "Обезличивание документов"
	case "OGRNIP":
		return "Регистрационный номер ИП", "Обезличивание ОГРНИП"
	case "VEHICLE":
		return "Госномер и VIN", "Обезличивание номеров ТС"
	case "NET_ID":
		return "Сетевые адреса устройств", "Обезличивание сетевых адресов"
	case "ACCOUNT":
		return "Ники в мессенджерах и ссылки на профили", "Обезличивание аккаунтов"
	case "SPECIAL":
		return "Здоровье, национальность, убеждения, судимость (ст. 10 152-ФЗ)", "Обезличивание особых категорий"
	default:
		return "Персональные данные", "Обезличивание данных"
	}
}

func inspectDOCX(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open docx file: %w", err)
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to stat docx file: %w", err)
	}

	anon := anonymizer.New(defaultPreviewSalt)
	handler := formats.NewDOCXHandler(anon)
	paramCount, entitiesCounts, snippets, paragraphPreviews, documentBlocks, err := handler.Inspect(file, stat.Size())
	if err != nil {
		return nil, fmt.Errorf("failed to inspect docx file: %w", err)
	}

	var entities []domain.EntityInfo
	for i, ec := range entitiesCounts {
		desc, action := textEntityDetails(ec.Type)
		entities = append(entities, domain.EntityInfo{
			ColumnIndex: i + 1,
			ColumnName:  fmt.Sprintf("%s (%d)", textEntityTypeName(ec.Type), ec.Count),
			Type:        ec.Type,
			Description: desc,
			Action:      action,
		})
	}

	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              "docx",
		FileType:               "text",
		Format:                 "docx",
		SupportedExportFormats: []string{"docx"},
		Size:                   stat.Size(),
		RowCount:               paramCount,
		ParagraphCount:         paramCount,
		PageCount:              1,
		Entities:               entities,
		Headers:                []string{"Тип сущности", "Количество", "Действие"},
		TextSnippets:           snippets,
		ParagraphPreviews:      paragraphPreviews,
		DocumentBlocks:         documentBlocks,
	}, nil
}

func inspectODT(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open odt file: %w", err)
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to stat odt file: %w", err)
	}

	anon := anonymizer.New(defaultPreviewSalt)
	handler := formats.NewODTHandler(anon)
	paramCount, entitiesCounts, snippets, paragraphPreviews, documentBlocks, err := handler.Inspect(file, stat.Size())
	if err != nil {
		return nil, fmt.Errorf("failed to inspect odt file: %w", err)
	}

	var entities []domain.EntityInfo
	for i, ec := range entitiesCounts {
		desc, action := textEntityDetails(ec.Type)
		entities = append(entities, domain.EntityInfo{
			ColumnIndex: i + 1,
			ColumnName:  fmt.Sprintf("%s (%d)", textEntityTypeName(ec.Type), ec.Count),
			Type:        ec.Type,
			Description: desc,
			Action:      action,
		})
	}

	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              "odt",
		FileType:               "text",
		Format:                 "odt",
		SupportedExportFormats: []string{"odt"},
		Size:                   stat.Size(),
		RowCount:               paramCount,
		ParagraphCount:         paramCount,
		PageCount:              1,
		Entities:               entities,
		Headers:                []string{"Тип сущности", "Количество", "Действие"},
		TextSnippets:           snippets,
		ParagraphPreviews:      paragraphPreviews,
		DocumentBlocks:         documentBlocks,
	}, nil
}

func inspectTXT(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open txt file: %w", err)
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("failed to stat txt file: %w", err)
	}

	anon := anonymizer.New(defaultPreviewSalt)
	handler := formats.NewTXTHandler(anon)
	paramCount, entitiesCounts, snippets, paragraphPreviews, documentBlocks, err := handler.Inspect(file)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect txt file: %w", err)
	}

	var entities []domain.EntityInfo
	for i, ec := range entitiesCounts {
		desc, action := textEntityDetails(ec.Type)
		entities = append(entities, domain.EntityInfo{
			ColumnIndex: i + 1,
			ColumnName:  fmt.Sprintf("%s (%d)", textEntityTypeName(ec.Type), ec.Count),
			Type:        ec.Type,
			Description: desc,
			Action:      action,
		})
	}

	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              "txt",
		FileType:               "text",
		Format:                 "txt",
		SupportedExportFormats: []string{"txt"},
		Size:                   stat.Size(),
		RowCount:               paramCount,
		ParagraphCount:         paramCount,
		PageCount:              1,
		Entities:               entities,
		Headers:                []string{"Тип сущности", "Количество", "Действие"},
		TextSnippets:           snippets,
		ParagraphPreviews:      paragraphPreviews,
		DocumentBlocks:         documentBlocks,
	}, nil
}

func inspectPDF(ctx context.Context, path string) (*domain.FileInfo, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	pdfBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read pdf: %w", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		return nil, errors.New("invalid PDF file: missing %PDF- header")
	}

	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	snippets, entities, fullText, pageCount := extractPDFInfo(ctx, pdfBytes)
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}

	snippetPreview := fullText
	if len([]rune(snippetPreview)) > 600 {
		snippetPreview = string([]rune(snippetPreview)[:600]) + "..."
	}

	snippetRedacted := snippetPreview
	for _, s := range snippets {
		if strings.Contains(snippetRedacted, s.Original) {
			snippetRedacted = strings.ReplaceAll(snippetRedacted, s.Original, formats.BlackoutMarker)
		}
	}
	if !strings.Contains(snippetRedacted, formats.BlackoutMarker) && len(snippets) > 0 {
		firstOrig := snippets[0].Original
		if idx := strings.Index(fullText, firstOrig); idx != -1 {
			start := idx - 100
			if start < 0 {
				start = 0
			}
			for start > 0 && !utf8.RuneStart(fullText[start]) {
				start--
			}
			end := idx + len(firstOrig) + 200
			if end > len(fullText) {
				end = len(fullText)
			}
			for end < len(fullText) && !utf8.RuneStart(fullText[end]) {
				end++
			}
			focused := fullText[start:end]
			for _, s := range snippets {
				if strings.Contains(focused, s.Original) {
					focused = strings.ReplaceAll(focused, s.Original, formats.BlackoutMarker)
				}
			}
			snippetRedacted = focused
		}
	}

	return &domain.FileInfo{
		Path:                   path,
		Name:                   filepath.Base(path),
		Extension:              "pdf",
		FileType:               "pdf",
		Format:                 "pdf",
		SupportedExportFormats: []string{"pdf"},
		Size:                   int64(len(pdfBytes)),
		RowCount:               0,
		ParagraphCount:         0,
		PageCount:              pageCount,
		Entities:               entities,
		Headers:                []string{"Тип сущности", "Количество", "Действие"},
		TextSnippets:           snippets,
		PDFTextSnippet:         snippetPreview,
		PDFRedactedSnippet:     snippetRedacted,
	}, nil
}

// extractPDFInfo runs the shared Go detector over the text of every page. It is
// the only PII detection for PDF: the preview only places overlays on what it returns.
func extractPDFInfo(ctx context.Context, pdfBytes []byte) ([]formats.DocxTextSnippet, []domain.EntityInfo, string, int) {
	pages, err := formats.ExtractPDFPageTexts(pdfBytes)
	pageCount := 0
	texts := make([]string, 0, len(pages))
	for _, p := range pages {
		if p.Page > 0 {
			pageCount++
		}
		if p.Text != "" {
			texts = append(texts, p.Text)
		}
	}
	if err != nil || pageCount == 0 {
		pageCount = 1
	}

	entityTypeCounts := make(map[string]int)
	var snippets []formats.DocxTextSnippet

	personIdx := detector.NewPersonIndex()
	for _, p := range pages {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		personIdx.AddText(p.Text)
	}

	for _, p := range pages {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		for _, m := range formats.FindDocumentTextMatches(p.Text, nil, personIdx) {
			entityTypeCounts[string(m.EntityType)]++
			snippets = append(snippets, formats.DocxTextSnippet{
				Original:   m.Value,
				Anonymized: formats.BlackoutMarker,
				Type:       string(m.EntityType),
				Page:       p.Page,
			})
		}
	}

	entityOrder := []string{
		"FIO", "SNILS", "PASSPORT", "OMS", "ID_DOC", "PHONE", "INN", "OGRNIP",
		"BANK_CARD", "CARD", "EMAIL", "VEHICLE", "NET_ID", "ACCOUNT", "ADDRESS", "SPECIAL", "DATE",
	}
	var entities []domain.EntityInfo
	cardIdx := 1

	for _, et := range entityOrder {
		count, ok := entityTypeCounts[et]
		if ok && count > 0 {
			desc, _ := textEntityDetails(et)
			entities = append(entities, domain.EntityInfo{
				ColumnIndex: cardIdx,
				ColumnName:  fmt.Sprintf("%s (%d)", textEntityTypeName(et), count),
				Type:        et,
				Description: desc,
				Action:      "Черная векторная плашка",
			})
			cardIdx++
		}
	}

	var extraTypes []string
	for et, count := range entityTypeCounts {
		found := false
		for _, ordered := range entityOrder {
			if ordered == et {
				found = true
				break
			}
		}
		if !found && count > 0 {
			extraTypes = append(extraTypes, et)
		}
	}
	sort.Strings(extraTypes)
	for _, et := range extraTypes {
		count := entityTypeCounts[et]
		desc, _ := textEntityDetails(et)
		entities = append(entities, domain.EntityInfo{
			ColumnIndex: cardIdx,
			ColumnName:  fmt.Sprintf("%s (%d)", textEntityTypeName(et), count),
			Type:        et,
			Description: desc,
			Action:      "Черная векторная плашка",
		})
		cardIdx++
	}

	return snippets, entities, strings.Join(texts, "\n"), pageCount
}

func formatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d Б", bytes)
	}
	units := []string{"КБ", "МБ", "ГБ", "ТБ"}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit && exp < len(units)-1; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), units[exp])
}
