package api

import (
	"path/filepath"
	"testing"
)

// TestInstanceLogsJS runs web/jstest/instance_logs_test.js against
// web/static/instance-logs.js: an engine tab's log panel picks its
// instance, follows the list, streams only while its tab is open, and
// the ⋯ menus close after a choice, on a click outside and on Escape.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestInstanceLogsJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"instance-logs.js": mustRead(t, filepath.Join("..", "..", "web", "static", "instance-logs.js")),
		"dom.js":           jsTestFile(t, "dom.js"),
		"run.js":           jsTestFile(t, "instance_logs_test.js"),
	})
}
