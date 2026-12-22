package api

import (
	"path/filepath"
	"testing"
)

// TestSoundTryJS runs web/static/sound-try.js against a stub document:
// the request it sends, take rows added once each, Keep seed, Cancel,
// failures shown through apiCall, and a clean dialog for another instance.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestSoundTryJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"sound-try.js": mustRead(t, filepath.Join("..", "..", "web", "static", "sound-try.js")),
		"errors.js":    mustRead(t, filepath.Join("..", "..", "web", "static", "errors.js")),
		"dom.js":       jsTestFile(t, "dom.js"),
		"run.js":       jsTestFile(t, "sound_try_test.js"),
	})
}
