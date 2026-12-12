package formats

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"

	"github.com/xuri/excelize/v2"

	"dep_service/pkg/depmap"
	"dep_service/pkg/detector"
)

// errSkipODSSheet, returned from odsScanVisitor.onSheet, makes the scanner pass
// over the rows of that sheet without parsing them.
var errSkipODSSheet = errors.New("skip ods sheet")

// odsStreamRewriter copies content.xml from a streaming tokenizer to w, applying
// replacements in ascending offset order. It keeps the tokenizer window from the
// first byte not yet written, so memory is bounded by the rows still pending.
type odsStreamRewriter struct {
	t    *odsTokenizer
	w    io.Writer
	last int
	// hidden, when set, holds edits outside cell values (annotation authors and
	// text, link targets), queued in document order and written out on flush.
	hidden *odsHiddenEdits
}

func newODSStreamRewriter(t *odsTokenizer, w io.Writer) *odsStreamRewriter {
	t.keep = 0
	return &odsStreamRewriter{t: t, w: w}
}

func (rw *odsStreamRewriter) apply(reps []textReplacement) error {
	sort.Slice(reps, func(i, j int) bool { return reps[i].start < reps[j].start })
	for _, r := range reps {
		if r.start < rw.last || r.start > r.end || r.end > rw.t.offset() {
			continue
		}
		if err := rw.flushTo(r.start); err != nil {
			return err
		}
		if len(r.newText) > 0 {
			if _, err := rw.w.Write(r.newText); err != nil {
				return err
			}
		}
		rw.last = r.end
		rw.t.keep = r.end
	}
	return nil
}

// flushTo writes the bytes up to the absolute offset off, applying the queued
// hidden-data edits that end there or before.
func (rw *odsStreamRewriter) flushTo(off int) error {
	if h := rw.hidden; h != nil {
		for len(h.queue) > 0 && h.queue[0].end <= off {
			e := h.queue[0]
			h.queue = h.queue[1:]
			if e.start < rw.last {
				// Overlaps a cell edit already written: that edit wins.
				continue
			}
			if err := rw.write(e.start); err != nil {
				return err
			}
			if _, err := rw.w.Write(e.newText); err != nil {
				return err
			}
			rw.last = e.end
			rw.t.keep = e.end
		}
	}
	return rw.write(off)
}

// write writes the unchanged bytes up to the absolute offset off.
func (rw *odsStreamRewriter) write(off int) error {
	if off <= rw.last {
		return nil
	}
	if _, err := rw.w.Write(rw.t.slice(rw.last, off)); err != nil {
		return err
	}
	rw.last = off
	rw.t.keep = off
	return nil
}

// finish writes the rest of the document; the tokenizer must have reached EOF.
func (rw *odsStreamRewriter) finish() error {
	return rw.flushTo(rw.t.offset())
}

// odsStreamRow is a parsed row waiting for its sheet plan or its free-text batch.
type odsStreamRow struct {
	idx int
	row *odsRow
	end int // absolute offset just past the row
}

// odsStreamSheet is the state of one sheet during a streaming pass.
type odsStreamSheet struct {
	idx     int
	name    string
	skip    bool
	plan    *odsSheetPlan
	sample  [][]string
	fill    SampleFill
	pending []odsStreamRow
}

// odsStreamPass anonymizes content.xml in one streaming pass. The plan of a sheet
// (header, column types) comes from its first rows, which wait until it is ready;
// when a sheet needs a person index, that sheet alone is read once more ahead of
// time from a second stream of the archive.
type odsStreamPass struct {
	ctx         context.Context
	options     map[string]interface{}
	targetSheet string
	// open returns a new stream of content.xml, for building person indexes.
	open func() (io.ReadCloser, error)
	// sheetStart is called once a sheet's plan is ready (may be nil).
	sheetStart func(sh *odsStreamSheet) error
	// row handles a row of a planned sheet, in document order.
	row func(sh *odsStreamSheet, r odsStreamRow) error
	// skipped is called with the end offset of rows and sheets not processed (may be nil).
	skipped func(end int) error
	// sheetEnd is called after the last row of a processed sheet (may be nil).
	sheetEnd func(sh *odsStreamSheet) error
	// hidden, when set, collects edits of hidden data from every token.
	hidden *odsHiddenEdits
}

