package videofile

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"
)

// Writing AVI from parts of other AVI files, for video continuation
// (issue #740): the short tail clip a continuing job loads, the joined
// video so far, and a job's new part alone. The inputs are MJPEG AVI files
// as stable-diffusion.cpp's video::save writes them, with PCM or float
// audio. MJPEG frames are independent JPEG images, so frames are copied
// as they are, with no decoding; only the audio around a join is mixed.

// AVIPart is frames [From, To) of an MJPEG AVI file, with the audio for
// the same time.
type AVIPart struct {
	Path     string
	From, To int
}

// span is a chunk's payload in a file.
type span struct{ off, size int64 }

// mjpegAVI is a parsed MJPEG AVI: its first video stream and its first
// audio stream, if any.
type mjpegAVI struct {
	f              *os.File
	width, height  int
	fpsNum, fpsDen int
	vidStrf        []byte // the video stream's strf payload, copied to the output
	frames         []span
	audio          *aviAudio
	audioStrf      []byte
}

type aviAudio struct {
	enc, channels, rate, bits, block int
	chunks                           []span
	starts                           []int64 // byte offset of each chunk within the stream
	bytes                            int64
}

func (a *aviAudio) samples() int64 { return a.bytes / int64(a.block) }

// sameFormat says whether two audio streams can be joined.
func (a *aviAudio) sameFormat(b *aviAudio) bool {
	return a.enc == b.enc && a.channels == b.channels && a.rate == b.rate && a.bits == b.bits
}

