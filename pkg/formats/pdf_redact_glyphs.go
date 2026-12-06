package formats

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"dep_service/internal/domain"
	"dep_service/pkg/detector"
)

// Glyph-level redaction of a content stream, for the redaction boxes chosen in
// the preview and for the terms to remove. Each shown glyph is placed in user space with the full text state
// (CTM, text matrix, font size, character and word spacing, horizontal scaling,
// rise, real glyph widths), so glyphs under a box are found whatever way the
// producer split the text into operators and fonts. Redaction terms are matched
// across operators, ignoring whitespace. Removed glyphs are cut out of the
// strings and replaced by TJ offsets of the same width, so the remaining text
// keeps its place and nothing of the removed text stays in the text layer.

type pdfTokKind int

const (
	tokNum pdfTokKind = iota
	tokName
	tokStr
	tokHex
	tokArr
	tokOp
	tokOther
)

type pdfTok struct {
	kind  pdfTokKind
	start int
	end   int
	num   float64
	str   []byte // decoded bytes of a string
	arr   []pdfTok
	text  string // operator or name
}

type pdfLexer struct {
	data []byte
	pos  int
}

func (lx *pdfLexer) skipSpace() {
	for lx.pos < len(lx.data) {
		b := lx.data[lx.pos]
		if isWhitespace(b) {
			lx.pos++
			continue
		}
		if b == '%' {
			for lx.pos < len(lx.data) && lx.data[lx.pos] != '\n' && lx.data[lx.pos] != '\r' {
				lx.pos++
			}
			continue
		}
		return
	}
}

// next returns the next token, or false at the end of the data.
func (lx *pdfLexer) next() (pdfTok, bool) {
	lx.skipSpace()
	if lx.pos >= len(lx.data) {
		return pdfTok{}, false
	}
	d := lx.data
	start := lx.pos
	switch b := d[start]; {
	case b == '(':
		_, dec, next := parseLiteralString(d, start)
		lx.pos = next
		return pdfTok{kind: tokStr, start: start, end: next, str: append([]byte(nil), dec...)}, true
	case b == '<' && start+1 < len(d) && d[start+1] == '<':
		lx.pos += 2
		return pdfTok{kind: tokOther, start: start, end: lx.pos, text: "<<"}, true
	case b == '>' && start+1 < len(d) && d[start+1] == '>':
		lx.pos += 2
		return pdfTok{kind: tokOther, start: start, end: lx.pos, text: ">>"}, true
	case b == '<':
		_, dec, next := parseHexString(d, start)
		lx.pos = next
		return pdfTok{kind: tokHex, start: start, end: next, str: dec}, true
	case b == '[':
		lx.pos++
		var elems []pdfTok
		for {
			lx.skipSpace()
			if lx.pos >= len(d) {
				break
			}
			if d[lx.pos] == ']' {
				lx.pos++
				break
			}
			t, ok := lx.next()
			if !ok {
				break
			}
			elems = append(elems, t)
		}
		return pdfTok{kind: tokArr, start: start, end: lx.pos, arr: elems}, true
	case b == ']' || b == ')' || b == '>' || b == '{' || b == '}':
		lx.pos++
		return pdfTok{kind: tokOther, start: start, end: lx.pos}, true
	case b == '/':
		lx.pos++
		for lx.pos < len(d) && !isWhitespace(d[lx.pos]) && !isPDFDelimiter(d[lx.pos]) {
			lx.pos++
		}
		return pdfTok{kind: tokName, start: start, end: lx.pos, text: string(d[start+1 : lx.pos])}, true
	}
	for lx.pos < len(d) && !isWhitespace(d[lx.pos]) && !isPDFDelimiter(d[lx.pos]) {
		lx.pos++
	}
	word := string(d[start:lx.pos])
	if v, err := strconv.ParseFloat(word, 64); err == nil {
		return pdfTok{kind: tokNum, start: start, end: lx.pos, num: v}, true
	}
	switch word {
	case "true", "false", "null":
		return pdfTok{kind: tokOther, start: start, end: lx.pos, text: word}, true
	}
	return pdfTok{kind: tokOp, start: start, end: lx.pos, text: word}, true
}

// skipInlineImage moves past the binary data that follows an ID operator.
func (lx *pdfLexer) skipInlineImage() {
	d := lx.data
	if lx.pos < len(d) && isWhitespace(d[lx.pos]) {
		lx.pos++
	}
	for i := lx.pos; i+1 < len(d); i++ {
		if d[i] == 'E' && d[i+1] == 'I' && i > 0 && isWhitespace(d[i-1]) && (i+2 == len(d) || isWhitespace(d[i+2]) || isPDFDelimiter(d[i+2])) {
			lx.pos = i
			return
		}
	}
	lx.pos = len(d)
}

