package strata

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// putFile makes a file with a size below dir. It takes no space on the disk.
func putFile(t *testing.T, dir, name string, size int64, head ...byte) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, head, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p, size); err != nil {
		t.Fatal(err)
	}
}

// readLinks returns the links in a folder and its folders.
func readLinks(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out[rel], err = os.Readlink(p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWriteLinks(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "library")
	for _, name := range []string{"o/r/Q4/m-00001-of-00002.gguf", "o/r/Q4/m-00002-of-00002.gguf", "o/r/mmproj.gguf", "strata/x/tokenizer/tokenizer.json", "blobs/abc"} {
		putFile(t, library, name, 3)
	}
	putFile(t, root, "outside.gguf", 3)
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(library, name)); err != nil {
			t.Fatal(err)
		}
	}
	link(filepath.Join(library, "blobs/abc"), "inside.gguf")
	link(filepath.Join(root, "outside.gguf"), "outside.gguf")
	link("nowhere", "broken.gguf")
	// The models folder can be a link itself.
	modelsDir := filepath.Join(root, "models")
	if err := os.Symlink(library, modelsDir); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(root, "links")
	err := WriteLinks(dir, modelsDir, []File{
		{Path: "o/r/Q4/m-00001-of-00002.gguf", Role: RoleModel}, {Path: "o/r/Q4/m-00002-of-00002.gguf", Role: RoleModel},
		{Path: "o/r/mmproj.gguf", Role: RoleImage}, {Path: "inside.gguf", Role: RoleDraft},
		{Path: "strata/x/tokenizer/tokenizer.json", Role: RoleTokenizer},
	}, linkName)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"m-00001-of-00002.gguf": "/models/o/r/Q4/m-00001-of-00002.gguf",
		"m-00002-of-00002.gguf": "/models/o/r/Q4/m-00002-of-00002.gguf",
		"mmproj.gguf":           "/models/o/r/mmproj.gguf",
		// A container sees only what the link in the library leads to.
		"inside.gguf":              "/models/blobs/abc",
		"tokenizer/tokenizer.json": "/models/strata/x/tokenizer/tokenizer.json",
	}
	if got := readLinks(t, dir); !maps.Equal(got, want) {
		t.Errorf("links %v, want %v", got, want)
	}
	for _, d := range []string{dir, filepath.Join(dir, "tokenizer")} {
		if info, err := os.Stat(d); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v, %v", d, info, err)
		}
	}

	for name, tc := range map[string]struct {
		files []File
		want  string
	}{
		"same name":       {[]File{{Path: "o/r/mmproj.gguf"}, {Path: "a/mmproj.gguf"}}, "same name"},
		"outside":         {[]File{{Path: "outside.gguf"}}, "outside the models folder"},
		"above":           {[]File{{Path: "../outside.gguf"}}, "outside the models folder"},
		"missing":         {[]File{{Path: "none.gguf"}}, "the file none.gguf is missing"},
		"link to no file": {[]File{{Path: "broken.gguf"}}, "the file broken.gguf is missing"},
		"folder":          {[]File{{Path: "o/r"}}, "o/r is not a file"},
	} {
		dir := filepath.Join(root, "refused")
		if err := WriteLinks(dir, modelsDir, tc.files, linkName); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
		if _, err := os.Lstat(dir); err == nil {
			t.Errorf("%s: a refused folder is there", name)
		}
	}
	if err := WriteLinks(dir, modelsDir, []File{{Path: "o/r/mmproj.gguf"}}, linkName); err == nil {
		t.Error("an existing folder was changed")
	}
}
