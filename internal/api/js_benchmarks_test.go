package api

import (
	"path/filepath"
	"testing"
)

// TestBenchmarksPageJS runs web/static/benchmarks.js outside the
// parameter controls (TestParameterControlsJS has those): the run list's
// filter, groups and bulk actions, the job list's selection and bulk
// delete, the job actions, the profile name check, and the job form's
// KL row and submit.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestBenchmarksPageJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"benchmarks.js": mustRead(t, filepath.Join("..", "..", "web", "static", "benchmarks.js")),
		"dom.js":        jsTestFile(t, "dom.js"),
		"run.js":        jsTestFile(t, "benchmarks_page_test.js"),
	})
}
