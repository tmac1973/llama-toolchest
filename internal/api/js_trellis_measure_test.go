package api

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// TestTrellisMeasureJS runs the 3D Measure dialog's script from
// server.html, and checks that the dialog offers the resolutions the server
// takes.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestTrellisMeasureJS(t *testing.T) {
	page := mustRead(t, filepath.Join("..", "..", "web", "templates", "server.html"))
	var offered, want []string
	for _, m := range regexp.MustCompile(`name="gen-measure-trellis-resolution" value="(\d+)"`).FindAllStringSubmatch(page, -1) {
		offered = append(offered, m[1])
	}
	for _, n := range generation.TrellisResolutions {
		want = append(want, strconv.Itoa(n))
	}
	if !slices.Equal(offered, want) {
		t.Fatalf("the dialog offers %v, the server takes %v", offered, want)
	}
	extracted, missing := extractFunctions(templateScripts(t, "server.html"), []string{"openGenMeasureTrellis"})
	if len(missing) > 0 {
		t.Fatalf("functions not found in server.html (renamed or removed?): %v", missing)
	}
	b, _ := json.Marshal(offered)
	runNodeTest(t, map[string]string{
		"dom.js":           jsTestFile(t, "dom.js"),
		"trellis.js":       extracted,
		"resolutions.json": string(b),
		"run.js":           jsTestFile(t, "trellis_measure_test.js"),
	})
}
