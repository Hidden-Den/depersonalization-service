package formats

import (
	"bytes"
	"errors"
	"fmt"
	"io"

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

func detectTXTEncoding(sample []byte) (txtEncoding, error) {
	if len(sample) == 0 {
		return txtEncUTF8, nil
	}
	if bytes.HasPrefix(sample, []byte{0x00, 0x00, 0xFE, 0xFF}) ||
		bytes.HasPrefix(sample, []byte{0xFF, 0xFE, 0x00, 0x00}) {
		return txtEncUTF8, errUnknownTXTEncoding
	}
	if bytes.HasPrefix(sample, UTF8BOM) {
		if !IsValidUTF8Buffer(sample[len(UTF8BOM):]) {
			return txtEncUTF8, errUnknownTXTEncoding
		}
		return txtEncUTF8BOM, nil
	}
	if bytes.HasPrefix(sample, []byte{0xFF, 0xFE}) {
		return txtEncUTF16LE, nil
	}
	if bytes.HasPrefix(sample, []byte{0xFE, 0xFF}) {
		return txtEncUTF16BE, nil
	}

	hasNonASCII := false
	for _, b := range sample {
		if b == 0x00 || (b < 0x20 && b != '\n' && b != '\r' && b != '\t' && b != '\f' && b != '\v') {
			return txtEncUTF8, errUnknownTXTEncoding
		}
		if b >= 0x80 {
			hasNonASCII = true
		}
	}

	if !hasNonASCII || IsValidUTF8Buffer(sample) {
		return txtEncUTF8, nil
	}

	// Validate Windows-1251 plausibility: byte 0x98 is undefined in CP1251.
	hasCyrillicOrPunct := false
	for _, b := range sample {
		if b == 0x98 {
			return txtEncUTF8, errUnknownTXTEncoding
		}
		if b >= 0xC0 || b == 0xA8 || b == 0xB8 || (b >= 0x80 && b <= 0xBF) {
			hasCyrillicOrPunct = true
		}
	}
	if !hasCyrillicOrPunct {
		return txtEncUTF8, errUnknownTXTEncoding
	}

	return txtEncWindows1251, nil
}

func wrapTXTDecoder(r io.Reader, enc txtEncoding) (io.Reader, error) {
	switch enc {
	case txtEncUTF8:
		return r, nil
	case txtEncUTF8BOM:
		var bom [3]byte
		if _, err := io.ReadFull(r, bom[:]); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, err
		}
		return r, nil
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
	enc      txtEncoding
	rs       io.ReadSeeker
	startPos int64
	buffered []byte
}

func newTXTStreamSource(r io.Reader) (*txtStreamSource, error) {
	if r == nil {
		return nil, errors.New("reader cannot be nil")
	}
	if rs, ok := r.(io.ReadSeeker); ok {
		startPos, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			buf := make([]byte, 65536)
			n, readErr := io.ReadFull(rs, buf)
			if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
				return nil, fmt.Errorf("error probing text encoding: %w", readErr)
			}
			enc, encErr := detectTXTEncoding(buf[:n])
			if encErr != nil {
				return nil, encErr
			}
			if _, seekErr := rs.Seek(startPos, io.SeekStart); seekErr != nil {
				return nil, fmt.Errorf("error rewinding text stream: %w", seekErr)
			}
			return &txtStreamSource{
				enc:      enc,
				rs:       rs,
				startPos: startPos,
			}, nil
		}
	}

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, io.LimitReader(r, maxTXTIndexBufferBytes+1)); err != nil {
		return nil, fmt.Errorf("error buffering text stream: %w", err)
	}
	data := buf.Bytes()
	if int64(len(data)) > maxTXTIndexBufferBytes {
		return nil, fmt.Errorf("non-seekable text stream exceeds %d-byte limit", maxTXTIndexBufferBytes)
	}
	probeLen := len(data)
	if probeLen > 65536 {
		probeLen = 65536
	}
	enc, encErr := detectTXTEncoding(data[:probeLen])
	if encErr != nil {
		return nil, encErr
	}
	return &txtStreamSource{
		enc:      enc,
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
	return wrapTXTDecoder(bytes.NewReader(s.buffered), s.enc)
}
