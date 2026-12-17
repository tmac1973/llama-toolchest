package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// A model with PTQ1_0 weights is flagged on its config page and on its
// card, with the same text; one without is not.
func TestCPUOnlyWarning(t *testing.T) {
	s := newTestServer(t)
	ptq := &models.Model{ID: "ptq", ModelID: "prism-ml/Ternary-Bonsai-2-9B-gguf", Filename: "Ternary-Bonsai-2-9B-PTQ1_0.gguf",
		Arch: "qwen35", SizeBytes: 2 << 30, NoGPUKernelBytes: 1 << 30}
	q2 := &models.Model{ID: "q2", ModelID: "prism-ml/Ternary-Bonsai-2-9B-gguf", Filename: "Ternary-Bonsai-2-9B-Q2_0.gguf",
		Arch: "qwen35", SizeBytes: 2 << 30}
	for _, m := range []*models.Model{ptq, q2} {
		if err := s.registry.Add(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		id   string
		want bool
	}{{"ptq", true}, {"q2", false}} {
		data, err := s.configPanelData(tt.id)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		s.renderPartial(rec, "model_config", data)
		if got := strings.Contains(rec.Body.String(), cpuOnlyWarning); got != tt.want {
			t.Errorf("%s: config page shows the warning = %v, want %v", tt.id, got, tt.want)
		}
		m, _ := s.registry.Get(tt.id)
		rec = httptest.NewRecorder()
		s.renderModelCard(rec, m, nil, false, false, "")
		card := rec.Body.String()
		if got := strings.Contains(card, ">CPU only</mark>"); got != tt.want {
			t.Errorf("%s: card shows the badge = %v, want %v", tt.id, got, tt.want)
		}
		if tt.want && !strings.Contains(card, `title="`+cpuOnlyWarning+`"`) {
			t.Errorf("%s: the badge does not carry the warning text", tt.id)
		}
	}
}
