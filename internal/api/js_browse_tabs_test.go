package api

import "testing"

// TestBrowseTabsJS runs the Download Models page's script against the DOM
// stub: its kinds of model are tabs with one card at a time, a card is
// loaded once, Hide closes it, and the open tab is kept in the address.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestBrowseTabsJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"browse.js": templateScripts(t, "models_browse.html"),
		"dom.js":    jsTestFile(t, "dom.js"),
		"run.js":    jsTestFile(t, "browse_tabs_test.js"),
	})
}
