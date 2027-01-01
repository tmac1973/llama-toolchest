package radiance

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"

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

// PluginSet names the plugin set that is known to load such a file, "" when
// none is, as for a file that Radiance loads by itself.
func (n RadNeed) PluginSet() string {
	if slices.Contains(ktqQuants, n.Quant) {
		return KTQName
	}
	return ""
}

// partQuants are what files have as a quantisation that go with a model and
// are none of their own.
var partQuants = []string{"sidecar", "drafter"}

// Listed reports whether a PluginTable without n means that Radiance cannot
// load such a file as a model.
func (n RadNeed) Listed() bool {
	return n.Quant != fp8Quant && !slices.Contains(partQuants, n.Quant)
}

// ErrRadHeader is ReadRadNeed's error for a file that is no .rad file, or
// one of a format that toolchest does not know.
var ErrRadHeader = errors.New("not a .rad header that llama-toolchest can read")

// RadVersionError is ReadRadNeed's error for a .rad file of another format
// version than the one that Radiance 2 reads. It is an ErrRadHeader too.
type RadVersionError struct{ Version uint32 }

func (e *RadVersionError) Error() string {
	return fmt.Sprintf("a .rad file of format version %d, and Radiance 2 reads only version %d", e.Version, radVersion)
}

func (e *RadVersionError) Unwrap() error { return ErrRadHeader }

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

// readRadHeader reads the header of the .rad file r.
func readRadHeader(r io.ReadSeeker) (radHeader, error) {
	var h radHeader
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return radHeader{}, err
	}
	if err := binary.Read(r, binary.LittleEndian, &h); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = ErrRadHeader
		}
		return radHeader{}, err
	}
	if h.Magic != radMagic {
		return radHeader{}, ErrRadHeader
	}
	if h.Version != radVersion {
		return radHeader{}, &RadVersionError{h.Version}
	}
	return h, nil
}

// RadFileBytes reads the size of the whole .rad file from the header of r,
// which can be the first part of the file only. Its errors are those of
// ReadRadNeed.
func RadFileBytes(r io.ReadSeeker) (int64, error) {
	h, err := readRadHeader(r)
	if err != nil {
		return 0, err
	}
	if h.FileBytes > math.MaxInt64 {
		return 0, ErrRadHeader
	}
	return int64(h.FileBytes), nil
}

// ReadRadNeed reads what the .rad file r needs from its header. It reads
// a few hundred bytes, whatever the size of the file.
func ReadRadNeed(r io.ReadSeeker) (RadNeed, error) {
	h, err := readRadHeader(r)
	if err != nil {
		return RadNeed{}, err
	}
	var n RadNeed
	// The quantisation first: most files have it close to the header, and
	// the architecture megabytes further on. A remote file is then read in
	// two parts, not three.
	if n.Quant, err = h.str(r, h.Quant); err != nil {
		return RadNeed{}, err
	}
	if n.Arch, err = h.str(r, h.Arch); err != nil {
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

// ModelNeed is what a model entry's file needs; ok is false when that is
// not known: a checkpoint folder, a file that is not there, or a header
// that toolchest cannot read.
func ModelNeed(modelsDir, file string) (n RadNeed, ok bool) {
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
