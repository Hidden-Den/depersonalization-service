package formats

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// pdfFont holds what the redactor needs about one font: how to split a
// string into character codes, what each code reads as and how wide it is.
type pdfFont struct {
	cmap      *pdfCMap
	composite bool // Type0: two-byte codes (Identity-H)
	firstChar int
	widths    []float64          // simple font: /Widths from /FirstChar, 1/1000 em
	cidWidths map[uint32]float64 // composite font: /W, 1/1000 em
	dw        float64            // composite font: /DW
	missing   float64            // simple font: /MissingWidth
	std       *stdFontMetrics    // standard font without /Widths
	stdWin    bool               // its /Encoding is WinAnsiEncoding
	mono      bool               // Courier without /Widths: 600 everywhere
}

// stdFontMetrics are the widths of a standard 14 font by code.
type stdFontMetrics struct {
	std [256]uint16 // StandardEncoding (the built-in encoding of Symbol and ZapfDingbats)
	win [256]uint16 // WinAnsiEncoding; empty for Symbol and ZapfDingbats
}

// width returns the advance of a code in 1/1000 em.
func (f *pdfFont) width(code uint32) float64 {
	if f == nil {
		return 500
	}
	if f.composite {
		if w, ok := f.cidWidths[code]; ok {
			return w
		}
		return f.dw
	}
	if i := int(code) - f.firstChar; i >= 0 && i < len(f.widths) {
		return f.widths[i]
	}
	if f.missing > 0 {
		return f.missing
	}
	if f.mono {
		return 600
	}
	if f.std != nil {
		table := &f.std.std
		if f.stdWin {
			table = &f.std.win
		}
		if code < 256 && table[code] > 0 {
			return float64(table[code])
		}
		// A code the encoding leaves out (bytes of UTF-8 text written with a
		// standard font, say): the width of a lower-case letter.
		return float64(f.std.std['o'])
	}
	return 500
}

var reEncodingWinAnsi = regexp.MustCompile(`/(Base)?Encoding\s*/WinAnsiEncoding\b`)

// standardFont returns the metrics of the standard 14 font a /BaseFont names,
// with a subset prefix or under its common TrueType name (Arial, Times New
// Roman), and whether it is Courier.
func standardFont(base string) (*stdFontMetrics, bool) {
	if i := strings.IndexByte(base, '+'); i == 6 {
		base = base[i+1:]
	}
	bold := strings.Contains(base, "Bold")
	italic := strings.Contains(base, "Italic") || strings.Contains(base, "Oblique")
	switch {
	case strings.HasPrefix(base, "Courier"):
		return nil, true
	case strings.HasPrefix(base, "Times"):
		name := "Times-Roman"
		switch {
		case bold && italic:
			name = "Times-BoldItalic"
		case bold:
			name = "Times-Bold"
		case italic:
			name = "Times-Italic"
		}
		return stdFontWidths[name], false
	case strings.HasPrefix(base, "Helvetica"), strings.HasPrefix(base, "Arial"):
		if bold {
			return stdFontWidths["Helvetica-Bold"], false
		}
		return stdFontWidths["Helvetica"], false
	case strings.HasPrefix(base, "Symbol"):
		return stdFontWidths["Symbol"], false
	case strings.HasPrefix(base, "ZapfDingbats"):
		return stdFontWidths["ZapfDingbats"], false
	}
	return nil, false
}

var (
	reFontResInline = regexp.MustCompile(`(?s)/Font\s*<<(.*?)>>`)
	reFontResRef    = regexp.MustCompile(`/Font\s+(\d+)\s+\d+\s+R`)
	reResourcesRef  = regexp.MustCompile(`/Resources\s+(\d+)\s+\d+\s+R`)
	reNameRef       = regexp.MustCompile(`/([^\s/<>\[\]()]+)\s+(\d+)\s+\d+\s+R`)
	reToUnicodeRef  = regexp.MustCompile(`/ToUnicode\s+(\d+)\s+\d+\s+R`)
	reSubtypeType0  = regexp.MustCompile(`/Subtype\s*/Type0\b`)
	reFirstChar     = regexp.MustCompile(`/FirstChar\s+(\d+)`)
	reDW            = regexp.MustCompile(`/DW\s+([\d.]+)`)
	reMissingWidth  = regexp.MustCompile(`/MissingWidth\s+([\d.]+)`)
	reFontDescRef   = regexp.MustCompile(`/FontDescriptor\s+(\d+)\s+\d+\s+R`)
	reFirstRef      = regexp.MustCompile(`(\d+)\s+\d+\s+R`)
	reBaseFont      = regexp.MustCompile(`/BaseFont\s*/([^\s/<>\[\]()]+)`)
)

