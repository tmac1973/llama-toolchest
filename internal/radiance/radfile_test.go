package radiance

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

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
