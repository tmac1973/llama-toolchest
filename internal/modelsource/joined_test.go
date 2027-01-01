package modelsource

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

// The reader gives the files as one, for reads and seeks over their ends.
func TestJoinedReader(t *testing.T) {
	whole := []byte("one file of four parts, one of them empty")
	var files []io.ReadSeeker
	var sizes []int64
	for _, p := range [][]byte{whole[:3], whole[3:20], nil, whole[20:]} {
		files = append(files, bytes.NewReader(p))
		sizes = append(sizes, int64(len(p)))
	}
	if err := iotest.TestReader(NewJoinedReader(files, sizes), whole); err != nil {
		t.Error(err)
	}
}

// A file that ends before its size is not read as if it were complete.
func TestJoinedReaderShortFile(t *testing.T) {
	r := NewJoinedReader([]io.ReadSeeker{bytes.NewReader([]byte("ab")), bytes.NewReader([]byte("cd"))}, []int64{3, 2})
	if got, err := io.ReadAll(r); !errors.Is(err, io.ErrUnexpectedEOF) || string(got) != "ab" {
		t.Errorf("read %q, %v", got, err)
	}
}
