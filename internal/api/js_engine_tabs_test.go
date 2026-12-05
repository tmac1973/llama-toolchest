package api

import (
	"path/filepath"
	"testing"
)

// TestEngineTabsJS runs web/jstest/engine_tabs_test.js against
// web/static/engine-tabs.js: the hash picks the tab, clicks and keys move
// between tabs, and a swapped tab list keeps the open tab.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestEngineTabsJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"engine-tabs.js": mustRead(t, filepath.Join("..", "..", "web", "static", "engine-tabs.js")),
		"run.js":         jsTestFile(t, "engine_tabs_test.js"),
	})
}
