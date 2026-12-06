package formats

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"dep_service/internal/domain"
	"dep_service/pkg/detector"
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

// pdfRedaction is one redaction of a document: what to remove and where.
type pdfRedaction struct {
	objMap    map[int]*pdfObject
	fontSet   *pdfFontSet
	fallback  map[string]*pdfCMap
	boxes     map[int][]domain.PDFRedactionBox // by page number
	keep      map[int][]domain.PDFRedactionBox
	terms     []string
	detect    bool // also remove what the PII detector finds (no preview boxes)
	disabled  map[string]bool
	personIdx *detector.PersonIndex

	nextID   int
	added    []pdfObject            // copies of form XObjects
	content  map[int][]byte         // new decoded content by object
	variants map[int]map[string]int // form → its content for one placement → object drawn there
	renames  int
}

const maxFormDepth = 12

// redactPDFGlyphs is the PDF redaction: it removes from the text layer the
// text under the boxes chosen in the preview and every occurrence of the terms
// (except those the user left visible under keep boxes) and blacks out the
// boxes and the removed occurrences that no box covers. Without boxes it also
// removes what the PII detector finds in the text. Form XObjects are redacted
// per placement: a form drawn in several places with different results gets a
// copy for each result. It returns the new objects to append.
func redactPDFGlyphs(ctx context.Context, objects []pdfObject, objMap map[int]*pdfObject, pageTree []pdfPageTreeEntry, fallback map[string]*pdfCMap, boxes, keep []domain.PDFRedactionBox, terms []string, disabled map[string]bool) ([]pdfObject, error) {
	fontSet, err := newPDFFontSetChecked(objMap)
	if err != nil {
		return nil, err
	}
	r := &pdfRedaction{
		objMap:   objMap,
		fontSet:  fontSet,
		fallback: fallback,
		boxes:    boxesByPageNum(boxes),
		keep:     boxesByPageNum(keep),
		terms:    terms,
		detect:   len(boxes) == 0 && len(keep) == 0,
		disabled: disabled,
		content:  make(map[int][]byte),
		variants: make(map[int]map[string]int),
	}
	for _, o := range objects {
		r.nextID = max(r.nextID, o.ID)
	}

	if r.detect && !disabled["FIO"] {
		r.personIdx = detector.NewPersonIndex()
		if err := r.collectDocumentPersonIndex(ctx, objects, pageTree); err != nil {
			return nil, err
		}
	}

	for pi := range pageTree {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := r.redactPage(&pageTree[pi]); err != nil {
			return nil, err
		}
	}
	// Forms no page draws (annotation appearances, say): no boxes apply, only
	// the terms and, without boxes, what the detector finds.
	for i := range objects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := objects[i].ID
		if _, seen := r.variants[id]; !seen && reSubtypeForm.Match(objects[i].DictHeader) {
			if _, err := r.redactForm(id, identityMatrix, nil, 0, nil); err != nil {
				return nil, err
			}
		}
	}

	for i := range objects {
		r.store(&objects[i])
	}
	for i := range r.added {
		r.store(&r.added[i])
	}
	return r.added, nil
}

