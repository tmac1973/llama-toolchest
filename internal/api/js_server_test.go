package api

import "testing"

// TestServerPageJS runs the fork form, the Radiance tp limit and the
// engine notes strip helpers from server.html against the DOM stub.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestServerPageJS(t *testing.T) {
	extracted, missing := extractFunctions(templateScripts(t, "server.html"), []string{
		"forkFormChanged", "forkSecondGPUOptions", "forkGPUChanged", "forkNeedsRefresh",
		"forkSetOptions", "forkSelectedSet", "forkSetChanged",
		"forkSecondGPUChanged", "forkPresetRefresh", "forkPresetChanged",
		"radianceTPMax", "radianceTPValue", "radianceLimitTP",
		"markNewEngineNotes", "localEngineNotesTimes",
	})
	if len(missing) > 0 {
		t.Fatalf("functions not found in server.html (renamed or removed?): %v", missing)
	}
	runNodeTest(t, map[string]string{
		"dom.js":    jsTestFile(t, "dom.js"),
		"server.js": "var lastEngineNotesSig = null;\n" + extracted,
		"run.js":    jsTestFile(t, "server_page_test.js"),
	})
}
