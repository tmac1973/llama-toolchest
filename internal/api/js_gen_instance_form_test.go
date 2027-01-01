package api

import (
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// TestGenInstanceFormJS runs the code of the instance form's set list,
// which shows and hides fields when another set is chosen.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestGenInstanceFormJS(t *testing.T) {
	s := skinTokensServer(t)
	addInstance(t, s, generation.Instance{ID: "rig", ModelSetID: "skintokens-f16", Enabled: true})
	rec := httptest.NewRecorder()
	s.handleGenInstanceEditForm(rec, instanceReq("GET", "/", "rig", "", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit form: %d %s", rec.Code, rec.Body)
	}
	m := regexp.MustCompile(`<select name="model_set" required onchange="([^"]+)"`).FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatal("the set list has no onchange")
	}
	runNodeTest(t, map[string]string{
		"dom.js":      jsTestFile(t, "dom.js"),
		"onchange.js": html.UnescapeString(m[1]),
		"run.js":      jsTestFile(t, "gen_instance_form_test.js"),
	})
}
