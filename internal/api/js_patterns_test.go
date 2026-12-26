package api

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"testing"

	"github.com/tmac1973/llama-toolchest/web"
)

var (
	inputTag    = regexp.MustCompile(`<input\b[^>]*\bpattern="([^"]*)"[^>]*>`)
	inputNameRE = regexp.MustCompile(`\bname="([^"]*)"`)
)

// Browsers compile an input's pattern with the v flag, and ignore one
// that is not valid under it: then the field takes any text and only the
// server checks it. A hyphen in a character class needs a backslash there.
func TestInputPatternsJS(t *testing.T) {
	type input struct{ File, Name, Pattern string }
	var inputs []input
	err := fs.WalkDir(web.Templates, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := fs.ReadFile(web.Templates, path)
		if err != nil {
			return err
		}
		for _, m := range inputTag.FindAllStringSubmatch(string(text), -1) {
			in := input{File: path, Pattern: m[1]}
			if name := inputNameRE.FindStringSubmatch(m[0]); name != nil {
				in.Name = name[1]
			}
			inputs = append(inputs, in)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(inputs)
	if err != nil {
		t.Fatal(err)
	}
	runNodeTest(t, map[string]string{"inputs.json": string(data), "run.js": jsTestFile(t, "patterns_test.js")})
}
