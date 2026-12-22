package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// The speech and decision cards share the preset_card partial. Each
// shows its own title, columns and routes, and nothing of the other.
func TestPresetCardsShareOnePartial(t *testing.T) {
	s := newTestServer(t)
	render := func(h http.HandlerFunc) string {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	speech := render(s.handleSpeechPresets)
	decision := render(s.handleDecisionPresets)

	for _, c := range []struct {
		name, body string
		rows       int
		want, not  []string
	}{
		{"speech", speech, len(models.CuratedSpeechModels()),
			[]string{"<strong>Speech models</strong>", "toggleDownloadCard('speech', false)", ">Languages</th>",
				`hx-post="/api/models/speech-presets/download"`, "<code>/tts</code>"},
			[]string{"Decision models", ">Reads</th>", ">Type</th>", "decision-presets"}},
		{"decision", decision, len(models.CuratedDecisionModels()),
			[]string{"<strong>Decision models</strong>", "toggleDownloadCard('decision', false)", ">Reads</th>", ">Type</th>",
				`hx-post="/api/models/decision-presets/download"`, "<code>/v1/systemone</code>"},
			[]string{"Speech models", ">Languages</th>", "speech-presets"}},
	} {
		for _, w := range c.want {
			if !strings.Contains(c.body, w) {
				t.Errorf("%s card: no %q", c.name, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(c.body, n) {
				t.Errorf("%s card: shows %q of the other card", c.name, n)
			}
		}
		if got := strings.Count(c.body, "<tr>") - 1; got != c.rows {
			t.Errorf("%s card: %d rows, want %d", c.name, got, c.rows)
		}
	}

	// Each row has as many cells as the head has columns.
	for name, body := range map[string]string{"speech": speech, "decision": decision} {
		head, rows, _ := strings.Cut(body, "</thead>")
		cols := strings.Count(head, "<th>") + strings.Count(head, "<th ")
		for i, row := range strings.Split(rows, "<tr>")[1:] {
			if got := strings.Count(row, "<td>"); got != cols {
				t.Errorf("%s card row %d: %d cells, want %d", name, i, got, cols)
			}
		}
	}

	// A decision model without a projector says it downloads one file.
	for _, p := range models.CuratedDecisionModels() {
		if p.MmprojFilename == "" {
			if !strings.Contains(decision, "Downloads the model. It shows in the Downloads list.") {
				t.Error("a model without a projector says it downloads one")
			}
			break
		}
	}
}
