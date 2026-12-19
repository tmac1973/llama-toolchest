package audiofile

import (
	"encoding/binary"
	"math"
)

// PeakTarget is the peak PeakNormalize scales a sound to: -1 dBFS.
const PeakTarget = 0.891

// PCM16 is a 16-bit PCM WAV, read into interleaved samples.
type PCM16 struct {
	Samples  []int16
	Rate     int
	Channels int
}

// ReadPCM16 reads a 16-bit PCM WAV, as audio.cpp writes them.
func ReadPCM16(b []byte) (PCM16, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return PCM16{}, formatErr("the audio is not a WAV")
	}
	var w PCM16
	var format, bits uint16
	var data []byte
	haveFmt := false
	for pos := 12; pos+8 <= len(b); {
		id := string(b[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(b[pos+4 : pos+8]))
		body := pos + 8
		if size < 0 || body+size > len(b) {
			if id != "data" {
				return PCM16{}, formatErr("the WAV's %q chunk runs past the end", id)
			}
			size = len(b) - body
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return PCM16{}, formatErr("the WAV's format chunk is too short")
			}
			format = binary.LittleEndian.Uint16(b[body:])
			w.Channels = int(binary.LittleEndian.Uint16(b[body+2:]))
			w.Rate = int(binary.LittleEndian.Uint32(b[body+4:]))
			bits = binary.LittleEndian.Uint16(b[body+14:])
			if format == wavExtensible && size >= 40 {
				format = binary.LittleEndian.Uint16(b[body+24:])
			}
			haveFmt = true
		case "data":
			data = b[body : body+size]
		}
		pos = body + size + size%2
	}
	switch {
	case !haveFmt:
		return PCM16{}, formatErr("the WAV has no format chunk")
	case format != wavPCM || bits != 16:
		return PCM16{}, formatErr("the WAV is not 16-bit PCM (format %d, %d bits)", format, bits)
	case w.Channels == 0 || w.Rate == 0:
		return PCM16{}, formatErr("the WAV has no channels or no sample rate")
	case data == nil:
		return PCM16{}, formatErr("the WAV has no data")
	}
	n := len(data) / 2
	n -= n % w.Channels
	w.Samples = make([]int16, n)
	for i := range w.Samples {
		w.Samples[i] = int16(binary.LittleEndian.Uint16(data[2*i:]))
	}
	return w, nil
}

// Bytes writes the sound as a 16-bit PCM WAV.
func (w PCM16) Bytes() []byte { return WriteWAV(w.Samples, w.Rate, w.Channels) }

// Frames is the length in frames (one sample per channel).
func (w PCM16) Frames() int { return len(w.Samples) / w.Channels }

// Seconds is the length in seconds.
func (w PCM16) Seconds() float64 { return float64(w.Frames()) / float64(w.Rate) }

// Trim cuts the sound to at most frames frames.
func (w *PCM16) Trim(frames int) {
	if frames >= 0 && frames < w.Frames() {
		w.Samples = w.Samples[:frames*w.Channels]
	}
}

// Peak is the largest sample, from 0 to 1.
func (w PCM16) Peak() float64 {
	peak := 0
	for _, s := range w.Samples {
		v := int(s)
		if v < 0 {
			v = -v
		}
		peak = max(peak, v)
	}
	return float64(peak) / 32768
}

// PeakDB is Peak in dBFS; -Inf for silence.
func (w PCM16) PeakDB() float64 { return 20 * math.Log10(w.Peak()) }

// PeakNormalize scales the sound so that its peak is PeakTarget, louder
// or quieter. Silence is left as it is.
func (w *PCM16) PeakNormalize() {
	peak := w.Peak()
	if peak == 0 {
		return
	}
	gain := PeakTarget / peak
	for i, s := range w.Samples {
		v := math.Round(float64(s) * gain)
		w.Samples[i] = int16(max(-32768, min(32767, v)))
	}
}