// redactPage redacts the content streams of a page and draws its black boxes.
// A content stream that another page shares with a different result gets a
// copy for this page.
func (r *pdfRedaction) redactPage(p *pdfPageTreeEntry) error {
	if p.NumContents == 0 {
		return nil
	}
	var rects []BoundingBox
	var streams []int
	outs := make(map[int][]byte)
	for _, id := range p.ContentRefs[:p.NumContents] {
		obj, ok := r.objMap[id]
		if _, dup := outs[id]; !ok || !obj.HasStream || dup {
			continue
		}
		raw, ok, err := pdfInflateChecked(obj)
		if err != nil {
			return err
		}
		if !ok || isCMapStream(raw) {
			continue
		}
		streams = append(streams, id)
		out, streamRects, err := r.redactStream(raw, []string{p.Res}, []int{p.ResOwner}, identityMatrix, p.Num, []int{id})
		if err != nil {
			return err
		}
		outs[id] = out
		rects = append(rects, streamRects...)
	}
	if len(streams) == 0 {
		return nil
	}

	// Black boxes go at the end of the page's last content stream, outside any
	// transformation the content leaves behind: the first stream opens a q
	// that the last one closes before drawing.
	var buf bytes.Buffer
	for _, b := range r.boxes[p.Num] {
		fmt.Fprintf(&buf, "q 0 0 0 rg %.3f %.3f %.3f %.3f re f Q\n", b.X, b.Y, b.Width, b.Height)
	}
	writeRects(&buf, rects)
	if buf.Len() > 0 {
		first, last := streams[0], streams[len(streams)-1]
		outs[first] = append([]byte("q\n"), outs[first]...)
		outs[last] = append(append(outs[last], "\nQ\n"...), buf.Bytes()...)
	}

	for _, id := range streams {
		raw, _, err := pdfInflateChecked(r.objMap[id])
		if err != nil {
			return err
		}
		drawn := r.variant(id, outs[id], raw)
		if drawn != id && !r.replaceContentsRef(p.ObjID, id, drawn) {
			return fmt.Errorf("cannot redirect shared content stream %d on page %d", id, p.Num)
		}
	}
	return nil
}

var reContentsValue = regexp.MustCompile(`(?s)/Contents\s*(\[[^\]]*\]|\d+\s+\d+\s+R)`)

// replaceContentsRef makes page point at stream to instead of from.
func (r *pdfRedaction) replaceContentsRef(page, from, to int) bool {
	obj, ok := r.objMap[page]
	if !ok {
		return false
	}
	loc := reContentsValue.FindSubmatchIndex(obj.DictHeader)
	if loc == nil {
		return false
	}
	re := regexp.MustCompile(fmt.Sprintf(`\b%d\s+\d+\s+R`, from))
	val := obj.DictHeader[loc[2]:loc[3]]
	m := re.FindIndex(val)
	if m == nil {
		return false
	}
	var h []byte
	h = append(h, obj.DictHeader[:loc[2]+m[0]]...)
	h = append(h, fmt.Sprintf("%d 0 R", to)...)
	h = append(h, obj.DictHeader[loc[2]+m[1]:]...)
	obj.DictHeader = h
	return true
}

// redactStream redacts one content stream whose space maps to the page by
// toPage. resDicts and resOwners are the dictionaries whose resources it
// sees, outermost first, and the objects that hold them; chain lists the
// forms being drawn, to stop recursion. Forms it draws are redacted for this
// placement and renamed when they need a copy. It returns the new content and
// the rectangles to black out, in the stream's space.
func (r *pdfRedaction) redactStream(raw []byte, resDicts []string, resOwners []int, toPage pdfMatrix, page int, chain []int) ([]byte, []BoundingBox, error) {
	sc := &pdfStreamCtx{fontSet: r.fontSet, fallback: r.fallback, ctm: identityMatrix, toPage: toPage, fonts: r.fontSet.fontsFor(resDicts...)}
	plan := planStreamGlyphs(raw, sc, r.boxes[page], r.keep[page], r.terms, r.detect, r.disabled, r.personIdx)

	var edits []pdfEdit
	if len(chain) <= maxFormDepth {
		for _, pl := range plan.placements {
			// The innermost resources that name the XObject draw it.
			formID, level := 0, -1
			for i := len(resDicts) - 1; i >= 0 && level < 0; i-- {
				if id, ok := r.fontSet.xobjectNames(resDicts[i])[pl.name]; ok {
					formID, level = id, i
				}
			}
			obj, ok := r.objMap[formID]
			if level < 0 || !ok || !reSubtypeForm.Match(obj.DictHeader) || slices.Contains(chain, formID) {
				continue
			}
			formToPage := formMatrix(obj).mul(pl.ctm).mul(toPage)
			drawn, err := r.redactForm(formID, formToPage, append(resDicts[:level+1:level+1], string(obj.DictHeader)), page, append(resOwners[:level+1:level+1], formID), chain...)
			if err != nil {
				return nil, nil, err
			}
			if drawn != formID {
				name := r.addXObjectName(resDicts[level], resOwners[level], pl.name, drawn)
				if name != "" {
					edits = append(edits, pdfEdit{start: pl.start, end: pl.end, text: []byte("/" + name)})
				}
			}
		}
	}
	return rewriteShowOps(raw, plan.ops, plan.glyphs, plan.wipe, edits), plan.rects, nil
}

