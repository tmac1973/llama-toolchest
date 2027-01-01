package api

import (
	"path/filepath"
	"testing"
)

// TestRadianceSearchJS runs the Download Models page's script against the DOM
// stub: a click on a publisher in the results of the Radiance search, and
// Search all publishers, change the filter and search once.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestRadianceSearchJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"browse.js":      templateScripts(t, "models_browse.html"),
		"engine-tabs.js": mustRead(t, filepath.Join("..", "..", "web", "static", "engine-tabs.js")),
		"dom.js":         jsTestFile(t, "dom.js"),
		"run.js":         jsTestFile(t, "radiance_search_test.js"),
	})
}
