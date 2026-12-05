package formats

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"dep_service/internal/domain"
)

// extractKeepBoxes reads the boxes of occurrences the user left visible in the
// preview. Text under them is not removed even when it spells a redaction term.
func extractKeepBoxes(options map[string]interface{}) []domain.PDFRedactionBox {
	if options == nil {
		return nil
	}
	switch v := options["keep_boxes"].(type) {
	case []domain.PDFRedactionBox:
		return v
	case []interface{}:
		var boxes []domain.PDFRedactionBox
		for _, item := range v {
			if b, ok := item.(domain.PDFRedactionBox); ok {
				boxes = append(boxes, b)
				continue
			}
			raw, err := json.Marshal(item)
			if err != nil {
				continue
			}
			var b domain.PDFRedactionBox
			if json.Unmarshal(raw, &b) == nil {
				boxes = append(boxes, b)
			}
		}
		return boxes
	}
	return nil
}

func boxesByPageNum(boxes []domain.PDFRedactionBox) map[int][]domain.PDFRedactionBox {
	res := make(map[int][]domain.PDFRedactionBox)
	for _, b := range boxes {
		p := b.Page
		if p <= 0 {
			p = 1
		}
		res[p] = append(res[p], b)
	}
	return res
}

// redactPDFInteractive applies the redaction chosen in the preview: it removes
// the text under the boxes and every occurrence of the terms (except those the
// user left visible) from the content streams, and blacks out the boxes and the
// removed occurrences that no box covers.
func redactPDFInteractive(ctx context.Context, objects []pdfObject, objMap map[int]*pdfObject, pageTree []pdfPageTreeEntry, fallback map[string]*pdfCMap, boxes, keep []domain.PDFRedactionBox, terms []string) error {
	fontSet := newPDFFontSet(objMap)
	boxPages := boxesByPageNum(boxes)
	keepPages := boxesByPageNum(keep)

	type streamPlace struct {
		page   *pdfPageTreeEntry
		isForm bool
	}
	places := make(map[int]streamPlace)
	var order []int // page content in page order, then the forms they use
	for pi := range pageTree {
		p := &pageTree[pi]
		for ci, id := range p.ContentRefs {
			if _, seen := places[id]; !seen {
				places[id] = streamPlace{page: p, isForm: ci >= p.NumContents}
				order = append(order, id)
			}
		}
	}
	for i := range objects {
		if _, seen := places[objects[i].ID]; !seen && reSubtypeForm.Match(objects[i].DictHeader) {
			order = append(order, objects[i].ID)
		}
	}

	data := make(map[int][]byte)
	changed := make(map[int]bool)
	streamRects := make(map[int][]BoundingBox)
	placedByPage := make(map[int]map[string]pdfMatrix) // page number → CTM at "/Name Do"

	for _, id := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		obj, ok := objMap[id]
		if !ok || !obj.HasStream || len(obj.StreamData) == 0 || !isContentStream(obj.DictHeader) {
			continue
		}
		raw, ok := pdfInflate(obj)
		if !ok || isCMapStream(raw) {
			continue
		}

		sc := &pdfStreamCtx{fontSet: fontSet, fallback: fallback, ctm: identityMatrix}
		var pageBoxes, pageKeep []domain.PDFRedactionBox
		var dicts []string
		place, onPage := places[id]
		if onPage {
			dicts = append(dicts, place.page.Dict)
			placed := placedByPage[place.page.Num]
			if placed == nil {
				placed = make(map[string]pdfMatrix)
				placedByPage[place.page.Num] = placed
			}
			usable := true
			if place.isForm {
				// Boxes are in page space: they apply to a form only where the
				// page content places it.
				ctm, found := formPlacement(fontSet, place.page.Dict, id, placed)
				sc.ctm, usable = ctm, found
			} else {
				sc.placed = placed
			}
			if usable {
				pageBoxes = boxPages[place.page.Num]
				pageKeep = keepPages[place.page.Num]
			}
		}
		dicts = append(dicts, string(obj.DictHeader))
		sc.fonts = fontSet.fontsFor(dicts...)

		out, modified, rects := redactStreamGlyphs(raw, sc, pageBoxes, pageKeep, terms)
		data[id] = out
		if modified {
			changed[id] = true
		}
		if len(rects) > 0 {
			if onPage && place.isForm {
				// Rectangles of a form are in its own space; undo the placement.
				rects = unplaceRects(rects, sc.ctm)
			}
			streamRects[id] = rects
		}
	}

	// Black boxes go at the end of the page's last content stream, outside any
	// transformation the content leaves behind: the first stream opens a
	// q that the last one closes before drawing.
	prefix := make(map[int][]byte)
	suffix := make(map[int][]byte)
	drawn := make(map[int]bool)
	for pi := range pageTree {
		p := &pageTree[pi]
		if p.NumContents == 0 {
			continue
		}
		var buf bytes.Buffer
		if !drawn[p.Num] {
			for _, b := range boxPages[p.Num] {
				fmt.Fprintf(&buf, "q 0 0 0 rg %.3f %.3f %.3f %.3f re f Q\n", b.X, b.Y, b.Width, b.Height)
			}
			drawn[p.Num] = true
		}
		for _, id := range p.ContentRefs[:p.NumContents] {
			writeRects(&buf, streamRects[id])
			delete(streamRects, id)
		}
		if buf.Len() == 0 {
			continue
		}
		// The q … Q pair goes around the first and the last stream that can be
		// rewritten; an empty stream in /Contents must not drop the boxes.
		first, last := -1, -1
		for _, id := range p.ContentRefs[:p.NumContents] {
			if _, ok := data[id]; ok {
				if first < 0 {
					first = id
				}
				last = id
			}
		}
		if first < 0 {
			continue
		}
		prefix[first] = append(prefix[first], "q\n"...)
		suffix[last] = append(suffix[last], "\nQ\n"...)
		suffix[last] = append(suffix[last], buf.Bytes()...)
	}
	// Form XObjects draw in their own space.
	for id, rects := range streamRects {
		var buf bytes.Buffer
		writeRects(&buf, rects)
		prefix[id] = append(prefix[id], "q\n"...)
		suffix[id] = append(suffix[id], "\nQ\n"...)
		suffix[id] = append(suffix[id], buf.Bytes()...)
	}

	for i := range objects {
		obj := &objects[i]
		out, ok := data[obj.ID]
		if !ok || (!changed[obj.ID] && prefix[obj.ID] == nil && suffix[obj.ID] == nil) {
			continue
		}
		var full []byte
		full = append(full, prefix[obj.ID]...)
		full = append(full, out...)
		full = append(full, suffix[obj.ID]...)
		if obj.Compressed || len(pdfStreamFilters(obj.DictHeader)) > 0 {
			// Any decoded chain is written back as FlateDecode alone.
			var buf bytes.Buffer
			zw := zlib.NewWriter(&buf)
			_, _ = zw.Write(full)
			_ = zw.Close()
			obj.StreamData = buf.Bytes()
			obj.DictHeader = setFlateFilter(obj.DictHeader)
			obj.Compressed = true
		} else {
			obj.StreamData = full
		}
		obj.DictHeader = updateStreamLength(obj.DictHeader, len(obj.StreamData))
	}
	return nil
}