type pdfMatrix [6]float64

var identityMatrix = pdfMatrix{1, 0, 0, 1, 0, 0}

// mul returns m × n (m applied first).
func (m pdfMatrix) mul(n pdfMatrix) pdfMatrix {
	return pdfMatrix{
		m[0]*n[0] + m[1]*n[2],
		m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2],
		m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4],
		m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

func (m pdfMatrix) apply(x, y float64) (float64, float64) {
	return x*m[0] + y*m[2] + m[4], x*m[1] + y*m[3] + m[5]
}

type pdfRect struct{ minX, minY, maxX, maxY float64 }

func (r pdfRect) center() (float64, float64) {
	return (r.minX + r.maxX) / 2, (r.minY + r.maxY) / 2
}

func (r pdfRect) union(o pdfRect) pdfRect {
	return pdfRect{math.Min(r.minX, o.minX), math.Min(r.minY, o.minY), math.Max(r.maxX, o.maxX), math.Max(r.maxY, o.maxY)}
}

// pointInBoxes reports whether (x, y) lies in one of boxes, with tol points of slack.
func pointInBoxes(x, y, tol float64, boxes []domain.PDFRedactionBox) bool {
	for _, b := range boxes {
		bx, bw := b.X, b.Width
		if bw < 0 {
			bx, bw = bx+bw, -bw
		}
		by, bh := b.Y, b.Height
		if bh < 0 {
			by, bh = by+bh, -bh
		}
		if x >= bx-tol && x <= bx+bw+tol && y >= by-tol && y <= by+bh+tol {
			return true
		}
	}
	return false
}

// pdfStreamCtx is what interpreting one content stream needs.
type pdfStreamCtx struct {
	fonts    map[string]int // font resource name → font object
	fontSet  *pdfFontSet
	fallback map[string]*pdfCMap // ToUnicode by font name, as the extractor reads it
	ctm      pdfMatrix           // CTM at the start of the stream (identity unless a test says otherwise)
	toPage   pdfMatrix           // maps the stream's space to page space, where the boxes are
}

// pdfPlacement is one "/Name Do" of a content stream.
type pdfPlacement struct {
	name       string
	ctm        pdfMatrix // CTM at the operator, in the stream's space
	start, end int       // span of the name operand
}

// pdfEdit replaces data[start:end] with text.
type pdfEdit struct {
	start, end int
	text       []byte
}

// pdfShowGlyph is one character code shown by a text-showing operator.
type pdfShowGlyph struct {
	op          int // index into the stream's show operations
	elem        int // index of the string within the operator's operands
	bStart      int // byte range in the decoded string
	bEnd        int
	text        string
	comp        float64 // TJ offset that replaces the glyph's advance
	box         pdfRect // user space
	breakBefore bool
}

// pdfShowOp is a text-showing operator with its operands.
type pdfShowOp struct {
	start int // span of operands and operator in the stream
	end   int
	op    string
	elems []pdfTok // Tj: the string; TJ: array elements; ' and ": the string
	pre   []byte   // operators to emit before the TJ that replaces ' and "
}

type pdfTextState struct {
	ctm      pdfMatrix
	font     *pdfFont
	fontName string
	size     float64
	tc       float64
	tw       float64
	th       float64
	tl       float64
	rise     float64
}

// pdfCode is one code of a string with its text and width.
type pdfCode struct {
	start, end int
	text       string
	width      float64 // 1/1000 em
	space      bool    // single-byte code 32: word spacing applies
}

