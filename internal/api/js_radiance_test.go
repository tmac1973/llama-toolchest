package api

import (
	"path/filepath"
	"testing"
)

// TestRadianceFormJS runs the Radiance dialog's tp, file, YAML and plugin helpers from
// server.html.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestRadianceFormJS(t *testing.T) {
	extracted, missing := extractFunctions(templateScripts(t, "server.html"), []string{"radianceTPMax", "radianceTPValue", "radianceOptionAt", "radianceYAMLWithSeqs", "radianceChoosePlugins"})
	if len(missing) > 0 {
		t.Fatalf("functions not found in server.html (renamed or removed?): %v", missing)
	}
	runNodeTest(t, map[string]string{
		"radiance.js": extracted,
		"run.js":      jsTestFile(t, "radiance_form_test.js"),
	})
}

// TestRadianceConvertJS runs the Convert wizard and assistant restore-polling
// unit tests from web/static/radiance-convert.js.
func TestRadianceConvertJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"radiance-convert.js": mustRead(t, filepath.Join("..", "..", "web", "static", "radiance-convert.js")),
		"errors.js":           mustRead(t, filepath.Join("..", "..", "web", "static", "errors.js")),
		"live-stream.js":      mustRead(t, filepath.Join("..", "..", "web", "static", "live-stream.js")),
		"dom.js":              jsTestFile(t, "dom.js"),
		"run.js":              jsTestFile(t, "radiance_convert_test.js"),
	})
}
