package radiance

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// A .rad file of another format version is an error with that version, which
// callers that do not ask for it see as any other header they cannot read.
func TestReadRadNeedVersion(t *testing.T) {
	for _, version := range []uint32{1, 3} {
		file := radiancetest.RadFileVersion(version)
		_, err := ReadRadNeed(bytes.NewReader(file))
		var ve *RadVersionError
		if !errors.As(err, &ve) || ve.Version != version || !errors.Is(err, ErrRadHeader) {
			t.Errorf("version %d: %v", version, err)
		}
	}
	// Another file has no version, whatever is in its place.
	var ve *RadVersionError
	if _, err := ReadRadNeed(bytes.NewReader(append([]byte("GGUF"), radiancetest.RadFileVersion(1)[4:]...))); errors.As(err, &ve) || !errors.Is(err, ErrRadHeader) {
		t.Errorf("a GGUF file: %v", err)
	}
}

func TestReadRadNeed(t *testing.T) {
	good := radiancetest.RadFile("mistrallarge5", "ktq")
	with := func(off int, v any) []byte {
		b := bytes.Clone(good)
		n, err := binary.Encode(b[off:], binary.LittleEndian, v)
		if err != nil || n == 0 {
			t.Fatal(err)
		}
		return b
	}
	for name, tc := range map[string]struct {
		file []byte
		want RadNeed
	}{
		"quantised":   {good, RadNeed{"mistrallarge5", "ktq"}},
		"unquantised": {radiancetest.RadFile("qwen4exp", ""), RadNeed{"qwen4exp", ""}},
		// The rest cannot be read.
		"other file":              {with(0, uint32(0x46554747)), RadNeed{}},
		"other version":           {with(4, uint32(3)), RadNeed{}},
		"no architecture":         {radiancetest.RadFile("", "ktq"), RadNeed{}},
		"offset past the strings": {with(16, uint64(1<<20)), RadNeed{}},
		"offset that overflows":   {with(32, uint64(1<<64-8)), RadNeed{}},
		"strings past the end":    {with(56, uint64(1<<40)), RadNeed{}},
		"strings that overflow":   {with(56, uint64(1<<64-8)), RadNeed{}},
		"cut off":                 {good[:100], RadNeed{}},
		"short":                   {good[:20], RadNeed{}},
		"empty":                   {nil, RadNeed{}},
		"string without an end":   {bytes.TrimRight(good, "\x00"), RadNeed{}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := ReadRadNeed(bytes.NewReader(tc.file))
			if got != tc.want || (tc.want == RadNeed{}) != errors.Is(err, ErrRadHeader) {
				t.Errorf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}