// pdfFontSet resolves font resource names to fonts.
type pdfFontSet struct {
	objMap      map[int]*pdfObject
	cmaps       map[int]*pdfCMap
	defaultCMap *pdfCMap
	global      map[string]int
	byID        map[int]*pdfFont
}

func newPDFFontSet(objMap map[int]*pdfObject) *pdfFontSet {
	fs := &pdfFontSet{
		objMap: objMap,
		cmaps:  parseToUnicodeStreams(objMap),
		global: make(map[string]int),
		byID:   make(map[int]*pdfFont),
	}
	for _, cm := range fs.cmaps {
		fs.defaultCMap = cm
		break
	}
	// Last resort for a stream whose resources do not name its font: a name
	// that means one font throughout the document. Names that mean different
	// fonts in different places are left out rather than guessed.
	ambiguous := make(map[string]bool)
	for _, obj := range objMap {
		for name, id := range fs.fontNames(string(obj.DictHeader)) {
			if prev, ok := fs.global[name]; ok && prev != id {
				ambiguous[name] = true
			}
			fs.global[name] = id
		}
	}
	for name := range ambiguous {
		delete(fs.global, name)
	}
	return fs
}

var reEncodingRef = regexp.MustCompile(`/Encoding\s+(\d+)\s+\d+\s+R`)

// encodingDict returns a font dictionary with its indirect /Encoding
// dictionary appended.
func (fs *pdfFontSet) encodingDict(d string) string {
	if m := reEncodingRef.FindStringSubmatch(d); len(m) > 1 {
		id, _ := strconv.Atoi(m[1])
		if obj, ok := fs.objMap[id]; ok {
			return d + " " + string(obj.DictHeader)
		}
	}
	return d
}

// parseToUnicodeStreams parses every CMap stream, keyed by object ID.
func parseToUnicodeStreams(objMap map[int]*pdfObject) map[int]*pdfCMap {
	cmaps := make(map[int]*pdfCMap)
	for id, obj := range objMap {
		if !obj.HasStream || len(obj.StreamData) == 0 {
			continue
		}
		data := pdfStreamBytes(obj)
		if bytes.Contains(data, []byte("begincmap")) {
			cmaps[id] = parseCMapStream(data)
		}
	}
	return cmaps
}

// pdfStreamBytes returns the stream data of obj, inflated if it is compressed.
func pdfStreamBytes(obj *pdfObject) []byte {
	data, _ := pdfInflate(obj)
	return data
}

// pdfInflate decodes a stream through its whole /Filter chain (ASCIIHex,
// ASCII85, Flate); false means it could not be read and the raw data is
// returned.
func pdfInflate(obj *pdfObject) ([]byte, bool) {
	filters := pdfStreamFilters(obj.DictHeader)
	if len(filters) == 0 {
		if !obj.Compressed {
			return obj.StreamData, true
		}
		filters = []string{"FlateDecode"}
	}
	if len(filters) > 1 && reDecodeParms.Match(obj.DictHeader) {
		// Parameters for one filter of a chain are not supported.
		return obj.StreamData, false
	}
	data := obj.StreamData
	for _, f := range filters {
		var err error
		switch f {
		case "FlateDecode", "Fl":
			var zr io.ReadCloser
			if zr, err = zlib.NewReader(bytes.NewReader(data)); err == nil {
				data, err = io.ReadAll(zr)
				_ = zr.Close()
			}
		case "ASCII85Decode", "A85":
			data, err = decodeASCII85(data)
		case "ASCIIHexDecode", "AHx":
			data, err = decodeASCIIHex(data)
		default:
			return obj.StreamData, false
		}
		if err != nil {
			return obj.StreamData, false
		}
	}
	return data, true
}

var (
	reStreamFilter = regexp.MustCompile(`/Filter\s*(\[[^\]]*\]|/[A-Za-z0-9]+)`)
	reDecodeParms  = regexp.MustCompile(`/DecodeParms|/DP\b`)
	reFilterName   = regexp.MustCompile(`/([A-Za-z0-9]+)`)
)

// pdfStreamFilters returns the filter names of a stream dictionary in order.
func pdfStreamFilters(dict []byte) []string {
	m := reStreamFilter.FindSubmatch(dict)
	if m == nil {
		return nil
	}
	var names []string
	for _, n := range reFilterName.FindAllSubmatch(m[1], -1) {
		names = append(names, string(n[1]))
	}
	return names
}

// setFlateFilter makes a stream dictionary declare FlateDecode alone, for a
// stream decoded from another chain and written back compressed.
func setFlateFilter(dict []byte) []byte {
	if !reStreamFilter.Match(dict) {
		return dict
	}
	return reStreamFilter.ReplaceAll(dict, []byte("/Filter /FlateDecode"))
}

