package api

import "testing"

// TestBuildsPageJS runs the Builds page's script (builds.html) against
// the DOM stub: the release-notes link, the patch set note, a project
// change, and the Starting panel of a build start.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestBuildsPageJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"dom.js":    jsTestFile(t, "dom.js"),
		"builds.js": scriptContaining(t, "builds.html", "htmx:configRequest"),
		"run.js":    jsTestFile(t, "builds_page_test.js"),
	})
}