func writeRects(buf *bytes.Buffer, rects []BoundingBox) {
	for _, r := range rects {
		fmt.Fprintf(buf, "q 0 0 0 rg %.3f %.3f %.3f %.3f re f Q\n", r.X, r.Y, r.W, r.H)
	}
}

var reFormMatrix = regexp.MustCompile(`/Matrix\s*\[([^\]]*)\]`)

// formPlacement returns the CTM a form XObject starts with on a page: its
// /Matrix and the CTM at the "/Name Do" that draws it. False if the page
// content does not draw it directly.
func formPlacement(fs *pdfFontSet, pageDict string, formID int, placed map[string]pdfMatrix) (pdfMatrix, bool) {
	for name, id := range fs.xobjectNames(pageDict) {
		if id != formID {
			continue
		}
		ctm, ok := placed[name]
		if !ok {
			continue
		}
		m := identityMatrix
		if mm := reFormMatrix.FindStringSubmatch(string(fs.objMap[formID].DictHeader)); len(mm) > 1 {
			if f := strings.Fields(mm[1]); len(f) == 6 {
				for i := range m {
					m[i], _ = strconv.ParseFloat(f[i], 64)
				}
			}
		}
		return m.mul(ctm), true
	}
	return identityMatrix, false
}

// unplaceRects maps rectangles from page space back into a form's space.
func unplaceRects(rects []BoundingBox, ctm pdfMatrix) []BoundingBox {
	det := ctm[0]*ctm[3] - ctm[1]*ctm[2]
	if det == 0 {
		return nil
	}
	inv := pdfMatrix{
		ctm[3] / det, -ctm[1] / det, -ctm[2] / det, ctm[0] / det,
		(ctm[2]*ctm[5] - ctm[3]*ctm[4]) / det, (ctm[1]*ctm[4] - ctm[0]*ctm[5]) / det,
	}
	out := make([]BoundingBox, 0, len(rects))
	for _, r := range rects {
		var box pdfRect
		for k, pt := range [4][2]float64{{r.X, r.Y}, {r.X + r.W, r.Y}, {r.X, r.Y + r.H}, {r.X + r.W, r.Y + r.H}} {
			x, y := inv.apply(pt[0], pt[1])
			if k == 0 {
				box = pdfRect{x, y, x, y}
			} else {
				box = box.union(pdfRect{x, y, x, y})
			}
		}
		out = append(out, BoundingBox{X: box.minX, Y: box.minY, W: box.maxX - box.minX, H: box.maxY - box.minY})
	}
	return out
}

var reBTOperator = regexp.MustCompile(`(^|\s)BT(\s|$)`)

// isCMapStream reports whether a stream reached from a page is a CMap program
// rather than page content: it defines a CMap and draws no text. A page that
// merely shows the word "begincmap" still has BT and is redacted.
func isCMapStream(raw []byte) bool {
	return bytes.Contains(raw, []byte("begincmap")) &&
		bytes.Contains(raw, []byte("endcmap")) &&
		!reBTOperator.Match(raw)
}