func (p *odsStreamPass) run(t *odsTokenizer) error {
	var cur *odsStreamSheet
	var skippedRow func() error
	if p.skipped != nil {
		// Write a skipped sheet out row by row instead of holding it until its end.
		skippedRow = func() error { return p.skipped(t.offset()) }
	}
	return scanODSTokens(t, true, true, odsScanVisitor{
		hidden:       p.hidden,
		onSkippedRow: skippedRow,
		onSheet: func(idx int, name string) error {
			cur = &odsStreamSheet{idx: idx, name: name}
			if p.targetSheet != "" && name != p.targetSheet {
				cur.skip = true
				return errSkipODSSheet
			}
			return nil
		},
		onRow: func(_ int, _ string, rowIdx int, row *odsRow) error {
			if err := p.ctx.Err(); err != nil {
				return err
			}
			r := odsStreamRow{idx: rowIdx, row: row, end: t.offset()}
			if cur.plan == nil {
				values := rowToStrings(*row)
				cur.sample = append(cur.sample, values)
				cur.pending = append(cur.pending, r)
				if cur.fill.Add(values); !cur.fill.Full() {
					return nil
				}
				return p.ready(cur)
			}
			return p.handle(cur, r)
		},
		onSheetEnd: func(_ int, _ string, _ int) error {
			sh := cur
			cur = nil
			if sh.skip {
				if p.skipped != nil {
					return p.skipped(t.offset())
				}
				return nil
			}
			if sh.plan == nil {
				if err := p.ready(sh); err != nil {
					return err
				}
			}
			if err := sh.plan.batch.Flush(); err != nil {
				return err
			}
			sh.plan.late.report(p.options)
			if p.sheetEnd != nil {
				return p.sheetEnd(sh)
			}
			return nil
		},
	})
}

// ready plans a sheet from its sample and handles the rows held back meanwhile.
func (p *odsStreamPass) ready(sh *odsStreamSheet) error {
	plan, err := planODSFromSample(p.ctx, sh.name, sh.sample, p.options)
	if err != nil {
		return err
	}
	if plan.personIdx != nil {
		if err := p.indexSheet(sh.idx, plan); err != nil {
			return err
		}
	}
	plan.batch, plan.personIdx = NewFreeTextBatch(plan.colTypes, plan.disabledMap, plan.personIdx)
	sh.plan = plan
	sh.sample = nil
	if p.sheetStart != nil {
		if err := p.sheetStart(sh); err != nil {
			return err
		}
	}
	pending := sh.pending
	sh.pending = nil
	for _, r := range pending {
		if err := p.handle(sh, r); err != nil {
			return err
		}
	}
	return nil
}

func (p *odsStreamPass) handle(sh *odsStreamSheet, r odsStreamRow) error {
	if sh.plan.late != nil && r.idx > sh.plan.headerRowIndex {
		sh.plan.late.row(rowToStrings(*r.row))
	}
	return sh.plan.batch.Do(sh.plan.rowCells(r.row), func() error {
		return p.row(sh, r)
	})
}

// indexSheet fills plan.personIdx from every data row of sheet sheetIdx, read
// from a separate stream of content.xml.
func (p *odsStreamPass) indexSheet(sheetIdx int, plan *odsSheetPlan) error {
	rc, err := p.open()
	if err != nil {
		return err
	}
	defer rc.Close()
	err = scanODSTokens(newODSTokenizer(rc), false, false, odsScanVisitor{
		onSheet: func(idx int, _ string) error {
			if idx != sheetIdx {
				return errSkipODSSheet
			}
			return nil
		},
		onRow: func(idx int, _ string, rowIdx int, row *odsRow) error {
			if err := p.ctx.Err(); err != nil {
				return err
			}
			if rowIdx > plan.headerRowIndex {
				IndexSheetRow(plan.personIdx, plan.colTypes, plan.disabledMap, rowToStrings(*row))
			}
			return nil
		},
		onSheetEnd: func(idx int, _ string, _ int) error {
			if idx == sheetIdx {
				return errStopODSScan
			}
			return nil
		},
	})
	if err != nil {
		return fmt.Errorf("failed to index sheet: %w", err)
	}
	return nil
}