func decodeASCII85(data []byte) ([]byte, error) {
	s := bytes.TrimSpace(data)
	s = bytes.TrimPrefix(s, []byte("<~"))
	if i := bytes.Index(s, []byte("~>")); i >= 0 {
		s = s[:i]
	}
	out := make([]byte, 4*len(s)+4)
	n, _, err := ascii85.Decode(out, s, true)
	if err != nil {
		return nil, err
	}
	return out[:n], nil
}

func decodeASCIIHex(data []byte) ([]byte, error) {
	var clean []byte
	for _, c := range data {
		if c == '>' {
			break
		}
		if !unicode.IsSpace(rune(c)) {
			clean = append(clean, c)
		}
	}
	if len(clean)%2 == 1 {
		clean = append(clean, '0')
	}
	out := make([]byte, len(clean)/2)
	_, err := hex.Decode(out, clean)
	return out, err
}

// fontNames returns the font resource names a dictionary declares, following
// an indirect /Resources and an indirect /Font dictionary.
func (fs *pdfFontSet) fontNames(dict string) map[string]int {
	if m := reResourcesRef.FindStringSubmatch(dict); len(m) > 1 {
		id, _ := strconv.Atoi(m[1])
		if obj, ok := fs.objMap[id]; ok {
			dict += " " + string(obj.DictHeader)
		}
	}
	names := make(map[string]int)
	var lists []string
	for _, m := range reFontResInline.FindAllStringSubmatch(dict, -1) {
		lists = append(lists, m[1])
	}
	for _, m := range reFontResRef.FindAllStringSubmatch(dict, -1) {
		id, _ := strconv.Atoi(m[1])
		if obj, ok := fs.objMap[id]; ok {
			lists = append(lists, string(obj.DictHeader))
		}
	}
	for _, l := range lists {
		for _, m := range reNameRef.FindAllStringSubmatch(l, -1) {
			id, _ := strconv.Atoi(m[2])
			names[m[1]] = id
		}
	}
	return names
}

var (
	reXObjectInline = regexp.MustCompile(`(?s)/XObject\s*<<(.*?)>>`)
	reXObjectRef    = regexp.MustCompile(`/XObject\s+(\d+)\s+\d+\s+R`)
)

// xobjectDict finds the XObject dictionary of a page or form dictionary, held
// by object holder (the dictionary itself is owner): inline in its
// /Resources, in an indirect /Resources, or as an indirect /XObject. It
// returns the holder and the span of the dictionary's entries in the holder's
// header; false if there is none.
func (fs *pdfFontSet) xobjectDict(dict string, owner int) (holder int, start, end int, ok bool) {
	holder, res := owner, dict
	if m := reResourcesRef.FindStringSubmatch(dict); len(m) > 1 {
		id, _ := strconv.Atoi(m[1])
		obj, found := fs.objMap[id]
		if !found {
			return 0, 0, 0, false
		}
		holder, res = id, string(obj.DictHeader)
	}
	if m := reXObjectRef.FindStringSubmatch(res); len(m) > 1 {
		id, _ := strconv.Atoi(m[1])
		obj, found := fs.objMap[id]
		if !found {
			return 0, 0, 0, false
		}
		return id, 0, len(obj.DictHeader), true
	}
	if loc := reXObjectInline.FindStringSubmatchIndex(res); loc != nil {
		return holder, loc[2], loc[3], true
	}
	return 0, 0, 0, false
}

// xobjectNames returns the XObject resource names of a page or form dictionary.
func (fs *pdfFontSet) xobjectNames(dict string) map[string]int {
	names := make(map[string]int)
	holder, start, end, ok := fs.xobjectDict(dict, -1)
	if !ok {
		return names
	}
	src := dict
	if holder >= 0 {
		src = string(fs.objMap[holder].DictHeader)
	}
	for _, r := range reNameRef.FindAllStringSubmatch(src[start:end], -1) {
		id, _ := strconv.Atoi(r[2])
		names[r[1]] = id
	}
	return names
}

// fontsFor returns the font names visible to a content stream. dicts go from
// the outermost (the resources a page inherits or a form falls back on) to
// the stream's own, later ones overriding earlier ones. A name none of them
// declares falls back to the document-wide names that are not ambiguous.
func (fs *pdfFontSet) fontsFor(dicts ...string) map[string]int {
	res := make(map[string]int, len(fs.global))
	for k, v := range fs.global {
		res[k] = v
	}
	for _, d := range dicts {
		for k, v := range fs.fontNames(d) {
			res[k] = v
		}
	}
	return res
}

