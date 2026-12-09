package formats

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// odsTokKind is the kind of token odsTokenizer returns.
type odsTokKind uint8

const (
	odsTokStart odsTokKind = iota + 1
	odsTokEnd
	odsTokText
)

// odsTokReadChunk is how much input the tokenizer reads at a time (a variable so
// tests can force the window to slide often).
var odsTokReadChunk = 256 << 10

const (
	// odsTokMaxToken bounds a single tag or text run, so a malformed file cannot
	// make the window grow without limit.
	odsTokMaxToken = 64 << 20
)

// odsTokenizer is a minimal, fast XML tokenizer for ODF content.xml. It reads the
// stream through a window that holds only the current token, plus the bytes from
// keep onwards when the caller rewrites the document as it goes.
//
// It understands start, end and self-closing tags, text, CDATA, comments,
// processing instructions and DOCTYPE. Namespace prefixes are not resolved;
// ODF files use the standard prefixes (table:, text:, office:).
type odsTokenizer struct {
	r    io.Reader
	buf  []byte
	base int // absolute offset of buf[0]
	pos  int // next unread byte, index into buf
	eof  bool
	// keep is the absolute offset of the first byte that must stay in the window,
	// or -1 when nothing needs to be kept.
	keep int

	// Current token. Byte slices point into buf and are valid until the next call.
	kind      odsTokKind
	prefix    []byte
	local     []byte
	attrs     []byte // raw attribute text of a start tag
	selfClose bool
	text      []byte // raw text (escaped unless cdata)
	cdata     bool
	start     int // absolute offset of the token's first byte
	end       int // absolute offset just past the token
}

func newODSTokenizer(r io.Reader) *odsTokenizer {
	return &odsTokenizer{r: r, buf: make([]byte, 0, odsTokReadChunk), keep: -1}
}

// newODSTokenizerBytes tokenizes data held in memory; offsets index into data.
func newODSTokenizerBytes(data []byte) *odsTokenizer {
	return &odsTokenizer{buf: data, eof: true, keep: -1}
}

// offset returns the absolute offset of the next unread byte.
func (t *odsTokenizer) offset() int { return t.base + t.pos }

// slice returns the bytes [from, to) of the stream. They must still be in the window.
func (t *odsTokenizer) slice(from, to int) []byte {
	return t.buf[from-t.base : to-t.base]
}