// planODSFromSample resolves the header and column types of a sheet from its
// leading rows. plan.personIdx is a new empty index when the sheet needs one.
func planODSFromSample(ctx context.Context, name string, sample [][]string, options map[string]interface{}) (*odsSheetPlan, error) {
	plan := &odsSheetPlan{}
	plan.headerRowIndex, plan.headers = FindHeaderRow(sample)
	plan.disabledMap = BuildDisabledMap(name, options)
	var dataSample [][]string
	if plan.headerRowIndex+1 <= len(sample) {
		dataSample = sample[plan.headerRowIndex+1:]
	}
	var err error
	plan.colTypes, err = ResolveSheetColumnTypes(ctx, name, plan.headers, dataSample, nil, options, plan.disabledMap)
	if err != nil {
		return nil, err
	}
	plan.exclusions = FreeTextExclusions(name, options)
	plan.late = newLateColumnCheck(name, plan.headers, plan.colTypes, plan.disabledMap, sample, plan.headerRowIndex+1, options)
	if SheetNeedsPersonIndex(plan.colTypes, plan.disabledMap, plan.exclusions, options) {
		plan.personIdx = detector.NewPersonIndex()
	}
	return plan, nil
}

// odsOpenArchive opens the ODS archive and returns a function that streams its content.xml.
func odsOpenArchive(r io.ReaderAt, size int64) (*zip.Reader, func() (io.ReadCloser, error), error) {
	if r == nil {
		return nil, nil, errors.New("reader cannot be nil")
	}
	if size <= 0 {
		return nil, nil, errors.New("invalid file size")
	}
	zr, err := zip.NewReader(newReadAheadReaderAt(r, size), size)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open source ods zip: %w", err)
	}
	open := func() (io.ReadCloser, error) { return odsContentEntry(zr) }
	return zr, open, nil
}

// odsContentEntry opens content.xml of zr as a size-limited stream.
func odsContentEntry(zr *zip.Reader) (io.ReadCloser, error) {
	for _, f := range zr.File {
		if f.Name != "content.xml" {
			continue
		}
		if f.UncompressedSize64 > uint64(maxArchiveEntryBytes) {
			return nil, fmt.Errorf("content.xml exceeds maximum allowed size (%d bytes)", maxArchiveEntryBytes)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("failed to open content.xml: %w", err)
		}
		// Decompression runs ahead on its own goroutine while the caller parses.
		return newAsyncReader(struct {
			io.Reader
			io.Closer
		}{io.LimitReader(rc, maxArchiveEntryBytes), rc}), nil
	}
	return nil, errors.New("content.xml not found in ods archive")
}