// read reads samples [from, from+n) of the audio stream.
func (a *aviAudio) read(r io.ReaderAt, from, n int64) ([]byte, error) {
	out := make([]byte, n*int64(a.block))
	pos, end := from*int64(a.block), (from+n)*int64(a.block)
	if from < 0 || end > a.bytes {
		return nil, fmt.Errorf("audio samples %d..%d are outside the stream (%d)", from, from+n, a.samples())
	}
	for i, c := range a.chunks {
		start := a.starts[i]
		if start+c.size <= pos || start >= end {
			continue
		}
		lo, hi := max(pos, start), min(end, start+c.size)
		if _, err := r.ReadAt(out[lo-pos:hi-pos], c.off+(lo-start)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// openMJPEGAVI parses an MJPEG AVI for copying. The caller closes f.
func openMJPEGAVI(path string) (*mjpegAVI, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	v, err := parseMJPEGAVI(f, st.Size())
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	v.f = f
	return v, nil
}

func parseMJPEGAVI(r io.ReaderAt, size int64) (*mjpegAVI, error) {
	if _, err := Probe(io.NewSectionReader(r, 0, size), size); err != nil {
		return nil, err
	}
	a := &aviReader{src: &src{r: r, size: size}}
	v := &mjpegAVI{}
	vIndex, aIndex := -1, -1
	end := size
	for pos := int64(12); pos < end; {
		c, err := a.chunk(pos, end)
		if err != nil {
			return nil, err
		}
		if c.id == "LIST" {
			typ, err := a.listType(c)
			if err != nil {
				return nil, err
			}
			switch typ {
			case "hdrl":
				if vIndex, aIndex, err = v.header(a, c.data+4, c.data+c.size); err != nil {
					return nil, err
				}
			case "movi":
				if err := v.movi(a, c.data+4, c.data+c.size, vIndex, aIndex, 0); err != nil {
					return nil, err
				}
			}
		}
		pos = c.next
	}
	if vIndex < 0 || len(v.frames) == 0 {
		return nil, codecErr("the AVI file has no MJPEG video")
	}
	return v, nil
}

// header reads hdrl's streams: the first MJPEG video stream and the first
// PCM or float audio stream.
func (v *mjpegAVI) header(a *aviReader, start, end int64) (vIndex, aIndex int, err error) {
	vIndex, aIndex = -1, -1
	index := 0
	for pos := start; pos < end; {
		c, err := a.chunk(pos, end)
		if err != nil {
			return -1, -1, err
		}
		if c.id == "LIST" {
			typ, err := a.listType(c)
			if err != nil {
				return -1, -1, err
			}
			if typ == "strl" {
				var strh, strf []byte
				for p := c.data + 4; p < c.data+c.size; {
					s, err := a.chunk(p, c.data+c.size)
					if err != nil {
						return -1, -1, err
					}
					switch {
					case s.id == "strh" && s.size >= 56:
						if strh, err = a.at(s.data, 56); err != nil {
							return -1, -1, err
						}
					case s.id == "strf" && s.size >= 16 && s.size <= 4096:
						if strf, err = a.at(s.data, int(s.size)); err != nil {
							return -1, -1, err
						}
					}
					p = s.next
				}
				switch {
				case strh == nil || strf == nil:
				case string(strh[:4]) == "vids" && vIndex < 0:
					if len(strf) < 40 || (string(strf[16:20]) != "MJPG" && string(strf[16:20]) != "mjpg") {
						return -1, -1, codecErr("the AVI video is not MJPEG")
					}
					vIndex = index
					v.vidStrf = strf
					v.width = int(le32(strf[4:]))
					v.height = int(int32(le32(strf[8:])))
					if v.height < 0 {
						v.height = -v.height
					}
					v.fpsNum, v.fpsDen = reduce(int(le32(strh[24:])), int(le32(strh[20:])))
				case string(strh[:4]) == "auds" && aIndex < 0:
					au := &aviAudio{enc: le16(strf), channels: le16(strf[2:]), rate: int(le32(strf[4:])),
						block: le16(strf[12:]), bits: le16(strf[14:])}
					if !(au.enc == 1 && au.bits == 16) && !(au.enc == 3 && au.bits == 32) {
						return -1, -1, codecErr("the AVI audio must be 16-bit PCM or 32-bit float to be joined")
					}
					aIndex = index
					v.audio, v.audioStrf = au, strf
				}
				index++
			}
		}
		pos = c.next
	}
	return vIndex, aIndex, nil
}

// movi collects the video frames and audio chunks, in file order.
func (v *mjpegAVI) movi(a *aviReader, start, end int64, vIndex, aIndex, depth int) error {
	if depth > 8 {
		return codecErr("the AVI lists are nested too deeply")
	}
	id := func(n int) string { return string([]byte{byte('0' + n/10), byte('0' + n%10)}) }
	for pos := start; pos < end; {
		c, err := a.chunk(pos, end)
		if err != nil {
			return err
		}
		switch {
		case vIndex >= 0 && (c.id == id(vIndex)+"dc" || c.id == id(vIndex)+"db"):
			v.frames = append(v.frames, span{c.data, c.size})
		case aIndex >= 0 && c.id == id(aIndex)+"wb" && v.audio != nil:
			v.audio.chunks = append(v.audio.chunks, span{c.data, c.size})
			v.audio.starts = append(v.audio.starts, v.audio.bytes)
			v.audio.bytes += c.size
		case c.id == "LIST":
			typ, err := a.listType(c)
			if err != nil {
				return err
			}
			if typ == "rec " {
				if err := v.movi(a, c.data+4, c.data+c.size, vIndex, aIndex, depth+1); err != nil {
					return err
				}
			}
		}
		pos = c.next
	}
	return nil
}

// sampleAt is the first audio sample of frame i.
func sampleAt(i int, rate, fpsNum, fpsDen int) int64 {
	return int64(i) * int64(rate) * int64(fpsDen) / int64(fpsNum)
}

// WriteAVIParts writes an MJPEG AVI made of parts, in order. All parts
// must have the same size and frame rate. With audio, each part brings
// the audio for its frames, and at each join the last fade of the part
// before is mixed into the audio that comes just before the next part's
// From (which a continuation holds), so there is no click. The file is
// written next to dst and renamed into place.
func WriteAVIParts(dst string, parts []AVIPart, audio bool, fade time.Duration) error {
	if len(parts) == 0 {
		return errors.New("no parts to write")
	}
	clips := make([]*mjpegAVI, len(parts))
	defer func() {
		for _, c := range clips {
			if c != nil {
				c.f.Close()
			}
		}
	}()
	for i, p := range parts {
		c, err := openMJPEGAVI(p.Path)
		if err != nil {
			return err
		}
		clips[i] = c
		if p.From < 0 || p.To > len(c.frames) || p.From >= p.To {
			return fmt.Errorf("%s has %d frames; frames %d..%d do not fit", filepath.Base(p.Path), len(c.frames), p.From, p.To)
		}
		first := clips[0]
		if c.width != first.width || c.height != first.height || c.fpsNum != first.fpsNum || c.fpsDen != first.fpsDen {
			return fmt.Errorf("%s is %dx%d at %d/%d fps; %s is %dx%d at %d/%d fps",
				filepath.Base(p.Path), c.width, c.height, c.fpsNum, c.fpsDen,
				filepath.Base(parts[0].Path), first.width, first.height, first.fpsNum, first.fpsDen)
		}
		if audio && (c.audio == nil || !c.audio.sameFormat(first.audio)) {
			return fmt.Errorf("%s has no audio, or audio in another format", filepath.Base(p.Path))
		}
	}

	var plan *audioPlan
	if audio {
		var err error
		if plan, err = planAudio(clips, parts, fade); err != nil {
			return err
		}
	}

	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := writeAVI(tmp, clips, parts, plan); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// audioPiece is a range of one clip's audio, or mixed samples in memory.
type audioPiece struct {
	clip     *mjpegAVI
	from, n  int64
	mixed    []byte
	nSamples int64
}

type audioPlan struct {
	pieces []audioPiece
	total  int64
	a      *aviAudio // the format
	strf   []byte
}

// planAudio lays out the output's audio: each part's samples for its
// frames, with the crossfade at each join.
func planAudio(clips []*mjpegAVI, parts []AVIPart, fade time.Duration) (*audioPlan, error) {
	format := clips[0].audio
	plan := &audioPlan{a: format, strf: clips[0].audioStrf}
	fadeN := int64(math.Round(fade.Seconds() * float64(format.rate)))
	type rng struct{ from, to int64 }
	ranges := make([]rng, len(parts))
	for i, p := range parts {
		c := clips[i]
		from := sampleAt(p.From, format.rate, c.fpsNum, c.fpsDen)
		to := min(sampleAt(p.To, format.rate, c.fpsNum, c.fpsDen), c.audio.samples())
		if from > to {
			from = to
		}
		ranges[i] = rng{from, to}
	}
	for i := range parts {
		r := ranges[i]
		// The fade before the next part: this part's last n samples
		// mixed with the n samples the next part has just before From.
		n := int64(0)
		if i+1 < len(parts) {
			n = min(fadeN, r.to-r.from, ranges[i+1].from)
		}
		if body := r.to - r.from - n; body > 0 {
			plan.pieces = append(plan.pieces, audioPiece{clip: clips[i], from: r.from, n: body, nSamples: body})
		}
		if n > 0 {
			a, err := clips[i].audio.read(clips[i].f, r.to-n, n)
			if err != nil {
				return nil, err
			}
			b, err := clips[i+1].audio.read(clips[i+1].f, ranges[i+1].from-n, n)
			if err != nil {
				return nil, err
			}
			plan.pieces = append(plan.pieces, audioPiece{mixed: crossfade(a, b, format), nSamples: n})
		}
	}
	for _, p := range plan.pieces {
		plan.total += p.nSamples
	}
	return plan, nil
}

// crossfade mixes a into b over their length: all a at the start, all b
// at the end.
func crossfade(a, b []byte, f *aviAudio) []byte {
	out := make([]byte, len(a))
	n := len(a) / f.block
	for s := range n {
		w := float64(s) / float64(n)
		for ch := range f.channels {
			off := s*f.block + ch*f.bits/8
			if f.enc == 3 {
				x := math.Float32frombits(binary.LittleEndian.Uint32(a[off:]))
				y := math.Float32frombits(binary.LittleEndian.Uint32(b[off:]))
				binary.LittleEndian.PutUint32(out[off:], math.Float32bits(float32(float64(x)*(1-w)+float64(y)*w)))
			} else {
				x := float64(int16(binary.LittleEndian.Uint16(a[off:])))
				y := float64(int16(binary.LittleEndian.Uint16(b[off:])))
				v := math.Round(x*(1-w) + y*w)
				binary.LittleEndian.PutUint16(out[off:], uint16(int16(max(-32768, min(32767, v)))))
			}
		}
	}
	return out
}

// read reads output samples [from, from+n) from the plan.
func (p *audioPlan) read(from, n int64) ([]byte, error) {
	out := make([]byte, 0, n*int64(p.a.block))
	pos := int64(0)
	for _, piece := range p.pieces {
		lo, hi := max(from, pos), min(from+n, pos+piece.nSamples)
		if lo < hi {
			if piece.mixed != nil {
				out = append(out, piece.mixed[(lo-pos)*int64(p.a.block):(hi-pos)*int64(p.a.block)]...)
			} else {
				b, err := piece.clip.audio.read(piece.clip.f, piece.from+(lo-pos), hi-lo)
				if err != nil {
					return nil, err
				}
				out = append(out, b...)
			}
		}
		pos += piece.nSamples
		if pos >= from+n {
			break
		}
	}
	return out, nil
}

// writeAVI writes the AVI 1.0 file: one MJPEG video stream ("00dc") and,
// with a plan, one audio stream ("01wb") interleaved per frame, and an
// idx1 index.
func writeAVI(w io.Writer, clips []*mjpegAVI, parts []AVIPart, plan *audioPlan) error {
	first := clips[0]
	type frame struct {
		c *mjpegAVI
		s span
	}
	var frames []frame
	for i, p := range parts {
		for _, s := range clips[i].frames[p.From:p.To] {
			frames = append(frames, frame{clips[i], s})
		}
	}
	// Audio samples written after each frame.
	chunk := make([]int64, len(frames))
	if plan != nil {
		for i := range frames {
			next := min(sampleAt(i+1, plan.a.rate, first.fpsNum, first.fpsDen), plan.total)
			if i == len(frames)-1 {
				next = plan.total
			}
			chunk[i] = next - min(sampleAt(i, plan.a.rate, first.fpsNum, first.fpsDen), plan.total)
		}
	}
	pad := func(n int64) int64 { return n + n&1 }
	streams := 1
	if plan != nil {
		streams = 2
	}
	strlVideo := 4 + (8 + 56) + (8 + pad(int64(len(first.vidStrf))))
	strlAudio := int64(0)
	if plan != nil {
		strlAudio = 4 + (8 + 56) + (8 + pad(int64(len(plan.strf))))
	}
	hdrl := 4 + (8 + 56) + (8 + strlVideo)
	if plan != nil {
		hdrl += 8 + strlAudio
	}
	movi := int64(4)
	entries := 0
	var maxFrame int64
	for i, f := range frames {
		movi += 8 + pad(f.s.size)
		maxFrame = max(maxFrame, f.s.size)
		entries++
		if chunk[i] > 0 {
			movi += 8 + pad(chunk[i]*int64(plan.a.block))
			entries++
		}
	}
	idx1 := int64(entries) * 16
	riff := 4 + (8 + hdrl) + (8 + movi) + (8 + idx1)
	if riff > 1<<32-9 {
		return errors.New("the video would be larger than 4 GiB, which AVI 1.0 cannot hold")
	}

	bw := bufio.NewWriterSize(w, 1<<20)
	u32 := func(v int64) { _ = binary.Write(bw, binary.LittleEndian, uint32(v)) }
	u16 := func(v int) { _ = binary.Write(bw, binary.LittleEndian, uint16(v)) }
	tag := func(s string) { _, _ = bw.WriteString(s) }
	raw := func(b []byte) {
		_, _ = bw.Write(b)
		if len(b)&1 == 1 {
			_ = bw.WriteByte(0)
		}
	}

	tag("RIFF")
	u32(riff)
	tag("AVI ")
	tag("LIST")
	u32(hdrl)
	tag("hdrl")
	tag("avih")
	u32(56)
	u32(int64(1_000_000) * int64(first.fpsDen) / int64(first.fpsNum)) // microseconds per frame
	u32(0)                                                            // max bytes per second: unknown
	u32(0)                                                            // padding granularity
	flags := int64(0x10)                                              // AVIF_HASINDEX
	if plan != nil {
		flags |= 0x100 // AVIF_ISINTERLEAVED
	}
	u32(flags)
	u32(int64(len(frames)))
	u32(0)
	u32(int64(streams))
	u32(maxFrame + 8)
	u32(int64(first.width))
	u32(int64(first.height))
	for range 4 {
		u32(0)
	}

	tag("LIST")
	u32(strlVideo)
	tag("strl")
	tag("strh")
	u32(56)
	tag("vids")
	tag("MJPG")
	u32(0) // flags
	u16(0) // priority
	u16(0) // language
	u32(0) // initial frames
	u32(int64(first.fpsDen))
	u32(int64(first.fpsNum))
	u32(0) // start
	u32(int64(len(frames)))
	u32(maxFrame)
	u32(0xFFFFFFFF)
	u32(0)
	u16(0)
	u16(0)
	u16(first.width)
	u16(first.height)
	tag("strf")
	u32(int64(len(first.vidStrf)))
	raw(first.vidStrf)

	if plan != nil {
		tag("LIST")
		u32(strlAudio)
		tag("strl")
		tag("strh")
		u32(56)
		tag("auds")
		u32(0) // handler
		u32(0) // flags
		u16(0)
		u16(0)
		u32(0)
		u32(int64(plan.a.block))
		u32(int64(plan.a.rate * plan.a.block))
		u32(0)
		u32(plan.total)
		u32(int64(plan.a.rate * plan.a.block))
		u32(0xFFFFFFFF)
		u32(int64(plan.a.block))
		for range 4 {
			u16(0)
		}
		tag("strf")
		u32(int64(len(plan.strf)))
		raw(plan.strf)
	}

	tag("LIST")
	u32(movi)
	tag("movi")
	type entry struct {
		id        string
		off, size int64
		key       bool
	}
	index := make([]entry, 0, entries)
	off := int64(4) // offsets count from the movi list's type field
	buf := make([]byte, 0, maxFrame)
	var sample int64
	for i, f := range frames {
		buf = buf[:f.s.size]
		if _, err := f.c.f.ReadAt(buf, f.s.off); err != nil {
			return err
		}
		tag("00dc")
		u32(f.s.size)
		raw(buf)
		index = append(index, entry{"00dc", off, f.s.size, true})
		off += 8 + pad(f.s.size)
		if chunk[i] > 0 {
			b, err := plan.read(sample, chunk[i])
			if err != nil {
				return err
			}
			sample += chunk[i]
			tag("01wb")
			u32(int64(len(b)))
			raw(b)
			index = append(index, entry{"01wb", off, int64(len(b)), true})
			off += 8 + pad(int64(len(b)))
		}
	}
	tag("idx1")
	u32(idx1)
	for _, e := range index {
		tag(e.id)
		if e.key {
			u32(0x10) // AVIIF_KEYFRAME
		} else {
			u32(0)
		}
		u32(e.off)
		u32(e.size)
	}
	return bw.Flush()
}
