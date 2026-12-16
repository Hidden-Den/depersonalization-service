package formats

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"hash/crc32"
	"io"
	"math"
	"sync/atomic"

	"dep_service/pkg/workload"
)

// parallelDeflateChunk is the size of the pieces compressed independently.
const parallelDeflateChunk = 2 << 20

type deflatedChunk struct {
	raw  []byte
	comp []byte
	err  error
}

// parallelDeflateWriter writes one zip entry, compressing it on several goroutines:
// chunks are deflated independently (flushed, not closed, except the last) and
// concatenated in order, which forms one valid deflate stream, as in writeSheet.
type parallelDeflateWriter struct {
	fh   *zip.FileHeader
	buf  []byte
	sent chan chan deflatedChunk
	done chan error
	err  error
	// failed is set by drain on the first output error, so Write stops early.
	failed atomic.Pointer[error]
}

// createParallelDeflate adds the entry name to zw and returns its writer. Close
// must be called before the next entry is created.
func createParallelDeflate(zw *zip.Writer, name string) (*parallelDeflateWriter, error) {
	// CreateRaw leaves the versions at 0; state 2.0 (deflate) as Create does.
	fh := &zip.FileHeader{Name: name, Method: zip.Deflate, Flags: 0x8,
		CreatorVersion: zipVersion20, ReaderVersion: zipVersion20}
	raw, err := zw.CreateRaw(fh)
	if err != nil {
		return nil, err
	}
	w := &parallelDeflateWriter{
		fh:   fh,
		buf:  make([]byte, 0, parallelDeflateChunk),
		sent: make(chan chan deflatedChunk, workload.Workers()),
		done: make(chan error, 1),
	}
	go w.drain(w.sent, raw)
	return w, nil
}

// drain writes the compressed chunks in order and keeps the checksum and sizes.
func (w *parallelDeflateWriter) drain(sent <-chan chan deflatedChunk, out io.Writer) {
	sum := crc32.NewIEEE()
	var err error
	for ch := range sent {
		c := <-ch
		if err != nil {
			continue
		}
		if err = c.err; err == nil {
			_, _ = sum.Write(c.raw)
			w.fh.UncompressedSize64 += uint64(len(c.raw))
			w.fh.CompressedSize64 += uint64(len(c.comp))
			_, err = out.Write(c.comp)
		}
		if err != nil {
			w.failed.Store(&err)
		}
	}
	w.fh.CRC32 = sum.Sum32()
	w.done <- err
}

func (w *parallelDeflateWriter) submit(data []byte, last bool) {
	ch := make(chan deflatedChunk, 1)
	w.sent <- ch // blocks while workload.Workers() chunks are in flight
	go func() {
		var comp bytes.Buffer
		comp.Grow(len(data)/4 + 64)
		fw := xlsxDeflaters.Get().(*flate.Writer)
		defer xlsxDeflaters.Put(fw)
		fw.Reset(&comp)
		_, err := fw.Write(data)
		if err == nil {
			if last {
				err = fw.Close()
			} else {
				err = fw.Flush()
			}
		}
		ch <- deflatedChunk{raw: data, comp: comp.Bytes(), err: err}
	}()
}

func (w *parallelDeflateWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if e := w.failed.Load(); e != nil {
		return 0, *e
	}
	n := len(p)
	for len(p) > 0 {
		k := min(len(p), parallelDeflateChunk-len(w.buf))
		w.buf = append(w.buf, p[:k]...)
		p = p[k:]
		if len(w.buf) == parallelDeflateChunk {
			w.submit(w.buf, false)
			w.buf = make([]byte, 0, parallelDeflateChunk)
		}
	}
	return n, nil
}

// Close compresses the rest, waits for all chunks and completes the entry header.
func (w *parallelDeflateWriter) Close() error {
	if w.sent == nil {
		return w.err
	}
	w.submit(w.buf, true)
	w.buf = nil
	close(w.sent)
	w.sent = nil
	if err := <-w.done; err != nil {
		w.err = err
		return err
	}
	fh := w.fh
	fh.CompressedSize = uint32(min(fh.CompressedSize64, math.MaxUint32))
	fh.UncompressedSize = uint32(min(fh.UncompressedSize64, math.MaxUint32))
	if max(fh.CompressedSize64, fh.UncompressedSize64) > math.MaxUint32 {
		fh.ReaderVersion = zipVersion45
	}
	return nil
}

// abort stops the writer after a failure, waiting for its goroutines.
func (w *parallelDeflateWriter) abort(err error) error {
	if w.sent != nil {
		close(w.sent)
		w.sent = nil
		<-w.done
	}
	if w.err == nil {
		w.err = err
	}
	return err
}
