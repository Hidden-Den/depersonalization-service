package formats

import (
	"io"
	"sync"
)

// readAheadBlock is the chunk size readAheadReaderAt fetches from the source.
const readAheadBlock = 1 << 20

// readAheadReaderAt serves small reads from one cached block of the source.
//
// archive/zip decompresses through a 4 KiB bufio.Reader over a SectionReader,
// so streaming a deflated entry straight from an *os.File costs one pread per
// 4 KiB of compressed data. Reading a 1 MiB block at a time makes the
// sequential scans of large archive entries mostly syscall-free.
type readAheadReaderAt struct {
	src  io.ReaderAt
	size int64

	mu    sync.Mutex
	buf   []byte
	start int64 // file offset of buf[0]
}

func newReadAheadReaderAt(src io.ReaderAt, size int64) *readAheadReaderAt {
	return &readAheadReaderAt{src: src, size: size}
}

func (r *readAheadReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if len(p) >= readAheadBlock {
		return r.src.ReadAt(p, off)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for n < len(p) {
		pos := off + int64(n)
		if pos >= r.size {
			return n, io.EOF
		}
		if pos < r.start || pos >= r.start+int64(len(r.buf)) {
			if err := r.fill(pos); err != nil {
				return n, err
			}
		}
		n += copy(p[n:], r.buf[pos-r.start:])
	}
	return n, nil
}

func (r *readAheadReaderAt) fill(pos int64) error {
	want := int64(readAheadBlock)
	if rest := r.size - pos; rest < want {
		want = rest
	}
	if cap(r.buf) < readAheadBlock {
		r.buf = make([]byte, readAheadBlock)
	}
	r.buf = r.buf[:want]
	m, err := r.src.ReadAt(r.buf, pos)
	r.buf = r.buf[:m]
	r.start = pos
	if m > 0 {
		return nil
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// readFullStream fills buf from r like io.ReadFull, but returns io.EOF only when
// r itself ended cleanly: an error of r, io.ErrUnexpectedEOF from a truncated
// deflate stream included, is passed on as is rather than turned into EOF.
func readFullStream(r io.Reader, buf []byte) (int, error) {
	n, empty := 0, 0
	for n < len(buf) {
		m, err := r.Read(buf[n:])
		n += m
		if err != nil {
			return n, err
		}
		if m > 0 {
			empty = 0
		} else if empty++; empty >= 100 {
			return n, io.ErrNoProgress
		}
	}
	return n, nil
}

// asyncReadChunk is the size of the blocks asyncReader reads ahead.
const asyncReadChunk = 1 << 20

// asyncReader reads from r on its own goroutine, a few blocks ahead of the
// consumer, so that decompression overlaps with parsing.
type asyncReader struct {
	rc    io.ReadCloser
	ch    chan asyncBlock
	free  chan []byte
	blk   []byte // the block cur is part of
	cur   []byte
	err   error
	stop  chan struct{}
	close sync.Once
}

type asyncBlock struct {
	data []byte
	err  error
}

func newAsyncReader(rc io.ReadCloser) *asyncReader {
	const depth = 4
	a := &asyncReader{
		rc:   rc,
		ch:   make(chan asyncBlock, depth),
		free: make(chan []byte, depth+2),
		stop: make(chan struct{}),
	}
	for range depth + 2 {
		a.free <- make([]byte, asyncReadChunk)
	}
	go a.fill()
	return a
}

func (a *asyncReader) fill() {
	defer close(a.ch)
	for {
		var buf []byte
		select {
		case buf = <-a.free:
		case <-a.stop:
			return
		}
		n, err := readFullStream(a.rc, buf)
		select {
		case a.ch <- asyncBlock{data: buf[:n], err: err}:
		case <-a.stop:
			return
		}
		if err != nil {
			return
		}
	}
}

func (a *asyncReader) Read(p []byte) (int, error) {
	for len(a.cur) == 0 {
		if a.err != nil {
			return 0, a.err
		}
		b, ok := <-a.ch
		if !ok {
			a.err = io.EOF
			return 0, io.EOF
		}
		a.blk, a.cur = b.data, b.data
		a.err = b.err
		if len(a.cur) == 0 && a.err == nil {
			continue
		}
	}
	n := copy(p, a.cur)
	a.cur = a.cur[n:]
	if len(a.cur) == 0 {
		select {
		case a.free <- a.blk[:cap(a.blk)]:
		default:
		}
		a.blk, a.cur = nil, nil
	}
	return n, nil
}

// Close stops the reading goroutine and closes the source.
func (a *asyncReader) Close() error {
	a.close.Do(func() { close(a.stop) })
	for range a.ch {
	}
	return a.rc.Close()
}
