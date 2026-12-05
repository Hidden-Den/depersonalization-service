package formats

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var errPDFStreamTooLarge = errors.New("pdf stream exceeds maximum decompressed size")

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
	std       *[256]uint16       // standard font without /Widths: widths by code under its encoding
	stdOther  float64            // its width for codes the encoding leaves out
	mono      bool               // Courier without /Widths: 600 everywhere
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
		if code < 256 && f.std[code] > 0 {
			return float64(f.std[code])
		}
		// A code the encoding leaves out (bytes of UTF-8 text written with a
		// standard font, say): the width of a lower-case letter.
		return f.stdOther
	}
	return 500
}

// Names of the standard 14 fonts and of the TrueType faces with the same
// metrics (Arial for Helvetica, Times New Roman for Times, Courier New), with
// the styles their names carry. Other faces of these families (Arial Narrow,
// Arial Black, Helvetica Neue) have other widths and are not matched.
var (
	reStdHelvetica = regexp.MustCompile(`^(?:Helvetica(?:-(Bold|Oblique|BoldOblique))?|Arial(?:MT)?(?:[-,](Bold|Italic|BoldItalic)(?:MT)?)?)$`)
	reStdTimes     = regexp.MustCompile(`^(?:Times-(Roman|Bold|Italic|BoldItalic)|TimesNewRoman(?:PS)?(?:MT)?(?:[-,](Bold|Italic|BoldItalic)(?:MT)?)?)$`)
	reStdCourier   = regexp.MustCompile(`^Courier(?:New)?(?:PS)?(?:MT)?(?:[-,](?:Bold|Oblique|Italic|BoldOblique|BoldItalic)(?:MT)?)?$`)
	reEncodingName = regexp.MustCompile(`/(?:Base)?Encoding\s*/([A-Za-z]+)`)
	reDifferences  = regexp.MustCompile(`(?s)/Differences\s*\[(.*?)\]`)
)

// standardFont returns the name of the standard 14 font whose metrics a
// /BaseFont uses ("" if none), and whether it is Courier.
func standardFont(base string) (string, bool) {
	if i := strings.IndexByte(base, '+'); i == 6 {
		base = base[i+1:]
	}
	if reStdCourier.MatchString(base) {
		return "", true
	}
	if m := reStdHelvetica.FindStringSubmatch(base); m != nil {
		if strings.HasPrefix(m[1]+m[2], "Bold") {
			return "Helvetica-Bold", false
		}
		return "Helvetica", false
	}
	if m := reStdTimes.FindStringSubmatch(base); m != nil {
		switch style := m[1] + m[2]; style {
		case "Bold", "Italic", "BoldItalic":
			return "Times-" + style, false
		}
		return "Times-Roman", false
	}
	if base == "Symbol" || base == "ZapfDingbats" {
		return base, false
	}
	return "", false
}

// stdWidthsByCode returns the widths by code of standard font name under the
// encoding of a font dictionary (its indirect /Encoding appended): the base
// encoding (StandardEncoding unless named) with /Differences applied. Symbol
// and ZapfDingbats keep their built-in encodings.
func stdWidthsByCode(name, fontDict string) (*[256]uint16, float64) {
	if w, ok := stdBuiltinWidths[name]; ok {
		return w, 500
	}
	glyphs := stdGlyphWidths[name]
	names := *pdfLatinEncodings["StandardEncoding"]
	if m := reEncodingName.FindStringSubmatch(fontDict); m != nil {
		if enc, ok := pdfLatinEncodings[m[1]]; ok {
			names = *enc
		}
	}
	if m := reDifferences.FindStringSubmatch(fontDict); m != nil {
		code := -1
		for _, tok := range strings.Fields(strings.ReplaceAll(m[1], "/", " /")) {
			if n, err := strconv.Atoi(tok); err == nil {
				code = n
				continue
			}
			if strings.HasPrefix(tok, "/") && code >= 0 && code < 256 {
				names[code] = tok[1:]
				code++
			}
		}
	}
	var widths [256]uint16
	for c, n := range names {
		widths[c] = glyphs[n]
	}
	return &widths, float64(glyphs["o"])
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
	fs, _ := newPDFFontSetChecked(objMap)
	return fs
}