// redactForm redacts a form XObject for one placement and returns the object
// to draw there (see variant).
func (r *pdfRedaction) redactForm(formID int, toPage pdfMatrix, resDicts []string, page int, resOwners []int, chain ...int) (int, error) {
	obj := r.objMap[formID]
	if !obj.HasStream {
		return formID, nil
	}
	raw, ok, err := pdfInflateChecked(obj)
	if err != nil {
		return 0, err
	}
	if !ok || isCMapStream(raw) {
		return formID, nil
	}
	if resDicts == nil {
		resDicts, resOwners = []string{string(obj.DictHeader)}, []int{formID}
	}
	out, rects, err := r.redactStream(raw, resDicts, resOwners, toPage, page, append(chain, formID))
	if err != nil {
		return 0, err
	}
	if len(rects) > 0 {
		var buf bytes.Buffer
		buf.WriteString("q\n")
		buf.Write(out)
		buf.WriteString("\nQ\n")
		writeRects(&buf, rects)
		out = buf.Bytes()
	}

	return r.variant(formID, out, raw), nil
}

func (r *pdfRedaction) collectDocumentPersonIndex(ctx context.Context, objects []pdfObject, pageTree []pdfPageTreeEntry) error {
	visited := make(map[int]bool)
	for pi := range pageTree {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := &pageTree[pi]
		for _, id := range p.ContentRefs[:p.NumContents] {
			if visited[id] {
				continue
			}
			visited[id] = true
			obj, ok := r.objMap[id]
			if !ok || !obj.HasStream {
				continue
			}
			raw, ok, err := pdfInflateChecked(obj)
			if err != nil {
				return err
			}
			if !ok || isCMapStream(raw) {
				continue
			}
			if err := r.indexStreamGlyphs(raw, []string{p.Res}, []int{p.ResOwner}, []int{id}, visited); err != nil {
				return err
			}
		}
	}
	for i := range objects {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := objects[i].ID
		if !visited[id] && objects[i].HasStream && reSubtypeForm.Match(objects[i].DictHeader) {
			visited[id] = true
			raw, ok, err := pdfInflateChecked(&objects[i])
			if err != nil {
				return err
			}
			if !ok || isCMapStream(raw) {
				continue
			}
			if err := r.indexStreamGlyphs(raw, []string{string(objects[i].DictHeader)}, []int{id}, []int{id}, visited); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *pdfRedaction) indexStreamGlyphs(raw []byte, resDicts []string, resOwners, chain []int, visited map[int]bool) error {
	sc := &pdfStreamCtx{fontSet: r.fontSet, fallback: r.fallback, ctm: identityMatrix, toPage: identityMatrix, fonts: r.fontSet.fontsFor(resDicts...)}
	_, glyphs, placements := collectShowGlyphs(raw, sc)
	if len(glyphs) > 0 {
		r.personIdx.AddText(glyphsToLineText(glyphs))
	}
	if len(chain) <= maxFormDepth {
		for _, pl := range placements {
			formID, level := 0, -1
			for i := len(resDicts) - 1; i >= 0 && level < 0; i-- {
				if id, ok := r.fontSet.xobjectNames(resDicts[i])[pl.name]; ok {
					formID, level = id, i
				}
			}
			obj, ok := r.objMap[formID]
			if level < 0 || !ok || !obj.HasStream || !reSubtypeForm.Match(obj.DictHeader) || slices.Contains(chain, formID) || visited[formID] {
				continue
			}
			visited[formID] = true
			formRaw, ok, err := pdfInflateChecked(obj)
			if err != nil {
				return err
			}
			if !ok || isCMapStream(formRaw) {
				continue
			}
			if err := r.indexStreamGlyphs(formRaw, append(resDicts[:level+1:level+1], string(obj.DictHeader)), append(resOwners[:level+1:level+1], formID), append(chain, formID), visited); err != nil {
				return err
			}
		}
	}
	return nil
}

// variant returns the object that draws stream id with content out: id
// itself for its first result, the copy made earlier for a result seen
// before, or a new copy.
func (r *pdfRedaction) variant(id int, out, raw []byte) int {
	seen := r.variants[id]
	if seen == nil {
		seen = make(map[string]int)
		r.variants[id] = seen
	}
	key := string(out)
	if v, ok := seen[key]; ok {
		return v
	}
	v := id
	if len(seen) > 0 {
		obj := r.objMap[id]
		r.nextID++
		v = r.nextID
		r.added = append(r.added, pdfObject{ID: v, DictHeader: append([]byte(nil), obj.DictHeader...), HasStream: true, Compressed: obj.Compressed})
	}
	seen[key] = v
	if !bytes.Equal(out, raw) || v != id {
		r.content[v] = out
	}
	return v
}

// addXObjectName adds name for object id next to the XObject entry old in the
// resources of dict (held by owner) and returns it; "" if there is no place
// for it.
func (r *pdfRedaction) addXObjectName(dict string, owner int, old string, id int) string {
	holder, _, _, ok := r.fontSet.xobjectDict(dict, owner)
	obj, found := r.objMap[holder]
	if !ok || !found {
		return ""
	}
	// Earlier names may have been added to the holder: find the place again.
	h := obj.DictHeader
	end := bytes.LastIndex(h, []byte(">>"))
	if loc := reXObjectInline.FindSubmatchIndex(h); loc != nil {
		end = loc[3]
	}
	if end < 0 {
		return ""
	}
	r.renames++
	name := fmt.Sprintf("%s_r%d", old, r.renames)
	entry := []byte(fmt.Sprintf(" /%s %d 0 R ", name, id))
	nh := make([]byte, 0, len(h)+len(entry))
	nh = append(nh, h[:end]...)
	nh = append(nh, entry...)
	nh = append(nh, h[end:]...)
	obj.DictHeader = nh
	return name
}

// store writes the new content of obj back, compressed if it was encoded.
func (r *pdfRedaction) store(obj *pdfObject) {
	out, ok := r.content[obj.ID]
	if !ok {
		return
	}
	if obj.Compressed || len(pdfStreamFilters(obj.DictHeader)) > 0 {
		// Any decoded chain is written back as FlateDecode alone.
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		_, _ = zw.Write(out)
		_ = zw.Close()
		obj.StreamData = buf.Bytes()
		obj.DictHeader = setFlateFilter(obj.DictHeader)
		obj.Compressed = true
	} else {
		obj.StreamData = out
	}
	obj.DictHeader = updateStreamLength(obj.DictHeader, len(obj.StreamData))
}

func writeRects(buf *bytes.Buffer, rects []BoundingBox) {
	for _, r := range rects {
		fmt.Fprintf(buf, "q 0 0 0 rg %.3f %.3f %.3f %.3f re f Q\n", r.X, r.Y, r.W, r.H)
	}
}

var reFormMatrix = regexp.MustCompile(`/Matrix\s*\[([^\]]*)\]`)

// formMatrix returns the /Matrix of a form XObject.
func formMatrix(obj *pdfObject) pdfMatrix {
	m := identityMatrix
	if mm := reFormMatrix.FindStringSubmatch(string(obj.DictHeader)); len(mm) > 1 {
		if f := strings.Fields(mm[1]); len(f) == 6 {
			for i := range m {
				m[i], _ = strconv.ParseFloat(f[i], 64)
			}
		}
	}
	return m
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
