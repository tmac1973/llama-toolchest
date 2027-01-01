package modelsource

import (
	"errors"
	"fmt"
	"io"
)

// joinedReader reads files one after the other as if they were one file.
type joinedReader struct {
	files []io.ReadSeeker
	// ends are where each file ends in the whole.
	ends []int64
	pos  int64
}

// NewJoinedReader reads files as the one file that they make when they are
// put one after the other, such as a model that a repository has in parts.
// sizes are their lengths.
func NewJoinedReader(files []io.ReadSeeker, sizes []int64) io.ReadSeeker {
	r := &joinedReader{files: files}
	var end int64
	for _, n := range sizes {
		end += n
		r.ends = append(r.ends, end)
	}
	return r
}

func (r *joinedReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	var start int64
	for i, end := range r.ends {
		if r.pos >= end {
			start = end
			continue
		}
		if _, err := r.files[i].Seek(r.pos-start, io.SeekStart); err != nil {
			return 0, err
		}
		n, err := r.files[i].Read(p[:min(int64(len(p)), end-r.pos)])
		r.pos += int64(n)
		if errors.Is(err, io.EOF) {
			// The end of this file is not the end of the whole. One that
			// ends before its size is not the file it should be.
			err = nil
			if n == 0 {
				err = io.ErrUnexpectedEOF
			}
		}
		return n, err
	}
	return 0, io.EOF
}

func (r *joinedReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += r.pos
	case io.SeekEnd:
		if len(r.ends) > 0 {
			offset += r.ends[len(r.ends)-1]
		}
	default:
		return 0, fmt.Errorf("invalid whence %d", whence)
	}
	if offset < 0 {
		return 0, errors.New("negative seek position")
	}
	r.pos = offset
	return offset, nil
}
