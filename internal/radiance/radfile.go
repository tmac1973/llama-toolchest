package radiance

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// RadNeed is what a .rad file needs from Radiance: a plugin for its
// architecture that reads its quantisation ("" for none).
type RadNeed struct{ Arch, Quant string }

func (n RadNeed) String() string {
	if n.Quant == "" {
		return n.Arch + " (unquantised)"
	}
	return n.Arch + " at " + n.Quant
}

// ErrRadHeader is ReadRadNeed's error for a file that is no .rad file, or
// one of a format that toolchest does not know.
var ErrRadHeader = errors.New("not a .rad header that llama-toolchest can read")

const (
	radMagic   = 0x31444152 // "RAD1"
	radVersion = 2
	// maxRadString is the longest architecture or quantisation name read.
	maxRadString = 128
)

// radHeader is the start of a .rad file: RadFileHeader in Radiance's
// core/abi, little-endian. The strings are offsets into the string blob.
type radHeader struct {
	Magic, Version           uint32
	FileBytes                uint64
	Arch, Name, Quant        uint64
	Recipe, Created          uint64
	StringsOff, StringsBytes uint64
}

// ReadRadNeed reads what the .rad file r needs from its header. It reads
// a few hundred bytes, whatever the size of the file.
func ReadRadNeed(r io.ReadSeeker) (RadNeed, error) {
	var h radHeader
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return RadNeed{}, err
	}
	if err := binary.Read(r, binary.LittleEndian, &h); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = ErrRadHeader
		}
		return RadNeed{}, err
	}
	if h.Magic != radMagic || h.Version != radVersion {
		return RadNeed{}, ErrRadHeader
	}
	var n RadNeed
	var err error
	if n.Arch, err = h.str(r, h.Arch); err != nil {
		return RadNeed{}, err
	}
	if n.Quant, err = h.str(r, h.Quant); err != nil {
		return RadNeed{}, err
	}
	if n.Arch == "" {
		return RadNeed{}, ErrRadHeader
	}
	return n, nil
}

// str reads the string at off in the string blob.
func (h radHeader) str(r io.ReadSeeker, off uint64) (string, error) {
	const maxOffset = 1 << 62 // the sum fits an int64
	if off >= h.StringsBytes || h.StringsOff >= maxOffset || off >= maxOffset {
		return "", ErrRadHeader
	}
	if _, err := r.Seek(int64(h.StringsOff+off), io.SeekStart); err != nil {
		return "", err
	}
	buf := make([]byte, min(maxRadString, h.StringsBytes-off))
	n, err := io.ReadFull(r, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	s, _, ok := bytes.Cut(buf[:n], []byte{0})
	if !ok {
		return "", ErrRadHeader
	}
	return string(s), nil
}

// modelNeed is what a model entry's file needs; ok is false when that is
// not known: a checkpoint folder, a file that is not there, or a header
// that toolchest cannot read.
func modelNeed(modelsDir, file string) (n RadNeed, ok bool) {
	if filepath.Ext(file) != ".rad" {
		return RadNeed{}, false
	}
	f, err := os.Open(filepath.Join(modelsDir, models.RadModelsDirName, filepath.FromSlash(file)))
	if err != nil {
		return RadNeed{}, false
	}
	defer f.Close()
	n, err = ReadRadNeed(f)
	return n, err == nil
}
