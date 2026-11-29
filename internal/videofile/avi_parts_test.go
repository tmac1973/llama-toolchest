package videofile

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(name string) string { return filepath.Join("testdata", name) }

// readParts parses an AVI the writer made, for checks.
func readParts(t *testing.T, path string) (*mjpegAVI, Info) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	st, _ := f.Stat()
	info, err := Probe(f, st.Size())
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	v, err := parseMJPEGAVI(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	v.f = f
	return v, info
}

func frameBytes(t *testing.T, v *mjpegAVI, i int) []byte {
	t.Helper()
	b := make([]byte, v.frames[i].size)
	if _, err := v.f.ReadAt(b, v.frames[i].off); err != nil {
		t.Fatal(err)
	}
	return b
}

func samplesF32(t *testing.T, v *mjpegAVI, from, n int64) []float32 {
	t.Helper()
	b, err := v.audio.read(v.f, from, n)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func TestWriteAVIPartsCopy(t *testing.T) {
	for _, name := range []string{"mjpeg-pcm-64x48-8f.avi", "mjpeg-f32-64x48-8f.avi"} {
		t.Run(name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "out.avi")
			if err := WriteAVIParts(dst, []AVIPart{{fixture(name), 0, 8}}, true, 0); err != nil {
				t.Fatal(err)
			}
			src, _ := readParts(t, fixture(name))
			got, info := readParts(t, dst)
			if info.Frames != 8 || !info.HasAudio || info.Width != 64 || info.Height != 48 || info.FPSNum != 16 || info.FPSDen != 1 {
				t.Errorf("info = %+v", info)
			}
			for i := range 8 {
				if !bytes.Equal(frameBytes(t, got, i), frameBytes(t, src, i)) {
					t.Fatalf("frame %d differs", i)
				}
			}
			want := min(src.audio.samples(), sampleAt(8, src.audio.rate, 16, 1))
			if got.audio.samples() != want {
				t.Errorf("audio samples = %d, want %d", got.audio.samples(), want)
			}
			a, _ := src.audio.read(src.f, 0, want)
			b, _ := got.audio.read(got.f, 0, want)
			if !bytes.Equal(a, b) {
				t.Error("audio differs")
			}
		})
	}
}

// The tail clip a continuing job loads: some frames, no audio, numbered
// from 0 (sd.cpp refuses gaps as dropped frames).
func TestWriteAVIPartsCut(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "tail.avi")
	if err := WriteAVIParts(dst, []AVIPart{{fixture("mjpeg-f32-64x48-8f.avi"), 5, 8}}, false, 0); err != nil {
		t.Fatal(err)
	}
	src, _ := readParts(t, fixture("mjpeg-f32-64x48-8f.avi"))
	got, info := readParts(t, dst)
	if info.Frames != 3 || info.HasAudio {
		t.Errorf("info = %+v", info)
	}
	for i := range 3 {
		if !bytes.Equal(frameBytes(t, got, i), frameBytes(t, src, 5+i)) {
			t.Fatalf("frame %d is not source frame %d", i, 5+i)
		}
	}
}

// A join: all of A, then B from frame 3 (its first 3 frames are the held
// part), with a crossfade into the audio B has just before frame 3.
func TestWriteAVIPartsJoin(t *testing.T) {
	name := fixture("mjpeg-f32-64x48-8f.avi")
	dst := filepath.Join(t.TempDir(), "joined.avi")
	fade := 20 * time.Millisecond
	if err := WriteAVIParts(dst, []AVIPart{{name, 0, 8}, {name, 3, 8}}, true, fade); err != nil {
		t.Fatal(err)
	}
	src, _ := readParts(t, name)
	got, info := readParts(t, dst)
	if info.Frames != 13 {
		t.Fatalf("frames = %d, want 13", info.Frames)
	}
	for i := range 5 {
		if !bytes.Equal(frameBytes(t, got, 8+i), frameBytes(t, src, 3+i)) {
			t.Fatalf("frame %d is not B's frame %d", 8+i, 3+i)
		}
	}
	rate := int64(src.audio.rate)
	aEnd := min(src.audio.samples(), sampleAt(8, int(rate), 16, 1))
	bFrom := sampleAt(3, int(rate), 16, 1)
	bEnd := min(src.audio.samples(), sampleAt(8, int(rate), 16, 1))
	n := int64(math.Round(fade.Seconds() * float64(rate)))
	if want := aEnd + (bEnd - bFrom); got.audio.samples() != want {
		t.Fatalf("audio samples = %d, want %d", got.audio.samples(), want)
	}
	ch := int64(src.audio.channels)
	// Before the fade: A as it is.
	if !equalF32(samplesF32(t, got, 0, aEnd-n), samplesF32(t, src, 0, aEnd-n)) {
		t.Error("audio before the fade is not A's")
	}
	// After the join: B from frame 3, as it is.
	if !equalF32(samplesF32(t, got, aEnd, bEnd-bFrom), samplesF32(t, src, bFrom, bEnd-bFrom)) {
		t.Error("audio after the join is not B's")
	}
	// The fade starts as A and ends near B's audio just before frame 3.
	mix := samplesF32(t, got, aEnd-n, n)
	a := samplesF32(t, src, aEnd-n, n)
	b := samplesF32(t, src, bFrom-n, n)
	if mix[0] != a[0] {
		t.Errorf("fade starts at %v, want A's %v", mix[0], a[0])
	}
	last := (n - 1) * ch
	w := float64(n-1) / float64(n)
	if want := float32(float64(a[last])*(1-w) + float64(b[last])*w); math.Abs(float64(mix[last]-want)) > 1e-6 {
		t.Errorf("fade ends at %v, want %v", mix[last], want)
	}
}

func TestWriteAVIPartsPCM16Join(t *testing.T) {
	name := fixture("mjpeg-pcm-64x48-8f.avi")
	dst := filepath.Join(t.TempDir(), "joined.avi")
	if err := WriteAVIParts(dst, []AVIPart{{name, 0, 8}, {name, 2, 8}}, true, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, info := readParts(t, dst); info.Frames != 14 || !info.HasAudio {
		t.Errorf("info = %+v", info)
	}
}

func TestWriteAVIPartsRefusals(t *testing.T) {
	dir := t.TempDir()
	pcm, f32 := fixture("mjpeg-pcm-64x48-8f.avi"), fixture("mjpeg-f32-64x48-8f.avi")
	cases := []struct {
		name  string
		parts []AVIPart
		audio bool
		msg   string
	}{
		{"no parts", nil, false, "no parts"},
		{"frames out of range", []AVIPart{{f32, 4, 9}}, false, "do not fit"},
		{"empty range", []AVIPart{{f32, 4, 4}}, false, "do not fit"},
		{"audio formats differ", []AVIPart{{pcm, 0, 8}, {f32, 0, 8}}, true, "another format"},
		{"not MJPEG", []AVIPart{{fixture("vp8-key-64x48-9f.webm"), 0, 1}}, false, ""},
		{"AAC audio", []AVIPart{{fixture("mjpeg-aac.avi"), 0, 4}}, true, "PCM or 32-bit float"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dst := filepath.Join(dir, "out.avi")
			err := WriteAVIParts(dst, c.parts, c.audio, 20*time.Millisecond)
			if err == nil {
				t.Fatal("wrote the file; want an error")
			}
			if !strings.Contains(err.Error(), c.msg) {
				t.Errorf("err = %v, want it to mention %q", err, c.msg)
			}
			if _, err := os.Stat(dst); err == nil {
				t.Error("a failed write left the file")
			}
		})
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func equalF32(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
