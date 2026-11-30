package models

import (
	"strings"
	"testing"
)

// --tts-voice and --tts-lang are llama-server options from b12260; an
// older server stops the router on them, so it gets neither. Empty
// fields write nothing, leaving the model's own defaults.
func TestTTSOptionsAreWrittenForBuildsThatHaveThem(t *testing.T) {
	tests := []struct {
		name        string
		version     int
		voice, lang string
		ini, flags  []string // want present
		noTTSAtAll  bool
	}{
		{"both, current", 12774, "Imogen_en-British_F_1", "en",
			[]string{"tts-voice = Imogen_en-British_F_1", "tts-lang = en"},
			[]string{"--tts-voice Imogen_en-British_F_1", "--tts-lang en"}, false},
		{"voice only, first build with it", 12260, "male", "",
			[]string{"tts-voice = male"}, []string{"--tts-voice male"}, false},
		{"unknown version is current", 0, "", "fr",
			[]string{"tts-lang = fr"}, []string{"--tts-lang fr"}, false},
		{"empty writes nothing", 12774, "", "", nil, nil, true},
		{"build before the options", 12259, "male", "en", nil, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &Model{ID: "m", Filename: "m.gguf", FilePath: "/models/m.gguf"}
			cfg := &ModelConfig{Enabled: true, TTSVoice: tt.voice, TTSLang: tt.lang}
			target := Target{Backend: "cuda", Version: tt.version}
			ini := GeneratePresetINI("/models", []*Model{m}, map[string]*ModelConfig{"m": cfg}, target)
			flags := cfg.EffectiveFlagsFor(KindChat, target)
			if tt.noTTSAtAll {
				if strings.Contains(ini, "tts-") || strings.Contains(flags, "--tts-") {
					t.Errorf("want no tts options:\n%s\n%s", ini, flags)
				}
				return
			}
			for _, w := range tt.ini {
				if !strings.Contains(ini, w) {
					t.Errorf("want %q in preset:\n%s", w, ini)
				}
			}
			for _, w := range tt.flags {
				if !strings.Contains(flags, w) {
					t.Errorf("want %q in flags: %s", w, flags)
				}
			}
		})
	}
}