func newPDFFontSetChecked(objMap map[int]*pdfObject) (*pdfFontSet, error) {
	cmaps, err := parseToUnicodeStreamsChecked(objMap)
	if err != nil {
		return nil, err
	}
	fs := &pdfFontSet{
		objMap: objMap,
		cmaps:  cmaps,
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
	return fs, nil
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
	cmaps, _ := parseToUnicodeStreamsChecked(objMap)
	return cmaps
}

func parseToUnicodeStreamsChecked(objMap map[int]*pdfObject) (map[int]*pdfCMap, error) {
	cmaps := make(map[int]*pdfCMap)
	for id, obj := range objMap {
		if !obj.HasStream || len(obj.StreamData) == 0 {
			continue
		}
		data, _, err := pdfInflateChecked(obj)
		if err != nil {
			return nil, err
		}
		if bytes.Contains(data, []byte("begincmap")) {
			cmaps[id] = parseCMapStream(data)
		}
	}
	return cmaps, nil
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
	data, ok, _ := pdfInflateChecked(obj)
	return data, ok
}

// pdfInflateChecked decodes a stream through its whole /Filter chain, returning
// errPDFStreamTooLarge if the raw or decoded data exceeds maxPDFStreamDecompressed.
func pdfInflateChecked(obj *pdfObject) ([]byte, bool, error) {
	if len(obj.StreamData) > maxPDFStreamDecompressed {
		return nil, false, errPDFStreamTooLarge
	}
	filters := pdfStreamFilters(obj.DictHeader)
	if len(filters) == 0 {
		if !obj.Compressed {
			return obj.StreamData, true, nil
		}
		filters = []string{"FlateDecode"}
	}
	if len(filters) > 1 && reDecodeParms.Match(obj.DictHeader) {
		// Parameters for one filter of a chain are not supported.
		return obj.StreamData, false, nil
	}
	data := obj.StreamData
	for _, f := range filters {
		var err error
		switch f {
		case "FlateDecode", "Fl":
			var zr io.ReadCloser
			if zr, err = zlib.NewReader(bytes.NewReader(data)); err == nil {
				data, err = io.ReadAll(io.LimitReader(zr, maxPDFStreamDecompressed+1))
				_ = zr.Close()
				if err == nil && len(data) > maxPDFStreamDecompressed {
					return nil, false, errPDFStreamTooLarge
				}
			}
		case "ASCII85Decode", "A85":
			data, err = decodeASCII85(data)
		case "ASCIIHexDecode", "AHx":
			data, err = decodeASCIIHex(data)
		default:
			return obj.StreamData, false, nil
		}
		if err != nil {
			if errors.Is(err, errPDFStreamTooLarge) {
				return nil, false, err
			}
			return obj.StreamData, false, nil
		}
	}
	return data, true, nil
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
	out, err := io.ReadAll(io.LimitReader(ascii85.NewDecoder(bytes.NewReader(s)), maxPDFStreamDecompressed+1))
	if err != nil {
		return nil, err
	}
	if len(out) > maxPDFStreamDecompressed {
		return nil, errPDFStreamTooLarge
	}
	return out, nil
}

func decodeASCIIHex(data []byte) ([]byte, error) {
	var clean []byte
	for _, c := range data {
		if c == '>' {
			break
		}
		if !unicode.IsSpace(rune(c)) {
			clean = append(clean, c)
			if len(clean) > maxPDFStreamDecompressed*2 {
				return nil, errPDFStreamTooLarge
			}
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
			var name string
			if name, f.mono = standardFont(m[1]); name != "" {
				f.std, f.stdOther = stdWidthsByCode(name, fs.encodingDict(d))
			}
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