// splitShowString splits the decoded bytes of a shown string into codes.
func splitShowString(b []byte, isHex bool, f *pdfFont, fontName string, fallback map[string]*pdfCMap, defCMap *pdfCMap) []pdfCode {
	var cm *pdfCMap
	if f != nil {
		cm = f.cmap
	}
	if cm == nil {
		cm = fallback[fontName]
	}
	if cm == nil && f == nil && isHex {
		cm = defCMap
	}
	hasMap := cm != nil && len(cm.mapping) > 0

	codeLen := 0
	switch {
	case f != nil && f.composite:
		codeLen = 2
		if hasMap && cm.codeBytes > 0 {
			codeLen = cm.codeBytes
		}
	case hasMap && f != nil:
		codeLen = 1
	case hasMap:
		codeLen = cm.codeBytes
		if codeLen <= 0 {
			codeLen = 2
		}
	case isHex && f == nil:
		codeLen = 2
	}

	var codes []pdfCode
	if codeLen > 0 {
		for i := 0; i < len(b); i += codeLen {
			if i+codeLen > len(b) {
				codes = append(codes, pdfCode{start: i, end: len(b)})
				break
			}
			var code uint32
			for k := 0; k < codeLen; k++ {
				code = code<<8 | uint32(b[i+k])
			}
			text := ""
			if hasMap {
				if s, ok := cm.mapping[code]; ok {
					text = s
				} else if code == 3 || code == 32 {
					text = " "
				} else if codeLen == 1 && code >= 0x20 && code < 0x7f {
					text = string(rune(code))
				}
			} else if codeLen == 2 {
				text = string(utf16.Decode([]uint16{uint16(code)}))
			}
			codes = append(codes, pdfCode{start: i, end: i + codeLen, text: text, width: f.width(code), space: codeLen == 1 && code == 32})
		}
		return codes
	}

	// Simple font without a ToUnicode map: read the bytes as the extractor does.
	byteWidth := func(s, e int) float64 {
		w := 0.0
		for k := s; k < e; k++ {
			w += f.width(uint32(b[k]))
		}
		return w
	}
	switch {
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		codes = append(codes, pdfCode{start: 0, end: 2, width: byteWidth(0, 2)})
		for i := 2; i < len(b); i += 2 {
			e := min(i+2, len(b))
			text := ""
			if e-i == 2 {
				text = string(utf16.Decode([]uint16{uint16(b[i])<<8 | uint16(b[i+1])}))
			}
			codes = append(codes, pdfCode{start: i, end: e, text: text, width: byteWidth(i, e)})
		}
	case utf8.Valid(b):
		for i := 0; i < len(b); {
			r, n := utf8.DecodeRune(b[i:])
			codes = append(codes, pdfCode{start: i, end: i + n, text: string(r), width: byteWidth(i, i+n), space: n == 1 && b[i] == ' '})
			i += n
		}
	default:
		for i := range b {
			r := charmap.Windows1251.DecodeByte(b[i])
			codes = append(codes, pdfCode{start: i, end: i + 1, text: string(r), width: byteWidth(i, i+1), space: b[i] == ' '})
		}
	}
	return codes
}

// pdfStreamPlan is what redacting one content stream decides before it is
// rewritten: the glyphs to remove, the rectangles to black out and the forms
// it draws.
type pdfStreamPlan struct {
	ops        []pdfShowOp
	glyphs     []pdfShowGlyph
	wipe       []bool
	rects      []BoundingBox // in the stream's space
	placements []pdfPlacement
}

// planStreamGlyphs decides what to remove from a content stream: the glyphs
// whose centre lies in one of boxes and the glyphs that spell one of terms,
// unless such an occurrence lies in one of keep (occurrences the user left
// visible). With detect, the values the detector finds in the stream's text
// are terms too. Removed text that no box covers gets a rectangle.
func planStreamGlyphs(data []byte, sc *pdfStreamCtx, boxes, keep []domain.PDFRedactionBox, terms []string, detect bool, disabled map[string]bool, personIdx *detector.PersonIndex) pdfStreamPlan {
	ops, glyphs, placements := collectShowGlyphs(data, sc)
	plan := pdfStreamPlan{ops: ops, glyphs: glyphs, placements: placements, wipe: make([]bool, len(glyphs))}
	if len(glyphs) == 0 {
		return plan
	}
	if detect {
		terms = append(append([]string(nil), terms...), detectGlyphTerms(glyphs, disabled, personIdx)...)
	}

	wipe := plan.wipe
	inBox := make([]bool, len(glyphs))
	inKeep := make([]bool, len(glyphs))
	for i, g := range glyphs {
		cx, cy := sc.toPage.apply(g.box.center())
		inBox[i] = pointInBoxes(cx, cy, 1, boxes)
		inKeep[i] = pointInBoxes(cx, cy, 1, keep)
		if inBox[i] {
			wipe[i] = true
		}
	}

	// A glyph gets one black box however many terms spell it (a value passed
	// as a term and found by the detector, or one term inside another).
	blacked := make([]bool, len(glyphs))
	for _, run := range findTermRuns(glyphs, terms) {
		kept, covered := false, true
		for _, gi := range run {
			if inKeep[gi] && !inBox[gi] {
				kept = true
			}
			if !inBox[gi] && !blacked[gi] {
				covered = false
			}
		}
		if kept {
			continue
		}
		for _, gi := range run {
			wipe[gi] = true
		}
		if !covered {
			plan.rects = append(plan.rects, runRects(glyphs, run)...)
			for _, gi := range run {
				blacked[gi] = true
			}
		}
	}
	return plan
}

