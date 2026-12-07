package formats

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

type txtEncoding int

const (
	txtEncUTF8 txtEncoding = iota
	txtEncUTF8BOM
	txtEncUTF16LE
	txtEncUTF16BE
	txtEncWindows1251
)

var errUnknownTXTEncoding = errors.New("не удалось определить кодировку текстового файла (поддерживаются UTF-8, UTF-16 с BOM и Windows-1251)")

func isValidUTF8Probe(sample []byte, reachedEOF bool) bool {
	if reachedEOF {
		return utf8.Valid(sample)
	}
	return IsValidUTF8Buffer(sample)
}

func detectTXTEncoding(sample []byte, reachedEOF bool) (txtEncoding, bool, error) {
	if len(sample) == 0 {
		return txtEncUTF8, false, nil
	}
	if bytes.HasPrefix(sample, []byte{0x00, 0x00, 0xFE, 0xFF}) ||
		bytes.HasPrefix(sample, []byte{0xFF, 0xFE, 0x00, 0x00}) {
		return txtEncUTF8, false, errUnknownTXTEncoding
	}
	if bytes.HasPrefix(sample, UTF8BOM) {
		if !isValidUTF8Probe(sample[len(UTF8BOM):], reachedEOF) {
			return txtEncUTF8, false, errUnknownTXTEncoding
		}
		return txtEncUTF8BOM, true, nil
	}
	if bytes.HasPrefix(sample, []byte{0xFF, 0xFE}) {
		return txtEncUTF16LE, true, nil
	}
	if bytes.HasPrefix(sample, []byte{0xFE, 0xFF}) {
		return txtEncUTF16BE, true, nil
	}

	hasNonASCII := false
	for _, b := range sample {
		if b == 0x00 || (b < 0x20 && b != '\n' && b != '\r' && b != '\t' && b != '\f' && b != '\v') {
			return txtEncUTF8, false, errUnknownTXTEncoding
		}
		if b >= 0x80 {
			hasNonASCII = true
		}
	}

	if !hasNonASCII {
		return txtEncUTF8, false, nil
	}
	if isValidUTF8Probe(sample, reachedEOF) {
		return txtEncUTF8, true, nil
	}

	// Validate Windows-1251 plausibility: byte 0x98 is undefined in CP1251.
	hasCyrillicOrPunct := false
	for _, b := range sample {
		if b == 0x98 {
			return txtEncUTF8, false, errUnknownTXTEncoding
		}
		if b >= 0xC0 || b == 0xA8 || b == 0xB8 || (b >= 0x80 && b <= 0xBF) {
			hasCyrillicOrPunct = true
		}
	}
	if !hasCyrillicOrPunct {
		return txtEncUTF8, false, errUnknownTXTEncoding
	}

	return txtEncWindows1251, true, nil
}

// utf8ValidatingReader verifies that the entire underlying UTF-8 stream contains valid UTF-8,
// keeping validated bytes separate from any 1..3-byte incomplete trailing rune.
type utf8ValidatingReader struct {
	r        io.Reader
	validBuf []byte
	rawTail  []byte
	eof      bool
}

func (u *utf8ValidatingReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(u.validBuf) == 0 {
		if u.eof {
			if len(u.rawTail) > 0 && !utf8.Valid(u.rawTail) {
				return 0, errUnknownTXTEncoding
			}
			return 0, io.EOF
		}

		readSize := len(p)
		if readSize < 64 {
			readSize = 64
		}
		tmp := make([]byte, readSize)
		n, err := u.r.Read(tmp)
		if err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if errors.Is(err, io.EOF) {
			u.eof = true
		}

		combined := make([]byte, len(u.rawTail)+n)
		copy(combined, u.rawTail)
		copy(combined[len(u.rawTail):], tmp[:n])
		u.rawTail = nil

		if len(combined) == 0 {
			continue
		}

		if u.eof {
			if !utf8.Valid(combined) {
				return 0, errUnknownTXTEncoding
			}
			u.validBuf = combined
			break
		}

		validLen := len(combined)
		if !utf8.Valid(combined) {
			found := false
			for trim := 1; trim <= 3 && trim <= len(combined); trim++ {
				if utf8.Valid(combined[:len(combined)-trim]) {
					validLen = len(combined) - trim
					u.rawTail = append(u.rawTail[:0], combined[validLen:]...)
					found = true
					break
				}
			}
			if !found {
				return 0, errUnknownTXTEncoding
			}
		}
		if validLen > 0 {
			u.validBuf = combined[:validLen]
		}
	}

	copied := copy(p, u.validBuf)
	u.validBuf = u.validBuf[copied:]
	if len(u.validBuf) == 0 && len(u.rawTail) == 0 && u.eof {
		return copied, io.EOF
	}
	return copied, nil
}

