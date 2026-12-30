package strata

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const gb = 1_000_000_000

func TestKindOf(t *testing.T) {
	for name, want := range map[string]string{
		"Qwen4-35B-A3B-Compact-v3.strata":               RoleModel,
		"a/Qwen4-35B-A3B-UD-Q4_K_XL-00001-of-2.gguf":    RoleModel,
		"Simple-Couple-Q4.gguf":                         RoleModel,
		"Qwen4-35B-A3B-MTP-ptq-e45bb9529f2e.strata":     RoleDraft,
		"mtp-Qwen4-35B-A3B-Q8_0.gguf":                   RoleDraft,
		"dflash-Muse-Glimmer-1.5-30B-Q4_K.gguf":         RoleDraft,
		"Hy4.1-flash-DFly2.1-Q8_0.gguf":                 RoleDraft,
		"NemoChonk-Nano-95B-A7B-DMTP5.strata":           RoleDraft,
		"Qwen4-35B-A3B-Vision.strata":                   RoleImage,
		"mmproj-BF16.gguf":                              RoleImage,
		"Qwen4-35B-A3B-PLE-Q8_0.gguf":                   RoleTable,
		"ngram/Qwen4-35B-A3B-ngram-IQ4_NL.gguf":         RoleTable,
		"lora/Qwen4-35B-A3B-Disciplined-lora-q8_0.gguf": "",
		"imatrix.gguf":                                  "",
		"token-embd-bf16.gguf":                          "",
	} {
		if got := KindOf(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}

// A fine-tune in Strata's own format has the size of the published build and
// another name. Its model goes to the setup as a custom build, and its other
// files get the names that the setup looks for.
func TestScanRenamedFiles(t *testing.T) {
	r := newScanRig(t)
	const own = "Qwen4-35B-A3B-"
	for fixture, model := range map[string]string{"renamed": "Unbound-Balanced", "renamed-v3": "Unbound-Balanced-v3"} {
		builds := r.scan(t, r.put(t, fixture, "strata/n--"+fixture))[0].Builds
		if len(builds) != 1 || builds[0].Build != "Balanced" || !builds[0].Custom {
			t.Fatalf("%s: builds %+v, want a custom Balanced", fixture, builds)
		}
		var names []string
		for _, f := range builds[0].Files {
			names = append(names, linkName(f))
		}
		if want := []string{own + model + ".strata", own + "PLE-Q4.gguf", own + "Vision.strata", own + "MTP.strata"}; !slices.Equal(names, want) {
			t.Errorf("names for the setup %q, want %q", names, want)
		}
	}

	// A renamed GGUF model needs the published name, and is no custom build.
	const model, renamed = "Muse-Glimmer-1.5-30B-UD-Q4_K_XL.gguf", "Muse-Tune-UD-Q4_K_XL.gguf"
	size := r.put(t, "glimmer", "u/g")[0].Size
	putFile(t, r.place.ModelsDir, "u/t/"+renamed, size)
	text, _ := os.ReadFile("testdata/scan/glimmer.json")
	r.answers[renamed] = strings.ReplaceAll(strings.TrimSpace(string(text)), `"name": "`+model+`", "path"`, `"name": "`+renamed+`", "path"`)
	b := r.scan(t, Group{{Path: "u/t/" + renamed, Role: RoleModel, Size: size}})[0].Builds[0]
	if b.Custom || b.Files[0].Path != "u/t/"+renamed || linkName(b.Files[0]) != model {
		t.Errorf("custom %v, files %+v", b.Custom, b.Files)
	}
}

// Strata names the shards of a split model that it does not know as missing,
// also when they are there. No download helps such a model.
func TestScanUnknownSplitModel(t *testing.T) {
	r := newScanRig(t)
	found := r.scan(t, r.put(t, "unknown-split", "u/s"))[0]
	if len(found.Builds) != 1 || found.Builds[0].CanStart || len(found.Builds[0].Missing) != 0 || !strings.Contains(found.Builds[0].Reason, "does not know") {
		t.Errorf("found %+v", found)
	}
}

// The files of a real repo with fine-tunes, and more folders.
func testRepo(t *testing.T) []File {
	files := []File{{Path: "README.md", Size: 5}, {Path: "config.json", Size: 5}}
	for _, fixture := range []string{"renamed", "renamed-v3"} {
		for _, f := range readFixture(t, fixture) {
			if file := (File{Path: f.Name, Size: f.Bytes}); !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	for _, name := range tokenizerFiles["qwen4-35b-a3b"] {
		files = append(files, File{Path: "tokenizer/" + name, Size: 7})
	}
	return append(files,
		File{Path: "gguf/Tune-Q4-00001-of-00002.gguf", Size: 20 * gb}, File{Path: "gguf/Tune-Q4-00002-of-00002.gguf", Size: 11 * gb},
		File{Path: "gguf/control.gguf", Size: 9_000_000}, File{Path: "gguf/Tune-lora.gguf", Size: 3 * gb},
		File{Path: "draft/mtp-Q4.gguf", Size: 2 * gb}, File{Path: "draft/mtp-Q8.gguf", Size: 4 * gb},
		File{Path: "other/x.safetensors", Size: 3 * gb})
}

func TestRepoModels(t *testing.T) {
	r := newScanRig(t)
	files := testRepo(t)
	groups := RepoGroups(files)
	const own = "Qwen4-35B-A3B-"
	const gguf = "Qwen4-35B-A3B-PLE-Q4.gguf Qwen4-35B-A3B-PLE-Q8_0.gguf Qwen4-35B-A3B-Unbound-MTP.strata Qwen4-35B-A3B-Vision.strata gguf/Tune-Q4-00001-of-00002.gguf gguf/Tune-Q4-00002-of-00002.gguf"
	names := func(files []File) string {
		var out []string
		for _, f := range files {
			out = append(out, f.Path)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	// Both versions of Balanced have a group of their own: in one folder,
	// Strata names only one of them.
	if len(groups) != 3 || len(groups[0]) != 5 || len(groups[1]) != 5 || names(groups[2]) != gguf {
		t.Fatalf("groups %+v", groups)
	}

	line := func(m RepoModel) string {
		out := []string{m.Path, fmt.Sprint(m.Size() / gb), "-"}
		if m.Build != nil {
			out[2] = m.Build.Build
		}
		for _, c := range m.Companions {
			if c.Use {
				out = append(out, c.Role+"="+c.Path)
			}
		}
		return strings.Join(append(out, fmt.Sprintf("of %d, tokenizer %d", len(m.Companions), len(m.Tokenizer))), " ")
	}
	lines := func(found []Found) string {
		var out []string
		for _, m := range RepoModels(files, found) {
			out = append(out, line(m))
		}
		return strings.Join(out, "\n")
	}
	const with = " table=" + own + "PLE-Q4.gguf draft=" + own + "Unbound-MTP.strata image=" + own + "Vision.strata of 4, tokenizer 4"
	const withTable = " table=" + own + "PLE-Q4.gguf of 2, tokenizer 0"
	const balanced, v3, tune = own + "Unbound-Balanced.strata 22 ", own + "Unbound-Balanced-v3.strata 24 ", "gguf/Tune-Q4-00001-of-00002.gguf 31 -"
	if got, want := lines(nil), strings.Join([]string{balanced + "-" + with, v3 + "-" + with, tune + withTable}, "\n"); got != want {
		t.Errorf("without Strata\n%s\nwant\n%s", got, want)
	}

	// Strata knows the models in its own format, and nothing is left behind.
	found, err := r.scanner.Preview(context.Background(), r.eng, r.place, testImage, groups)
	if err != nil {
		t.Fatal(err)
	}
	r.clean(t)
	if got, want := lines(found), strings.Join([]string{balanced + "Balanced" + with, v3 + "Balanced" + with, tune + withTable}, "\n"); got != want {
		t.Errorf("with Strata\n%s\nwant\n%s", got, want)
	}
	if entries, _ := os.ReadDir(r.place.ModelsDir); len(entries) != 0 {
		t.Errorf("the check put %v into the models folder", entries)
	}
}

// The file that Strata names for a build is chosen, not the smallest one.
func TestRepoModelsChoice(t *testing.T) {
	files := []File{
		{Path: "Inkling-2-Mini-SQ-10.strata", Size: 10 * gb}, {Path: "Inkling-2-Mini-Vision.strata", Size: 1 * gb}, {Path: "Inkling-2-Mini-Vision-v2.strata", Size: 2 * gb},
		{Path: "a.gguf", Size: 11 * gb}, {Path: "mmproj-a-Q8.gguf", Size: 3 * gb},
	}
	chosen := func(m RepoModel) (out []string) {
		for _, c := range m.Companions {
			if c.Use {
				out = append(out, c.Path)
			}
		}
		return out
	}
	models := func(builds ...Build) []RepoModel { return RepoModels(files, []Found{{Builds: builds}}) }
	pack := Build{Family: "inkling-2-mini", Files: []File{{Path: files[0].Path}, {Path: files[2].Path}}}
	if got := chosen(models(pack)[0]); !slices.Equal(got, []string{files[2].Path}) {
		t.Errorf("chosen %q, want the image file that Strata names", got)
	}
	// Strata takes no other image file for its own format, but it does for a
	// GGUF model.
	pack.Files = pack.Files[:1]
	gguf := Build{Family: "glimmer", Files: []File{{Path: "a.gguf"}}}
	got := models(pack, gguf)
	if len(chosen(got[0])) != 0 || !slices.Equal(chosen(got[1]), []string{"mmproj-a-Q8.gguf"}) || len(got[0].Companions) != 2 || len(got[1].Companions) != 1 {
		t.Errorf("chosen %q and %q of %+v", chosen(got[0]), chosen(got[1]), got)
	}
	// A build with a reason is one that Strata cannot start.
	gguf.Reason = "no"
	if m := models(gguf)[0]; m.Build != nil {
		t.Errorf("build %+v", m.Build)
	}
}

func TestStandIns(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "0")
	g := Group{{Path: "a/m.gguf", Size: 40 * gb}, {Path: "b/m.strata", Size: 30 * gb}, {Path: "b/small.strata", Size: 1}}
	if err := writeStandIns(dir, g); err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		size int64
		head string
	}{{40 * gb, "GGUF\x03"}, {30 * gb, "STRATA"}, {8, "STRATA"}} {
		file := filepath.Join(dir, path.Base(g[i].Path))
		info, err := os.Stat(file)
		if err != nil || info.Size() != want.size || info.Mode().Perm() != 0o644 {
			t.Fatalf("%s: %v, %v", file, info, err)
		}
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		head := make([]byte, 8)
		f.Read(head)
		f.Close()
		if !strings.HasPrefix(string(head), want.head) {
			t.Errorf("%s starts with %q", file, head)
		}
	}
	if err := writeStandIns(dir+"x", Group{{Path: "a/m.gguf"}, {Path: "b/m.gguf"}}); err == nil {
		t.Error("two files with one name")
	}
}
