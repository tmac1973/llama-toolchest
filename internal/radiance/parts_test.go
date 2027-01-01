package radiance

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

func TestJoinParts(t *testing.T) {
	for name, tc := range map[string]struct {
		files string
		// want are the files of the result, a joined one with its parts.
		want    string
		problem string // of m.rad
	}{
		"two digits":   {"README.md m.rad.part-01 m.rad.part-00", "README.md m.rad[m.rad.part-00 m.rad.part-01]", ""},
		"three digits": {"m.rad.part-000 m.rad.part-001", "m.rad[m.rad.part-000 m.rad.part-001]", ""},
		"no dash":      {"m.rad.part0 m.rad.part1", "m.rad[m.rad.part0 m.rad.part1]", ""},
		"from 1":       {"m.rad.part-01 m.rad.part-02", "m.rad[m.rad.part-01 m.rad.part-02]", ""},
		"by number": {"m.rad.part10 m.rad.part9 m.rad.part1 m.rad.part2 m.rad.part3 m.rad.part4 m.rad.part5 m.rad.part6 m.rad.part7 m.rad.part8",
			"m.rad[m.rad.part1 m.rad.part2 m.rad.part3 m.rad.part4 m.rad.part5 m.rad.part6 m.rad.part7 m.rad.part8 m.rad.part9 m.rad.part10]", ""},
		"in a folder":          {"q4/m.rad.part-00", "q4/m.rad[q4/m.rad.part-00]", ""},
		"two models":           {"m.rad.part-00 n.rad.part-00", "m.rad[m.rad.part-00] n.rad[n.rad.part-00]", ""},
		"beside a sidecar":     {"m.rad.part-00 m.sidecar.rad", "m.sidecar.rad m.rad[m.rad.part-00]", ""},
		"beside the whole":     {"m.rad.part-00 m.rad m.rad.part-02", "m.rad", ""},
		"complete containers":  {"m-part-00.rad m-part-01.rad", "m-part-00.rad m-part-01.rad", ""},
		"other files":          {"m.rad.sha256 m.rad.part m.rad.part-aa m.safetensors.part-00", "m.rad.sha256 m.rad.part m.rad.part-aa m.safetensors.part-00", ""},
		"a gap":                {"m.rad.part-00 m.rad.part-02", "m.rad[m.rad.part-00 m.rad.part-02]", "The repo lacks part 01."},
		"two gaps":             {"m.rad.part-00 m.rad.part-02 m.rad.part-05", "m.rad[m.rad.part-00 m.rad.part-02 m.rad.part-05]", "The repo lacks the parts 01, 03 and 04."},
		"a large gap":          {"m.rad.part0 m.rad.part999999", "m.rad[m.rad.part0 m.rad.part999999]", "The repo lacks the parts 1, 2, 3, 4, 5 and more."},
		"no start":             {"m.rad.part-02 m.rad.part-03", "m.rad[m.rad.part-02 m.rad.part-03]", "The repo lacks the parts before 02."},
		"a part twice":         {"m.rad.part-0 m.rad.part-00 m.rad.part-01", "m.rad[m.rad.part-0 m.rad.part-00 m.rad.part-01]", "The repo has part 0 twice."},
		"parts of two uploads": {"m.rad.part0 m.rad.part-1", "m.rad[m.rad.part0 m.rad.part-1]", "The repo names the parts in two ways."},
	} {
		t.Run(name, func(t *testing.T) {
			var files []modelsource.RepoFile
			for _, f := range strings.Fields(tc.files) {
				files = append(files, modelsource.RepoFile{Path: f, Size: 10, SHA256: "sum of " + f})
			}
			out, problems := JoinParts(files)
			var got []string
			for _, f := range out {
				s := f.Path
				if len(f.Parts) > 0 {
					var parts []string
					for _, p := range f.Parts {
						if p.SHA256 != "sum of "+p.Path {
							t.Errorf("%s lost its hash", p.Path)
						}
						parts = append(parts, p.Path)
					}
					s += fmt.Sprint(parts)
					if f.Size != int64(10*len(parts)) || f.SHA256 != "" {
						t.Errorf("%s: %d bytes, hash %q", f.Path, f.Size, f.SHA256)
					}
				}
				got = append(got, s)
			}
			if s := strings.Join(got, " "); s != tc.want {
				t.Errorf("files\n%s, want\n%s", s, tc.want)
			}
			if problems["m.rad"] != tc.problem {
				t.Errorf("problem %q, want %q", problems["m.rad"], tc.problem)
			}
		})
	}
}

// The first part says how large the whole file is.
func TestRadFileBytes(t *testing.T) {
	file := radiancetest.RadFile("qwen4", "iq8r")
	if n, err := RadFileBytes(bytes.NewReader(file[:100])); err != nil || n != int64(len(file)) {
		t.Errorf("%d, %v; want %d", n, err, len(file))
	}
	for name, b := range map[string][]byte{"text": []byte(strings.Repeat("no .rad file ", 20)), "short": file[:20], "empty": nil} {
		if _, err := RadFileBytes(bytes.NewReader(b)); !errors.Is(err, ErrRadHeader) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var version *RadVersionError
	if _, err := RadFileBytes(bytes.NewReader(radiancetest.RadFileVersion(1))); !errors.As(err, &version) {
		t.Errorf("format 1: %v", err)
	}
}
