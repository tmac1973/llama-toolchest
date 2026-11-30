package api

import "testing"

// TestRadianceFormJS runs the Radiance dialog's tp and file helpers from
// server.html.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestRadianceFormJS(t *testing.T) {
	extracted, missing := extractFunctions(templateScripts(t, "server.html"), []string{"radianceTPMax", "radianceTPValue", "radianceOptionAt"})
	if len(missing) > 0 {
		t.Fatalf("functions not found in server.html (renamed or removed?): %v", missing)
	}
	runNodeTest(t, map[string]string{
		"radiance.js": extracted,
		"run.js":      jsTestFile(t, "radiance_form_test.js"),
	})
}
