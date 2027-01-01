package api

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// TestModel3DTryJS runs web/static/model3d-try.js against a stub document
// with the elements of the dialog's template, and checks that the template
// offers what the server takes.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestModel3DTryJS(t *testing.T) {
	page := mustRead(t, filepath.Join("..", "..", "web", "templates", "partials", "model3d_try.html"))
	all := func(pattern string) (found []string) {
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(page, -1) {
			found = append(found, m[1])
		}
		return found
	}
	texts := func(numbers []int) (s []string) {
		for _, n := range numbers {
			s = append(s, strconv.Itoa(n))
		}
		return s
	}
	resolutions := all(`name="model3d-try-resolution" value="(\d+)"`)
	if want := texts(generation.TrellisResolutions); !slices.Equal(resolutions, want) {
		t.Errorf("the dialog offers the resolutions %v, the server takes %v", resolutions, want)
	}
	if sizes, want := all(`<option value="(\d+)"`), texts(model3DTextureSizes); !slices.Equal(sizes, want) {
		t.Errorf("the dialog offers the texture sizes %v, the server takes %v", sizes, want)
	}
	for _, want := range []string{
		fmt.Sprintf(`id="model3d-try-faces" min="%d" max="%d"`, model3DMinFaces, model3DMaxFaces),
		fmt.Sprintf(`id="model3d-try-seed" min="0" max="%d"`, math.MaxInt32),
		`href="` + generation.DINOv3LicenseURL + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the dialog lacks %s", want)
		}
	}
	ids, _ := json.Marshal(all(`id="model3d-try-([a-z-]+)"`))
	values, _ := json.Marshal(resolutions)
	runNodeTest(t, map[string]string{
		"model3d-view.js":  mustRead(t, filepath.Join("..", "..", "web", "static", "model3d-view.js")),
		"model3d-try.js":   mustRead(t, filepath.Join("..", "..", "web", "static", "model3d-try.js")),
		"errors.js":        mustRead(t, filepath.Join("..", "..", "web", "static", "errors.js")),
		"dom.js":           jsTestFile(t, "dom.js"),
		"run.js":           jsTestFile(t, "model3d_try_test.js"),
		"ids.json":         string(ids),
		"resolutions.json": string(values),
	})
}
