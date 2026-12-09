package formats

import (
	"bytes"
	"io"
	"math/rand/v2"
	"testing"
)

func TestAsyncReader_CopiesStreamAndStopsEarly(t *testing.T) {
	src := make([]byte, 5*asyncReadChunk+12345)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range src {
		src[i] = byte(r.IntN(256))
	}
	a := newAsyncReader(io.NopCloser(bytes.NewReader(src)))
	got, err := io.ReadAll(oneByteReader{a}) // small reads exercise block recycling
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, src) {
		t.Fatal("async reader changed the stream")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}

	// Closing before the end must not hang.
	b := newAsyncReader(io.NopCloser(bytes.NewReader(src)))
	if _, err := b.Read(make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
}