func (fs *pdfFontSet) font(id int) *pdfFont {
	if f, ok := fs.byID[id]; ok {
		return f
	}
	obj, ok := fs.objMap[id]
	if !ok {
		fs.byID[id] = nil
		return nil
	}
	d := string(obj.DictHeader)
	f := &pdfFont{dw: 1000}
	if m := reToUnicodeRef.FindStringSubmatch(d); len(m) > 1 {
		tid, _ := strconv.Atoi(m[1])
		f.cmap = fs.cmaps[tid]
	}
	if reSubtypeType0.MatchString(d) {
		f.composite = true
		if arr := fs.arrayValue(d, "DescendantFonts"); arr != "" {
			if m := reFirstRef.FindStringSubmatch(arr); len(m) > 1 {
				cid, _ := strconv.Atoi(m[1])
				if cObj, ok := fs.objMap[cid]; ok {
					cd := string(cObj.DictHeader)
					if m := reDW.FindStringSubmatch(cd); len(m) > 1 {
						f.dw, _ = strconv.ParseFloat(m[1], 64)
					}
					f.cidWidths = parseCIDWidths(fs.arrayValue(cd, "W"))
				}
			}
		}
	} else {
		if m := reFirstChar.FindStringSubmatch(d); len(m) > 1 {
			f.firstChar, _ = strconv.Atoi(m[1])
		}
		for _, tok := range strings.Fields(strings.Trim(fs.arrayValue(d, "Widths"), "[]")) {
			w, _ := strconv.ParseFloat(tok, 64)
			f.widths = append(f.widths, w)
		}
		if m := reBaseFont.FindStringSubmatch(d); len(m) > 1 {
			f.std, f.mono = standardFont(m[1])
			f.stdWin = f.std != nil && f.std.win['a'] > 0 && reEncodingWinAnsi.MatchString(fs.encodingDict(d))
		}
		if m := reFontDescRef.FindStringSubmatch(d); len(m) > 1 {
			did, _ := strconv.Atoi(m[1])
			if dObj, ok := fs.objMap[did]; ok {
				if m := reMissingWidth.FindStringSubmatch(string(dObj.DictHeader)); len(m) > 1 {
					f.missing, _ = strconv.ParseFloat(m[1], 64)
				}
			}
		}
	}
	fs.byID[id] = f
	return f
}

// arrayValue returns the array stored under /key, inline or indirect, brackets included.
func (fs *pdfFontSet) arrayValue(dict, key string) string {
	re := regexp.MustCompile(`/` + key + `\s*(\[|(\d+)\s+\d+\s+R)`)
	loc := re.FindStringSubmatchIndex(dict)
	if loc == nil {
		return ""
	}
	src := dict
	start := loc[2]
	if loc[4] >= 0 {
		id, _ := strconv.Atoi(dict[loc[4]:loc[5]])
		obj, ok := fs.objMap[id]
		if !ok {
			return ""
		}
		src = string(obj.DictHeader)
		start = strings.IndexByte(src, '[')
		if start < 0 {
			return ""
		}
	}
	depth := 0
	for i := start; i < len(src); i++ {
		switch src[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return src[start : i+1]
			}
		}
	}
	return src[start:]
}

// parseCIDWidths reads a CIDFont /W array: "c [w1 w2 ...]" and "cFirst cLast w".
func parseCIDWidths(arr string) map[uint32]float64 {
	widths := make(map[uint32]float64)
	if arr == "" {
		return widths
	}
	arr = strings.TrimSpace(arr)
	arr = strings.TrimSuffix(strings.TrimPrefix(arr, "["), "]")
	arr = strings.NewReplacer("[", " [ ", "]", " ] ").Replace(arr)
	toks := strings.Fields(arr)
	num := func(s string) (float64, bool) {
		v, err := strconv.ParseFloat(s, 64)
		return v, err == nil
	}
	for i := 0; i < len(toks); {
		c, ok := num(toks[i])
		if !ok {
			i++
			continue
		}
		if i+1 < len(toks) && toks[i+1] == "[" {
			j := i + 2
			code := uint32(c)
			for ; j < len(toks) && toks[j] != "]"; j++ {
				if w, ok := num(toks[j]); ok {
					widths[code] = w
					code++
				}
			}
			i = j + 1
			continue
		}
		if i+2 < len(toks) {
			last, ok1 := num(toks[i+1])
			w, ok2 := num(toks[i+2])
			if ok1 && ok2 && last >= c && last-c < 65536 {
				for code := uint32(c); code <= uint32(last); code++ {
					widths[code] = w
				}
			}
		}
		i += 3
	}
	return widths
}