func glyphsToLineText(glyphs []pdfShowGlyph) string {
	var sb strings.Builder
	var lastY, lastH float64
	for i, g := range glyphs {
		_, cy := g.box.center()
		h := g.box.maxY - g.box.minY
		switch {
		case i > 0 && math.Abs(cy-lastY) > math.Max(h, lastH)/2:
			sb.WriteByte('\n')
		case i > 0 && g.breakBefore:
			sb.WriteByte(' ')
		}
		sb.WriteString(g.text)
		lastY, lastH = cy, h
	}
	return sb.String()
}

// detectGlyphTerms runs the PII detector over the text the glyphs show, one
// line per text line, and returns the values it finds.
func detectGlyphTerms(glyphs []pdfShowGlyph, disabled map[string]bool, personIdx *detector.PersonIndex) []string {
	text := glyphsToLineText(glyphs)
	if text == "" {
		return nil
	}
	if disabled != nil && disabled["CARD"] {
		disabled[string(detector.EntityCard)] = true
	}
	var terms []string
	for _, m := range detector.FindTextMatchesInContext(text, disabled, personIdx) {
		terms = append(terms, m.Value)
	}
	return terms
}

// collectShowGlyphs interprets a content stream and returns its text-showing
// operators, every glyph they show, placed in the stream's user space, and the
// XObjects it draws.
func collectShowGlyphs(data []byte, sc *pdfStreamCtx) ([]pdfShowOp, []pdfShowGlyph, []pdfPlacement) {
	fonts, fontSet, fallback := sc.fonts, sc.fontSet, sc.fallback
	var ops []pdfShowOp
	var glyphs []pdfShowGlyph
	var placements []pdfPlacement

	gs := pdfTextState{ctm: sc.ctm, size: 1, th: 1}
	var stack []pdfTextState
	tm, tlm := identityMatrix, identityMatrix
	newLine := true

	moveLine := func(tx, ty float64) {
		tlm = pdfMatrix{1, 0, 0, 1, tx, ty}.mul(tlm)
		tm = tlm
		newLine = true
	}

	show := func(opIdx int, elems []pdfTok) {
		for ei, el := range elems {
			if el.kind == tokNum {
				adj := -el.num / 1000 * gs.size * gs.th
				tm = pdfMatrix{1, 0, 0, 1, adj, 0}.mul(tm)
				if el.num < -200 {
					newLine = true
				}
				continue
			}
			if el.kind != tokStr && el.kind != tokHex {
				continue
			}
			for _, c := range splitShowString(el.str, el.kind == tokHex, gs.font, gs.fontName, fallback, fontSet.defaultCMap) {
				w0 := c.width / 1000
				trm := pdfMatrix{gs.size * gs.th, 0, 0, gs.size, 0, gs.rise}.mul(tm).mul(gs.ctm)
				bw := w0
				if bw <= 0 {
					bw = 0.5
				}
				var box pdfRect
				for k, pt := range [4][2]float64{{0, -0.2}, {bw, -0.2}, {0, 0.8}, {bw, 0.8}} {
					x, y := trm.apply(pt[0], pt[1])
					if k == 0 {
						box = pdfRect{x, y, x, y}
					} else {
						box = box.union(pdfRect{x, y, x, y})
					}
				}
				spacing := gs.tc
				if c.space {
					spacing += gs.tw
				}
				comp := -c.width
				if gs.size != 0 {
					comp -= spacing * 1000 / gs.size
				}
				glyphs = append(glyphs, pdfShowGlyph{
					op: opIdx, elem: ei, bStart: c.start, bEnd: c.end, text: c.text,
					comp: comp, box: box, breakBefore: newLine,
				})
				newLine = false
				tx := (w0*gs.size + spacing) * gs.th
				tm = pdfMatrix{1, 0, 0, 1, tx, 0}.mul(tm)
			}
		}
	}

	lx := &pdfLexer{data: data}
	var operands []pdfTok
	for {
		tok, ok := lx.next()
		if !ok {
			break
		}
		if tok.kind != tokOp {
			operands = append(operands, tok)
			continue
		}
		num := func(i int) float64 {
			if i < len(operands) && operands[i].kind == tokNum {
				return operands[i].num
			}
			return 0
		}
		last := func(n int) []float64 {
			vals := make([]float64, n)
			if len(operands) < n {
				return vals
			}
			for i := 0; i < n; i++ {
				vals[i] = num(len(operands) - n + i)
			}
			return vals
		}
		opStart := tok.start
		if len(operands) > 0 {
			opStart = operands[0].start
		}

		switch tok.text {
		case "q":
			stack = append(stack, gs)
		case "Q":
			if len(stack) > 0 {
				gs = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
		case "cm":
			v := last(6)
			gs.ctm = pdfMatrix{v[0], v[1], v[2], v[3], v[4], v[5]}.mul(gs.ctm)
		case "BT":
			tm, tlm = identityMatrix, identityMatrix
			newLine = true
		case "ET":
			newLine = true
		case "Tf":
			if len(operands) >= 2 && operands[len(operands)-2].kind == tokName {
				gs.fontName = operands[len(operands)-2].text
				gs.font = nil
				if id, ok := fonts[gs.fontName]; ok {
					gs.font = fontSet.font(id)
				}
			}
			gs.size = last(1)[0]
		case "Tc":
			gs.tc = last(1)[0]
		case "Tw":
			gs.tw = last(1)[0]
		case "Tz":
			gs.th = last(1)[0] / 100
		case "TL":
			gs.tl = last(1)[0]
		case "Ts":
			gs.rise = last(1)[0]
		case "Td":
			v := last(2)
			moveLine(v[0], v[1])
		case "TD":
			v := last(2)
			gs.tl = -v[1]
			moveLine(v[0], v[1])
		case "Tm":
			v := last(6)
			tlm = pdfMatrix{v[0], v[1], v[2], v[3], v[4], v[5]}
			tm = tlm
			newLine = true
		case "T*":
			moveLine(0, -gs.tl)
		case "Tj", "TJ", "'", "\"":
			if len(operands) == 0 {
				break
			}
			arg := operands[len(operands)-1]
			so := pdfShowOp{start: opStart, end: tok.end, op: tok.text}
			switch tok.text {
			case "TJ":
				if arg.kind != tokArr {
					break
				}
				so.elems = arg.arr
			case "\"":
				v := last(3)
				gs.tw, gs.tc = v[0], v[1]
				so.pre = []byte(formatPDFNum(v[0]) + " Tw " + formatPDFNum(v[1]) + " Tc T* ")
				moveLine(0, -gs.tl)
				so.elems = []pdfTok{arg}
			case "'":
				so.pre = []byte("T* ")
				moveLine(0, -gs.tl)
				so.elems = []pdfTok{arg}
			default:
				so.elems = []pdfTok{arg}
			}
			if so.elems == nil {
				break
			}
			ops = append(ops, so)
			show(len(ops)-1, so.elems)
		case "Do":
			if len(operands) > 0 && operands[len(operands)-1].kind == tokName {
				n := operands[len(operands)-1]
				placements = append(placements, pdfPlacement{name: n.text, ctm: gs.ctm, start: n.start, end: n.end})
			}
		case "ID":
			lx.skipInlineImage()
		}
		operands = operands[:0]
	}

	return ops, glyphs, placements
}

// findTermRuns finds the terms in the text shown by glyphs, ignoring
// whitespace and the operator and font boundaries. A match must not start or
// end inside a word. Each run lists the glyphs that spell one occurrence.
func findTermRuns(glyphs []pdfShowGlyph, terms []string) [][]int {
	var norm []rune
	var owner []int
	var brk []bool
	pending := true
	for gi, g := range glyphs {
		if g.breakBefore {
			pending = true
		}
		for _, r := range g.text {
			if unicode.IsSpace(r) || r == ' ' {
				pending = true
				continue
			}
			norm = append(norm, r)
			owner = append(owner, gi)
			brk = append(brk, pending)
			pending = false
		}
	}
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

	var runs [][]int
	for _, term := range terms {
		var t []rune
		for _, r := range term {
			if !unicode.IsSpace(r) && r != ' ' {
				t = append(t, r)
			}
		}
		if len(t) < 2 {
			continue
		}
		for s := 0; s+len(t) <= len(norm); s++ {
			match := true
			for k := range t {
				if norm[s+k] != t[k] {
					match = false
					break
				}
			}
			if !match {
				continue
			}
			e := s + len(t)
			if s > 0 && !brk[s] && isWord(norm[s-1]) && isWord(norm[s]) {
				continue
			}
			if e < len(norm) && !brk[e] && isWord(norm[e-1]) && isWord(norm[e]) {
				continue
			}
			var run []int
			for k := s; k < e; k++ {
				if len(run) == 0 || run[len(run)-1] != owner[k] {
					run = append(run, owner[k])
				}
			}
			runs = append(runs, run)
		}
	}
	return runs
}

// runRects returns one rectangle per line of a run of glyphs.
func runRects(glyphs []pdfShowGlyph, run []int) []BoundingBox {
	var out []BoundingBox
	var cur pdfRect
	have := false
	flush := func() {
		if have {
			out = append(out, BoundingBox{X: cur.minX - 1, Y: cur.minY - 1, W: cur.maxX - cur.minX + 2, H: cur.maxY - cur.minY + 2})
		}
	}
	for _, gi := range run {
		b := glyphs[gi].box
		if have {
			_, cy := cur.center()
			_, gy := b.center()
			if math.Abs(cy-gy) <= (b.maxY-b.minY)/2 {
				cur = cur.union(b)
				continue
			}
			flush()
		}
		cur, have = b, true
	}
	flush()
	return out
}

// rewriteShowOps rewrites the text-showing operators that lose glyphs as TJ
// arrays in which every removed glyph becomes an offset of its width, and
// applies the other edits (renamed XObjects), which must not overlap them.
func rewriteShowOps(data []byte, ops []pdfShowOp, glyphs []pdfShowGlyph, wipe []bool, edits []pdfEdit) []byte {
	byOp := make(map[int][]int)
	changed := make(map[int]bool)
	for i, g := range glyphs {
		byOp[g.op] = append(byOp[g.op], i)
		if wipe[i] {
			changed[g.op] = true
		}
	}
	if len(changed) == 0 && len(edits) == 0 {
		return data
	}
	for oi, so := range ops {
		if changed[oi] {
			edits = append(edits, pdfEdit{start: so.start, end: so.end, text: rewriteShowOp(so, byOp[oi], glyphs, wipe)})
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })

	var out bytes.Buffer
	pos := 0
	for _, e := range edits {
		if e.start < pos {
			continue
		}
		out.Write(data[pos:e.start])
		out.Write(e.text)
		pos = e.end
	}
	out.Write(data[pos:])
	return out.Bytes()
}

// rewriteShowOp writes one text-showing operator as a TJ array without the
// removed glyphs gl.
func rewriteShowOp(so pdfShowOp, gl []int, glyphs []pdfShowGlyph, wipe []bool) []byte {
	var out bytes.Buffer
	out.Write(so.pre)
	out.WriteByte('[')
	gk := 0
	offset := 0.0
	var kept []byte
	keptHex := false
	flushKept := func() {
		if len(kept) > 0 {
			writePDFString(&out, kept, keptHex)
			kept = kept[:0]
		}
	}
	flushOffset := func() {
		if offset != 0 {
			flushKept()
			out.WriteString(" " + formatPDFNum(offset) + " ")
			offset = 0
		}
	}
	for ei, el := range so.elems {
		switch el.kind {
		case tokNum:
			flushKept()
			offset += el.num
		case tokStr, tokHex:
			flushKept()
			keptHex = el.kind == tokHex
			for gk < len(gl) && glyphs[gl[gk]].elem == ei {
				g := glyphs[gl[gk]]
				if wipe[gl[gk]] {
					flushKept()
					offset += g.comp
				} else {
					flushOffset()
					kept = append(kept, el.str[g.bStart:g.bEnd]...)
				}
				gk++
			}
			flushKept()
		}
	}
	flushOffset()
	flushKept()
	out.WriteString("] TJ")
	return out.Bytes()
}

// writePDFString writes b as a hex string or as an escaped literal string.
func writePDFString(out *bytes.Buffer, b []byte, asHex bool) {
	if asHex {
		out.WriteByte('<')
		out.WriteString(strings.ToUpper(hex.EncodeToString(b)))
		out.WriteByte('>')
		return
	}
	out.WriteByte('(')
	for _, c := range b {
		switch {
		case c == '(' || c == ')' || c == '\\':
			out.WriteByte('\\')
			out.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(out, "\\%03o", c)
		default:
			out.WriteByte(c)
		}
	}
	out.WriteByte(')')
}

func formatPDFNum(v float64) string {
	s := strconv.FormatFloat(v, 'f', 3, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}
