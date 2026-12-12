package formats

import (
	"bufio"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"

	"dep_service/internal/domain"
	"dep_service/pkg/anonymizer"
	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// CSVHandler implements FormatHandler for CSV and TSV files using buffered I/O.
type CSVHandler struct {
	Anon *anonymizer.Anonymizer
}

// NewCSVHandler creates a new CSVHandler with the given Anonymizer.
func NewCSVHandler(anon *anonymizer.Anonymizer) *CSVHandler {
	return &CSVHandler{Anon: anon}
}

// SupportedExtensions returns file extensions supported by this handler.
func (h *CSVHandler) SupportedExtensions() []string {
	return []string{".csv", ".tsv"}
}

// Process reads CSV rows from r, detects PII columns from the header row,
// anonymizes identified columns using streaming, and writes the result to w.
func (h *CSVHandler) Process(ctx context.Context, r io.Reader, w io.Writer, options map[string]interface{}) error {
	if h.Anon == nil {
		return fmt.Errorf("anonymizer is not initialized")
	}

	if ctx == nil {
		ctx = context.Background()
	}

	var explicitDelim rune
	if options != nil {
		if delim, ok := options["delimiter"].(rune); ok {
			explicitDelim = delim
		} else if delimStr, ok := options["delimiter"].(string); ok && len(delimStr) > 0 {
			explicitDelim = []rune(delimStr)[0]
		} else if c, ok := options["comma"].(rune); ok {
			explicitDelim = c
		}
	}

	var (
		rs          io.ReadSeeker
		startPos    int64
		startPosErr error
	)
	if seeker, ok := r.(io.ReadSeeker); ok {
		startPos, startPosErr = seeker.Seek(0, io.SeekCurrent)
		if startPosErr == nil {
			rs = seeker
		}
	}

	csvReader, comma, err := NewEncodingAwareCSVReader(r, explicitDelim)
	if err != nil {
		return fmt.Errorf("failed to initialize csv reader: %w", err)
	}

	bufWriter := bufio.NewWriter(w)
	defer bufWriter.Flush()

	// Write UTF-8 BOM if requested (e.g. by desktop processor for spreadsheet compatibility)
	if options != nil {
		if writeBOM, ok := options["write_bom"].(bool); ok && writeBOM {
			if err := WriteUTF8BOM(bufWriter); err != nil {
				return fmt.Errorf("failed to write UTF-8 BOM: %w", err)
			}
		}
	}

	csvWriter := csv.NewWriter(bufWriter)
	csvWriter.Comma = comma
	defer csvWriter.Flush()

	salt := ""
	if options != nil {
		if s, ok := options["salt"].(string); ok {
			salt = s
		}
	}
	ts := anonymizer.NewTokenSession(salt)

	var depMap *depmap.DepMap
	if dm, ok := options["depmap"].(*depmap.DepMap); ok {
		depMap = dm
	} else if dm, ok := options["depMap"].(*depmap.DepMap); ok {
		depMap = dm
	}
	if depMap != nil {
		depMap.Mode = string(domain.StrategySemanticTokens)
	}

	var progressFn func(int)
	if cb, ok := options["progress_callback"].(func(int)); ok {
		progressFn = cb
	}

	// Buffer up to 40 leading rows to locate the header row (supporting leading metadata/preambles)
	var initialRows [][]string
	var fill SampleFill
	for !fill.Full() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		rec, err := csvReader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("failed to read csv rows: %w", err)
		}
		initialRows = append(initialRows, rec)
		fill.Add(rec)
	}

	if len(initialRows) == 0 {
		return nil
	}

	headerIdx, headers := FindHeaderRow(initialRows)
	if len(headers) > 0 {
		headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	}

	// Build map of disabled columns (1-based index)
	disabledMap := make(map[int]bool)
	if options != nil {
		if dList, ok := options["disabled_columns"].([]int); ok {
			for _, colIdx := range dList {
				disabledMap[colIdx] = true
			}
		} else if dInterface, ok := options["disabled_columns"].([]interface{}); ok {
			for _, itm := range dInterface {
				if n, ok := itm.(int); ok {
					disabledMap[n] = true
				} else if f, ok := itm.(float64); ok {
					disabledMap[int(f)] = true
				}
			}
		}
	}

	colTypes, err := ResolveSheetColumnTypes(ctx, "", headers, initialRows[headerIdx+1:], nil, options, disabledMap)
	if err != nil {
		return err
	}
	exclusions := FreeTextExclusions("", options)
	late := newLateColumnCheck("", headers, colTypes, disabledMap, initialRows, headerIdx+1, options)

	// Write any preamble rows before the header. They and the header itself may hold PII
	// (a report title, or a data row taken for the header when the file has none).
	for i := 0; i < headerIdx; i++ {
		AnonymizeLeadingRow(ts, initialRows[i], depMap, nil)
		if err := csvWriter.Write(initialRows[i]); err != nil {
			return fmt.Errorf("failed to write preamble row %d: %w", i, err)
		}
	}

	// Write header row
	outHeaders := append([]string(nil), headers...)
	AnonymizeLeadingRow(ts, outHeaders, depMap, nil)
	if err := csvWriter.Write(outHeaders); err != nil {
		return fmt.Errorf("failed to write header row: %w", err)
	}

	rowCount := 0
	shouldShuffle := isShuffleRows(options)
	needsPersonIdx := SheetNeedsPersonIndex(colTypes, disabledMap, exclusions, options)

	transformRow := func(record []string, idx *detector.PersonIndex) []string {
		late.row(record)
		outRow := make([]string, len(record))
		for i, val := range record {
			var ct ColumnType
			col1Based := i + 1
			if i < len(colTypes) && !disabledMap[col1Based] {
				ct = colTypes[i]
			}
			newVal, changed := ApplyCellExcludingInContext(ts, ct, val, depMap, exclusions[col1Based], idx)
			outRow[i] = newVal

			if changed && depMap != nil {
				var headerName string
				if i < len(headers) {
					headerName = headers[i]
				}
				depMap.AddTargetHeader(headerName)
			}
		}
		return outRow
	}

	if !shouldShuffle && needsPersonIdx && rs != nil {
		personIdx := detector.NewPersonIndex()
		for i := headerIdx + 1; i < len(initialRows); i++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			IndexSheetRow(personIdx, colTypes, disabledMap, initialRows[i])
		}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			record, err := csvReader.Read()
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return fmt.Errorf("failed reading csv row: %w", err)
			}
			IndexSheetRow(personIdx, colTypes, disabledMap, record)
		}
		if _, err := rs.Seek(startPos, io.SeekStart); err != nil {
			return fmt.Errorf("failed rewinding csv stream: %w", err)
		}
		csvReader2, _, err := NewEncodingAwareCSVReader(rs, comma)
		if err != nil {
			return fmt.Errorf("failed to reinitialize csv reader: %w", err)
		}
		for i := 0; i <= headerIdx; i++ {
			if _, err := csvReader2.Read(); err != nil {
				return fmt.Errorf("failed skipping csv header on pass 2: %w", err)
			}
		}
		batch, batchIdx := NewFreeTextBatch(colTypes, disabledMap, personIdx)
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			record, err := csvReader2.Read()
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return fmt.Errorf("failed reading csv row: %w", err)
			}
			if err := batch.Do(record, func() error {
				if err := csvWriter.Write(transformRow(record, batchIdx)); err != nil {
					return fmt.Errorf("failed writing csv row: %w", err)
				}
				rowCount++
				if progressFn != nil && rowCount%50 == 0 {
					progressFn(rowCount)
				}
				return nil
			}); err != nil {
				return err
			}
		}
		if err := batch.Flush(); err != nil {
			return err
		}
		if progressFn != nil && rowCount%50 != 0 {
			progressFn(rowCount)
		}
	} else if shouldShuffle || needsPersonIdx {
		var rawDataRows [][]string
		var bufferedBytes int64
		for i := headerIdx + 1; i < len(initialRows); i++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			rawDataRows = append(rawDataRows, initialRows[i])
			for _, cell := range initialRows[i] {
				bufferedBytes += int64(len(cell))
			}
		}
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}

			record, err := csvReader.Read()
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return fmt.Errorf("failed reading csv row: %w", err)
			}
			for _, cell := range record {
				bufferedBytes += int64(len(cell))
			}
			if !shouldShuffle && bufferedBytes > maxTXTIndexBufferBytes {
				return fmt.Errorf("non-seekable csv stream exceeds %d-byte limit for person indexing", maxTXTIndexBufferBytes)
			}
			rawDataRows = append(rawDataRows, record)
		}

		var personIdx *detector.PersonIndex
		if needsPersonIdx {
			personIdx = BuildSheetPersonIndex(colTypes, disabledMap, exclusions, options, rawDataRows)
		}

		type pendingCSVRow struct {
			outRow []string
		}
		batch, batchIdx := NewFreeTextBatch(colTypes, disabledMap, personIdx)
		if shouldShuffle {
			allDataRows := make([]pendingCSVRow, len(rawDataRows))
			for i, rec := range rawDataRows {
				if err := batch.Do(rec, func() error {
					allDataRows[i] = pendingCSVRow{outRow: transformRow(rec, batchIdx)}
					return nil
				}); err != nil {
					return err
				}
			}
			if err := batch.Flush(); err != nil {
				return err
			}
			ShuffleRows(h.Anon, allDataRows)
			for _, pr := range allDataRows {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				if err := csvWriter.Write(pr.outRow); err != nil {
					return fmt.Errorf("failed writing csv row: %w", err)
				}
				rowCount++
				if progressFn != nil && rowCount%50 == 0 {
					progressFn(rowCount)
				}
			}
		} else {
			for _, rec := range rawDataRows {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				if err := batch.Do(rec, func() error {
					if err := csvWriter.Write(transformRow(rec, batchIdx)); err != nil {
						return fmt.Errorf("failed writing csv row: %w", err)
					}
					rowCount++
					if progressFn != nil && rowCount%50 == 0 {
						progressFn(rowCount)
					}
					return nil
				}); err != nil {
					return err
				}
			}
			if err := batch.Flush(); err != nil {
				return err
			}
		}

		if progressFn != nil && rowCount%50 != 0 {
			progressFn(rowCount)
		}
	} else {
		// Write already-buffered data rows directly (streaming mode)
		batch, batchIdx := NewFreeTextBatch(colTypes, disabledMap, nil)
		writeRecord := func(record []string) error {
			return batch.Do(record, func() error {
				if err := csvWriter.Write(transformRow(record, batchIdx)); err != nil {
					return fmt.Errorf("failed writing csv row: %w", err)
				}
				rowCount++
				if progressFn != nil && rowCount%50 == 0 {
					progressFn(rowCount)
				}
				return nil
			})
		}
		for i := headerIdx + 1; i < len(initialRows); i++ {
			if err := writeRecord(initialRows[i]); err != nil {
				return err
			}
		}

		// Stream remaining data rows from file
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}

			record, err := csvReader.Read()
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				return fmt.Errorf("failed reading csv row: %w", err)
			}

			if err := writeRecord(record); err != nil {
				return err
			}
		}
		if err := batch.Flush(); err != nil {
			return err
		}
	}

	csvWriter.Flush()
	if err := csvWriter.Error(); err != nil {
		return fmt.Errorf("csv writer flush error: %w", err)
	}
	if err := bufWriter.Flush(); err != nil {
		return fmt.Errorf("bufio writer flush error: %w", err)
	}
	late.report(options)

	return nil
}
