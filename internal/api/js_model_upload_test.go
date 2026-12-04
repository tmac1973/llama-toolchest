package api

import (
	"path/filepath"
	"testing"
)

// TestModelUploadJS runs web/jstest/model_upload_test.js against
// web/static/model-upload.js.
func TestModelUploadJS(t *testing.T) {
	runNodeTest(t, map[string]string{
		"model-upload.js": mustRead(t, filepath.Join("..", "..", "web", "static", "model-upload.js")),
		"run.js":          jsTestFile(t, "model_upload_test.js"),
	})
}
