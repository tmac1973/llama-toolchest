package api

import (
	"path/filepath"
	"testing"
)

// TestVisualizeJS runs the data side of web/static/visualize.js: the
// point filter, the heatmap grid and the Pareto frontier.
//
// It exists because the failures it guards are invisible from Go. A run
// that carries no memory figure reaches Plotly as `undefined`, the
// formatter throws inside a library callback, and the page renders with
// an empty chart and nothing in the console to say why. And a heatmap
// cell with runs from more than one configuration once showed whichever
// run came last instead of the best one. Template rendering tests cannot
// see either; only running the functions can.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestVisualizeJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"visualize.js": mustRead(t, filepath.Join("..", "..", "web", "static", "visualize.js")),
		"run.js":       jsTestFile(t, "viz_test.js"),
	})
}
