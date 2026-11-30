package api

import (
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// Only speech models get the speech defaults. The saved values come back
// in the fields, the model's voices are offered once read, and a build
// too old to take the options says so.
func TestSpeechDefaultsRender(t *testing.T) {
	cfg := &models.ModelConfig{Enabled: true, TTSVoice: "Imogen_en-British_F_1", TTSLang: "en"}
	if out := renderModelConfigWith(t, cfg, modelConfigPanelData{}); strings.Contains(out, `name="tts_voice"`) {
		t.Error("speech fields rendered for a model that does not speak")
	}
	out := renderModelConfigWith(t, cfg, modelConfigPanelData{Speaks: true, TTSOptions: true,
		TTSVoices: []string{"Savannah_en-American_F_1", "Imogen_en-British_F_1"}})
	for _, want := range []string{
		`name="tts_voice" value="Imogen_en-British_F_1"`,
		`name="tts_lang" value="en"`,
		`list="tts-voices-test-id"`,
		`<option value="Savannah_en-American_F_1">`,
		"2 predefined voices",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out, "b12260") {
		t.Error("old-build note shown on a build that takes the options")
	}
	old := renderModelConfigWith(t, cfg, modelConfigPanelData{Speaks: true})
	if !strings.Contains(old, "b12260") || strings.Contains(old, `id="tts-voices-`) {
		t.Error("want the old-build note and no voice list")
	}
}