func wrapTXTDecoder(r io.Reader, enc txtEncoding) (io.Reader, error) {
	switch enc {
	case txtEncUTF8:
		return &utf8ValidatingReader{r: r}, nil
	case txtEncUTF8BOM:
		var bom [3]byte
		if _, err := io.ReadFull(r, bom[:]); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, err
		}
		return &utf8ValidatingReader{r: r}, nil
	case txtEncUTF16LE:
		return transform.NewReader(r, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder()), nil
	case txtEncUTF16BE:
		return transform.NewReader(r, unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewDecoder()), nil
	case txtEncWindows1251:
		return transform.NewReader(r, charmap.Windows1251.NewDecoder()), nil
	default:
		return nil, errUnknownTXTEncoding
	}
}

type txtStreamSource struct {
	enc        txtEncoding
	rs         io.ReadSeeker
	startPos   int64
	buffered   []byte
	streamOnly io.Reader
}

func newTXTStreamSourceWithMode(r io.Reader, needRewind bool) (*txtStreamSource, error) {
	if r == nil {
		return nil, errors.New("reader cannot be nil")
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		startPos, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			buf := make([]byte, 65536)
			var finalEnc txtEncoding
			for {
				n, readErr := io.ReadFull(rs, buf)
				if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
					return nil, fmt.Errorf("error probing text encoding: %w", readErr)
				}
				reachedEOF := errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF)
				enc, decided, encErr := detectTXTEncoding(buf[:n], reachedEOF)
				if encErr != nil {
					return nil, encErr
				}
				finalEnc = enc
				if decided || reachedEOF {
					break
				}
			}
			if _, seekErr := rs.Seek(startPos, io.SeekStart); seekErr != nil {
				return nil, fmt.Errorf("error rewinding text stream: %w", seekErr)
			}
			return &txtStreamSource{
				enc:      finalEnc,
				rs:       rs,
				startPos: startPos,
			}, nil
		}
	}

	if !needRewind {
		br := bufio.NewReaderSize(r, 65536)
		peekBytes, peekErr := br.Peek(65536)
		if peekErr != nil && !errors.Is(peekErr, io.EOF) && !errors.Is(peekErr, bufio.ErrBufferFull) {
			return nil, fmt.Errorf("error probing text encoding: %w", peekErr)
		}
		reachedEOF := errors.Is(peekErr, io.EOF)
		enc, _, encErr := detectTXTEncoding(peekBytes, reachedEOF)
		if encErr != nil {
			return nil, encErr
		}
		return &txtStreamSource{
			enc:        enc,
			streamOnly: br,
		}, nil
	}

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, io.LimitReader(r, maxTXTIndexBufferBytes+1)); err != nil {
		return nil, fmt.Errorf("error buffering text stream: %w", err)
	}
	data := buf.Bytes()
	if int64(len(data)) > maxTXTIndexBufferBytes {
		return nil, fmt.Errorf("non-seekable text stream exceeds %d-byte limit", maxTXTIndexBufferBytes)
	}
	var finalEnc txtEncoding
	for off := 0; off < len(data); off += 65536 {
		end := off + 65536
		reachedEOF := end >= len(data)
		if reachedEOF {
			end = len(data)
		}
		enc, decided, encErr := detectTXTEncoding(data[off:end], reachedEOF)
		if encErr != nil {
			return nil, encErr
		}
		finalEnc = enc
		if decided || reachedEOF {
			break
		}
	}
	return &txtStreamSource{
		enc:      finalEnc,
		buffered: data,
	}, nil
}

func (s *txtStreamSource) openReader() (io.Reader, error) {
	if s.rs != nil {
		if _, err := s.rs.Seek(s.startPos, io.SeekStart); err != nil {
			return nil, fmt.Errorf("error rewinding text stream: %w", err)
		}
		return wrapTXTDecoder(s.rs, s.enc)
	}
	if s.streamOnly != nil {
		return wrapTXTDecoder(s.streamOnly, s.enc)
	}
	return wrapTXTDecoder(bytes.NewReader(s.buffered), s.enc)
}
