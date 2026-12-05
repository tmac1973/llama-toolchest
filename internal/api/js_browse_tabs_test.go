package api

import "testing"

// TestBrowseTabsJS runs the Download Models page's script against the DOM
// stub: the GGUF search and the kinds of model are tabs with one open at
// a time, the search opens first, a card is loaded once, Hide goes back to
// the search, and the open tab is kept in the address.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestBrowseTabsJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"browse.js": templateScripts(t, "models_browse.html"),
		"dom.js":    jsTestFile(t, "dom.js"),
		"run.js":    jsTestFile(t, "browse_tabs_test.js"),
	})
}