// fill reads more input, first dropping bytes no longer needed. It reports false at EOF.
func (t *odsTokenizer) fill() (bool, error) {
	if t.eof {
		return false, nil
	}
	drop := t.pos
	if t.keep >= 0 && t.keep-t.base < drop {
		drop = t.keep - t.base
	}
	if drop > 0 && drop >= len(t.buf)/2 {
		n := copy(t.buf, t.buf[drop:])
		t.buf = t.buf[:n]
		t.base += drop
		t.pos -= drop
	}
	if cap(t.buf)-len(t.buf) < odsTokReadChunk {
		if len(t.buf)-t.pos > odsTokMaxToken {
			return false, errors.New("xml token too large")
		}
		nb := make([]byte, len(t.buf), 2*cap(t.buf)+odsTokReadChunk)
		copy(nb, t.buf)
		t.buf = nb
	}
	n, err := io.ReadFull(t.r, t.buf[len(t.buf):cap(t.buf)])
	t.buf = t.buf[:len(t.buf)+n]
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		t.eof = true
		return n > 0, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// find returns the index (relative to pos) of sep at or after rel, reading more as needed.
func (t *odsTokenizer) find(rel int, sep []byte) (int, error) {
	for {
		if i := bytes.Index(t.buf[t.pos+rel:], sep); i >= 0 {
			return rel + i, nil
		}
		// Keep the tail that may hold the start of sep.
		rel = max(rel, len(t.buf)-t.pos-len(sep)+1)
		more, err := t.fill()
		if err != nil {
			return -1, err
		}
		if !more {
			return -1, io.ErrUnexpectedEOF
		}
	}
}

// findTagEnd returns the index (relative to pos) of the '>' closing the tag that
// starts at pos, skipping '>' inside quoted attribute values.
func (t *odsTokenizer) findTagEnd() (int, error) {
	rel := 1
	var quote byte
	for {
		b := t.buf[t.pos:]
		for ; rel < len(b); rel++ {
			c := b[rel]
			switch {
			case quote != 0:
				if c == quote {
					quote = 0
				}
			case c == '"' || c == '\'':
				quote = c
			case c == '>':
				return rel, nil
			}
		}
		more, err := t.fill()
		if err != nil {
			return -1, err
		}
		if !more {
			return -1, io.ErrUnexpectedEOF
		}
	}
}

// ensure makes at least n bytes from pos available, if the input has them.
func (t *odsTokenizer) ensure(n int) error {
	for len(t.buf)-t.pos < n {
		more, err := t.fill()
		if err != nil {
			return err
		}
		if !more {
			return nil
		}
	}
	return nil
}

var (
	odsCommentStart = []byte("<!--")
	odsCommentEnd   = []byte("-->")
	odsCDATAStart   = []byte("<![CDATA[")
	odsCDATAEnd     = []byte("]]>")
	odsPIEnd        = []byte("?>")
	odsLT           = []byte("<")
)

// next advances to the next token. It returns io.EOF at the end of the input.
func (t *odsTokenizer) next() error {
	for {
		if t.pos >= len(t.buf) {
			more, err := t.fill()
			if err != nil {
				return err
			}
			if !more {
				return io.EOF
			}
		}
		t.start = t.offset()
		t.cdata = false
		if t.buf[t.pos] != '<' {
			// Text up to the next '<' (or the end of the input).
			i, err := t.find(0, odsLT)
			if errors.Is(err, io.ErrUnexpectedEOF) {
				i, err = len(t.buf)-t.pos, nil
			}
			if err != nil {
				return err
			}
			t.kind = odsTokText
			t.text = t.buf[t.pos : t.pos+i]
			t.pos += i
			t.end = t.offset()
			return nil
		}
		if err := t.ensure(len(odsCDATAStart)); err != nil {
			return err
		}
		rest := t.buf[t.pos:]
		switch {
		case bytes.HasPrefix(rest, odsCommentStart):
			i, err := t.find(len(odsCommentStart), odsCommentEnd)
			if err != nil {
				return fmt.Errorf("unterminated comment: %w", err)
			}
			t.pos += i + len(odsCommentEnd)
			continue
		case bytes.HasPrefix(rest, odsCDATAStart):
			i, err := t.find(len(odsCDATAStart), odsCDATAEnd)
			if err != nil {
				return fmt.Errorf("unterminated CDATA: %w", err)
			}
			t.kind = odsTokText
			t.cdata = true
			t.text = t.buf[t.pos+len(odsCDATAStart) : t.pos+i]
			t.pos += i + len(odsCDATAEnd)
			t.end = t.offset()
			return nil
		case len(rest) > 1 && rest[1] == '?':
			i, err := t.find(2, odsPIEnd)
			if err != nil {
				return fmt.Errorf("unterminated processing instruction: %w", err)
			}
			t.pos += i + len(odsPIEnd)
			continue
		case len(rest) > 1 && rest[1] == '!':
			i, err := t.findTagEnd()
			if err != nil {
				return fmt.Errorf("unterminated declaration: %w", err)
			}
			t.pos += i + 1
			continue
		}
		i, err := t.findTagEnd()
		if err != nil {
			return fmt.Errorf("unterminated tag at offset %d: %w", t.start, err)
		}
		tag := t.buf[t.pos+1 : t.pos+i] // between '<' and '>'
		t.pos += i + 1
		t.end = t.offset()
		if len(tag) > 0 && tag[0] == '/' {
			t.kind = odsTokEnd
			t.setName(bytes.TrimSpace(tag[1:]))
			t.attrs, t.selfClose = nil, false
			return nil
		}
		t.kind = odsTokStart
		t.selfClose = len(tag) > 0 && tag[len(tag)-1] == '/'
		if t.selfClose {
			tag = tag[:len(tag)-1]
		}
		n := 0
		for n < len(tag) && !isXMLSpace(tag[n]) {
			n++
		}
		t.setName(tag[:n])
		t.attrs = tag[n:]
		return nil
	}
}

func (t *odsTokenizer) setName(name []byte) {
	if i := bytes.IndexByte(name, ':'); i >= 0 {
		t.prefix, t.local = name[:i], name[i+1:]
	} else {
		t.prefix, t.local = nil, name
	}
}

// is reports whether the current tag is vocab:local (any prefix containing vocab, or none).
func (t *odsTokenizer) is(vocab, local string) bool {
	return string(t.local) == local && (len(t.prefix) == 0 || bytes.Contains(t.prefix, []byte(vocab)))
}

// eachAttr calls fn with the prefix, local name and raw (escaped) value of every
// attribute of the current start tag.
func (t *odsTokenizer) eachAttr(fn func(prefix, local, raw []byte)) {
	a := t.attrs
	for {
		for len(a) > 0 && isXMLSpace(a[0]) {
			a = a[1:]
		}
		eq := bytes.IndexByte(a, '=')
		if eq < 0 {
			return
		}
		name := bytes.TrimSpace(a[:eq])
		a = a[eq+1:]
		for len(a) > 0 && isXMLSpace(a[0]) {
			a = a[1:]
		}
		if len(a) == 0 || (a[0] != '"' && a[0] != '\'') {
			return
		}
		q := a[0]
		end := bytes.IndexByte(a[1:], q)
		if end < 0 {
			return
		}
		val := a[1 : 1+end]
		a = a[2+end:]
		var prefix, local []byte
		if i := bytes.IndexByte(name, ':'); i >= 0 {
			prefix, local = name[:i], name[i+1:]
		} else {
			local = name
		}
		fn(prefix, local, val)
	}
}

// odsUnescape decodes XML character and entity references and normalizes line
// endings, as encoding/xml does for text and attribute values.
func odsUnescape(b []byte) string {
	if bytes.IndexByte(b, '&') < 0 && bytes.IndexByte(b, '\r') < 0 {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch c {
		case '\r':
			sb.WriteByte('\n')
			if i+1 < len(b) && b[i+1] == '\n' {
				i++
			}
			continue
		case '&':
			semi := bytes.IndexByte(b[i:], ';')
			if semi > 1 && semi <= 12 {
				if r, ok := odsEntity(b[i+1 : i+semi]); ok {
					if r < utf8.RuneSelf {
						sb.WriteByte(byte(r))
					} else {
						sb.WriteRune(r)
					}
					i += semi
					continue
				}
			}
		}
		sb.WriteByte(c)
	}
	return sb.String()
}

func odsEntity(name []byte) (rune, bool) {
	switch string(name) {
	case "amp":
		return '&', true
	case "lt":
		return '<', true
	case "gt":
		return '>', true
	case "quot":
		return '"', true
	case "apos":
		return '\'', true
	}
	if len(name) > 1 && name[0] == '#' {
		var n uint64
		var err error
		if name[1] == 'x' || name[1] == 'X' {
			n, err = strconv.ParseUint(string(name[2:]), 16, 32)
		} else {
			n, err = strconv.ParseUint(string(name[1:]), 10, 32)
		}
		if err == nil && utf8.ValidRune(rune(n)) {
			return rune(n), true
		}
	}
	return 0, false
}
