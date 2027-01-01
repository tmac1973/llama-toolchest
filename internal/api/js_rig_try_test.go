package api

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/glb"
)

// TestRigTryJS runs web/static/rig-try.js, next to the 3D dialog, against a
// stub document with the elements of both templates, and checks that the
// template offers what the server takes.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestRigTryJS(t *testing.T) {
	static := func(name string) string { return mustRead(t, filepath.Join("..", "..", "web", "static", name)) }
	all := func(page, pattern string) (found []string) {
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(page, -1) {
			found = append(found, m[1])
		}
		return found
	}
	partial := func(name string) string {
		return mustRead(t, filepath.Join("..", "..", "web", "templates", "partials", name))
	}
	page := partial("rig_try.html")
	var schemes []string
	for _, scheme := range glb.Schemes {
		schemes = append(schemes, string(scheme))
	}
	if got := all(page, `<option value="(\w+)"`); !slices.Equal(got, schemes) {
		t.Errorf("the dialog offers the bone names %v, the server takes %v", got, schemes)
	}
	if want := fmt.Sprintf(`id="rig-try-seed" min="0" max="%d"`, math.MaxInt32); !strings.Contains(page, want) {
		t.Errorf("the dialog lacks %s", want)
	}
	ids, _ := json.Marshal(all(page, `id="rig-try-([a-z-]+)"`))
	ids3D, _ := json.Marshal(all(partial("model3d_try.html"), `id="model3d-try-([a-z-]+)"`))
	runNodeTest(t, map[string]string{
		"rig-try.js":      static("rig-try.js"),
		"model3d-view.js": static("model3d-view.js"),
		"model3d-try.js":  static("model3d-try.js"),
		"errors.js":       static("errors.js"),
		"dom.js":          jsTestFile(t, "dom.js"),
		"run.js":          jsTestFile(t, "rig_try_test.js"),
		"ids.json":        string(ids),
		"ids3d.json":      string(ids3D),
	})
}
