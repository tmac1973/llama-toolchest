package api

import (
	"path/filepath"
	"testing"
)

// TestPhoneShellJS runs web/jstest/phone_shell_test.js against
// web/static/phone-shell.js: the Sections bar copies the status summary,
// shows it while the status card is off the screen, and scrolls up on a
// tap.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestPhoneShellJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"phone-shell.js": mustRead(t, filepath.Join("..", "..", "web", "static", "phone-shell.js")),
		"dom.js":         jsTestFile(t, "dom.js"),
		"run.js":         jsTestFile(t, "phone_shell_test.js"),
	})
}