// Process reads sheets and rows from r, anonymizes detected PII columns,
// writes the output ODS archive to w, and returns the populated DepMap.
//
// content.xml is streamed: it is rewritten on the fly in one pass, holding only
// the rows waiting for their sheet plan or free-text batch.
func (h *ODSHandler) Process(ctx context.Context, r io.ReaderAt, size int64, w io.Writer, options map[string]interface{}) (*depmap.DepMap, error) {
	if h.Anon == nil {
		return nil, fmt.Errorf("anonymizer is not initialized")
	}
	if w == nil {
		return nil, errors.New("writer cannot be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	zr, open, err := odsOpenArchive(r, size)
	if err != nil {
		return nil, err
	}
	dm, ts, targetSheet, progressFn := odsProcessSetup(options)
	hidden := newODSAnonymizeHiddenEdits(options, ts, dm)

	processedRows := 0
	err = repackODSZip(zr, w, func(cw io.Writer) error {
		rc, err := open()
		if err != nil {
			return err
		}
		defer rc.Close()
		t := newODSTokenizer(rc)
		rw := newODSStreamRewriter(t, cw)
		rw.hidden = hidden
		pass := &odsStreamPass{
			ctx:         ctx,
			options:     options,
			targetSheet: targetSheet,
			open:        open,
			hidden:      hidden,
			row: func(sh *odsStreamSheet, r odsStreamRow) error {
				processedRows++
				if progressFn != nil && processedRows%50 == 0 {
					progressFn(processedRows)
				}
				plan := sh.plan
				if r.idx <= plan.headerRowIndex {
					plan = plan.leading(r.row)
				}
				if err := rw.apply(odsAnonymizeRow(r.row, plan, ts, dm)); err != nil {
					return err
				}
				return rw.flushTo(r.end)
			},
			skipped: rw.flushTo,
		}
		if err := pass.run(t); err != nil {
			return err
		}
		return rw.finish()
	}, func(styles []byte) ([]byte, error) {
		return anonymizeODFStyles(styles, getDisabledEntityTypes(options), ts, dm)
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("failed to repack ods zip: %w", err)
	}
	if progressFn != nil {
		progressFn(processedRows)
	}
	return dm, nil
}

// ProcessToXLSX anonymizes the ODS document and writes the result as an
// Excel workbook, streaming content.xml and each sheet's rows.
func (h *ODSHandler) ProcessToXLSX(ctx context.Context, r io.ReaderAt, size int64, w io.Writer, options map[string]interface{}) (*depmap.DepMap, error) {
	if h.Anon == nil {
		return nil, fmt.Errorf("anonymizer is not initialized")
	}
	if w == nil {
		return nil, errors.New("writer cannot be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	_, open, err := odsOpenArchive(r, size)
	if err != nil {
		return nil, err
	}
	dm, ts, targetSheet, progressFn := odsProcessSetup(options)

	outFile := excelize.NewFile()
	defer outFile.Close()

	rc, err := open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	sheets := 0
	var sw *excelize.StreamWriter
	totalProcessedRows := 0
	pass := &odsStreamPass{
		ctx:         ctx,
		options:     options,
		targetSheet: targetSheet,
		open:        open,
		sheetStart: func(sh *odsStreamSheet) error {
			if err := addOutputSheet(outFile, sheets, sh.name); err != nil {
				return err
			}
			sheets++
			var err error
			if sw, err = outFile.NewStreamWriter(sh.name); err != nil {
				return fmt.Errorf("failed to create stream writer for sheet %s: %w", sh.name, err)
			}
			return nil
		},
		row: func(sh *odsStreamSheet, r odsStreamRow) error {
			plan := sh.plan
			rowValues := rowToStrings(*r.row)
			rowCells := make([]interface{}, len(rowValues))
			for cIdx, val := range rowValues {
				col1Based := cIdx + 1
				colType := ColUnknown
				if cIdx < len(plan.colTypes) {
					colType = plan.colTypes[cIdx]
				}
				if r.idx <= plan.headerRowIndex {
					// A title or header row: searched as free text (see AnonymizeLeadingRow).
					colType = ColFreeText
				} else if plan.disabledMap[col1Based] || colType == ColUnknown {
					rowCells[cIdx] = val
					continue
				}
				exclusions := plan.exclusions[col1Based]
				if r.idx <= plan.headerRowIndex {
					exclusions = nil
				}
				newVal, changed := ApplyCellExcludingInContext(ts, colType, val, dm, exclusions, plan.personIdx)
				if changed && r.idx > plan.headerRowIndex {
					var headerName string
					if cIdx < len(plan.headers) {
						headerName = plan.headers[cIdx]
					}
					dm.AddTargetHeader(headerName)
				}
				rowCells[cIdx] = newVal
			}
			cellCoord, err := excelize.CoordinatesToCellName(1, r.idx+1)
			if err != nil {
				return fmt.Errorf("invalid coordinate at row %d: %w", r.idx+1, err)
			}
			if err := sw.SetRow(cellCoord, rowCells); err != nil {
				return fmt.Errorf("failed to stream row %d: %w", r.idx+1, err)
			}
			totalProcessedRows++
			if progressFn != nil && totalProcessedRows%100 == 0 {
				progressFn(totalProcessedRows)
			}
			return nil
		},
		sheetEnd: func(sh *odsStreamSheet) error {
			if err := sw.Flush(); err != nil {
				return fmt.Errorf("failed to flush sheet %s: %w", sh.name, err)
			}
			return nil
		},
	}
	if err := pass.run(newODSTokenizer(rc)); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("failed to parse content.xml: %w", err)
	}

	if progressFn != nil {
		progressFn(totalProcessedRows)
	}
	if err := writeExcelFile(outFile, w); err != nil {
		return nil, fmt.Errorf("failed to write xlsx output: %w", err)
	}
	return dm, nil
}
