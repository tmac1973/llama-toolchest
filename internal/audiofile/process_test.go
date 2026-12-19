package audiofile

import (
	"math"
	"testing"
)

func tone(frames, channels int, amp float64) []int16 {
	s := make([]int16, frames*channels)
	for i := range s {
		s[i] = int16(amp * 32767 * math.Sin(float64(i/channels)/7))
	}
	return s
}

func TestPCM16TrimAndNormalize(t *testing.T) {
	for _, channels := range []int{1, 2} {
		w, err := ReadPCM16(WriteWAV(tone(44100, channels, 0.1), 44100, channels))
		if err != nil {
			t.Fatal(err)
		}
		if w.Frames() != 44100 || w.Seconds() != 1 || w.Channels != channels {
			t.Fatalf("%d channels: %d frames", channels, w.Frames())
		}
		w.Trim(22050)
		w.Trim(30000) // longer than the sound: no change
		if w.Frames() != 22050 {
			t.Errorf("%d channels: trimmed to %d frames", channels, w.Frames())
		}
		w.PeakNormalize()
		if math.Abs(w.Peak()-PeakTarget) > 0.0005 || math.Abs(w.PeakDB()+1) > 0.01 {
			t.Errorf("%d channels: peak %.4f (%.2f dB)", channels, w.Peak(), w.PeakDB())
		}
		back, err := ReadPCM16(w.Bytes())
		if err != nil || back.Frames() != 22050 || back.Peak() != w.Peak() {
			t.Errorf("%d channels: round trip %v", channels, err)
		}
	}
}

// A loud take is made quieter, and silence stays silent.
func TestPeakNormalizeLoudAndSilent(t *testing.T) {
	w := PCM16{Samples: []int16{32767, -32768, 0, 100}, Rate: 8000, Channels: 1}
	w.PeakNormalize()
	if math.Abs(w.Peak()-PeakTarget) > 0.0005 {
		t.Errorf("loud: peak %.4f", w.Peak())
	}
	s := PCM16{Samples: make([]int16, 8), Rate: 8000, Channels: 2}
	s.PeakNormalize()
	if s.Peak() != 0 || !math.IsInf(s.PeakDB(), -1) {
		t.Errorf("silence: %v", s.Samples)
	}
}

func TestReadPCM16Refuses(t *testing.T) {
	for name, b := range map[string][]byte{
		"not a WAV": []byte("ID3 not a wav file"),
		"24-bit":    wavHeader(wavPCM, 1, 48000, 24, 6),
		"float":     wavHeader(wavFloat, 1, 48000, 32, 8),
		"no data":   WriteWAV(nil, 48000, 1)[:36],
		"no format": []byte("RIFF\x04\x00\x00\x00WAVE"),
	} {
		if _, err := ReadPCM16(b); err == nil {
			t.Errorf("%s: read", name)
		}
	}
}
