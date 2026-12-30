package strata

import (
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// Each tested build has all that a download and a scan need: a commit, the
// size and the SHA-256 of each file, and one place for each file.
func TestCuratedBuilds(t *testing.T) {
	commit, sha := regexp.MustCompile(`^[0-9a-f]{40}$`), regexp.MustCompile(`^[0-9a-f]{64}$`)
	ids, places := map[string]bool{}, map[string]HubFile{}
	for i, c := range CuratedBuilds() {
		if c.ID == "" || ids[c.ID] || c.Title == "" || c.Files[0].Role != RoleModel || c.Files[0].Optional || c.Context == 0 {
			t.Errorf("build %d: %+v", i, c)
		}
		ids[c.ID] = true
		efforts := map[string][]string{qwen4Family: {"low", "high", "xhigh"}, "glimmer": {"low", "medium", "high", "xhigh"}}[c.Family]
		if !slices.Equal(c.ReasoningEfforts, efforts) {
			t.Errorf("%s: thinking levels %v", c.ID, c.ReasoningEfforts)
		}
		var files []File
		var tokens []string
		for _, f := range c.Files {
			if !commit.MatchString(f.Revision) || !sha.MatchString(f.SHA256) || f.Size <= 0 || !IsModelFile(f.Path) || path.Clean(f.Path) != f.Path {
				t.Errorf("%s: %+v", c.ID, f)
			}
			if f.Optional != (f.Role == RoleImage || f.Role == RoleDraft) {
				t.Errorf("%s: %s: optional is %v", c.ID, f.Path, f.Optional)
			}
			if old, ok := places[f.LocalPath()]; ok && old != f {
				t.Errorf("two files at %s: %+v and %+v", f.LocalPath(), old, f)
			}
			places[f.LocalPath()] = f
			files = append(files, File{Path: f.LocalPath(), Size: f.Size, Role: f.Role})
			if f.Role == RoleTokenizer {
				tokens = append(tokens, path.Base(f.Path))
			}
		}
		if err := validateFiles(files); err != nil {
			t.Errorf("%s: %v", c.ID, err)
		}
		// Strata's own format has no tokenizer in it.
		var want []string
		if path.Ext(c.Files[0].Path) == packSuffix {
			want = tokenizerFiles[c.Family]
		}
		if !slices.Equal(tokens, want) {
			t.Errorf("%s: tokenizer files %q, want %q", c.ID, tokens, want)
		}
		if n := len(models.ExpandShards(c.Files[0].Path)); n > 1 && !slices.Equal(models.ExpandShards(c.Files[0].Path), []string{c.Files[0].Path, c.Files[1].Path}) {
			t.Errorf("%s: the shards are not together", c.ID)
		}
		if got, ok := CuratedByID(c.ID); !ok || got.Title != c.Title {
			t.Errorf("CuratedByID(%q) = %q, %v", c.ID, got.Title, ok)
		}
		if got, ok := CuratedFor(c.Family, c.Build, files); !ok || got.ID != c.ID {
			t.Errorf("CuratedFor(%s) = %q, %v", c.ID, got.ID, ok)
		}
	}
	for vram, want := range map[int]string{48: "Ultra", 32: "Ultra", 31: "UD-IQ4_XS", 24: "UD-IQ4_XS", 20: "Compact", 16: "Compact", 12: "", 0: ""} {
		if c, ok := BestCurated(vram); c.Build != want || ok != (want != "") {
			t.Errorf("BestCurated(%d) = %q, %v, want %q", vram, c.Build, ok, want)
		}
	}
}

func TestCuratedLookups(t *testing.T) {
	compact, _ := CuratedByID("qwen4-35b-a3b-compact")
	if _, ok := CuratedByID(""); ok {
		t.Error("a build without an ID")
	}
	// The earlier file of a build has the same name for Strata.
	if _, ok := CuratedFor(compact.Family, compact.Build, []File{{Size: 11489329152}}); ok {
		t.Error("the earlier Compact file is the tested one")
	}
	if _, ok := CuratedFor(compact.Family, compact.Build, nil); ok {
		t.Error("a model without files is a tested one")
	}
	model := compact.Files[0]
	if f, ok := CuratedFile(model.Repo, model.Path); !ok || f != model {
		t.Errorf("CuratedFile: %+v, %v", f, ok)
	}
	if _, ok := CuratedFile(unslothRepo, model.Path); ok {
		t.Error("a file in another repo")
	}
	if f, ok := CuratedFileWith(model.SHA256); !ok || f != model {
		t.Errorf("CuratedFileWith: %+v, %v", f, ok)
	}
	if _, ok := CuratedFileWith(""); ok {
		t.Error("a file without a SHA-256")
	}
	if want := "strata/strata-engine--Qwen4-35B-A3B-Strata/Qwen4-35B-A3B-Compact-v3.strata"; model.LocalPath() != want {
		t.Errorf("place %q, want %q", model.LocalPath(), want)
	}
	if !compact.ReadsImages() || compact.Size() != 15262613504+11520226288+893190144+375226368+13305274+8645+11897+201 {
		t.Errorf("images %v, size %d", compact.ReadsImages(), compact.Size())
	}
}

// Strata's setup looks for its own names, which are not all the names in its
// repo. A scan gets the names on the disk, so the earlier and the present
// file of a build can be in one folder.
func TestLinkNames(t *testing.T) {
	const own = "Qwen4-35B-A3B-"
	files := []File{
		{Path: "s/" + own + "Compact-v3.strata", Role: RoleModel}, {Path: "s/" + own + "MTP-ptq-e45bb9529f2e.strata", Role: RoleDraft},
		{Path: "s/" + own + "PLE-Q4.gguf", Role: RoleTable}, {Path: "s/tokenizer/tokenizer.json", Role: RoleTokenizer},
	}
	names := func(place func(File) string) (out []string) {
		for _, f := range files {
			out = append(out, place(f))
		}
		return out
	}
	if got, want := names(linkName), []string{own + "Compact.strata", own + "MTP.strata", own + "PLE-Q4.gguf", "tokenizer/tokenizer.json"}; !slices.Equal(got, want) {
		t.Errorf("names for the setup %q, want %q", got, want)
	}
	if got, want := names(scanName), []string{own + "Compact-v3.strata", own + "MTP-ptq-e45bb9529f2e.strata", own + "PLE-Q4.gguf", "tokenizer/tokenizer.json"}; !slices.Equal(got, want) {
		t.Errorf("names for the scan %q, want %q", got, want)
	}
	both := []File{files[0], {Path: "s/" + own + "Compact.strata"}}
	if err := checkLinkNames(both, linkName); err == nil {
		t.Error("two files with one name for the setup")
	}
	if err := checkLinkNames(both, scanName); err != nil {
		t.Errorf("a scan of both files: %v", err)
	}
}

// The downloads of Strata's own builds, as they are in its repo, with the
// earlier files beside them.
func TestScanRepoNames(t *testing.T) {
	r := newScanRig(t)
	dir := HubPath(strataRepo, "")
	g := r.put(t, "packs-repo", dir)
	const own = "Qwen4-35B-A3B-"
	want := func(end string) (out []string) {
		for _, b := range [][2]string{{"Compact", "Compact-v3"}, {"Balanced", "Balanced-v3"}, {"Ultra", "Ultra"}} {
			stopped := ""
			if strings.Contains(end, "!") {
				stopped = " stopped"
			}
			out = append(out, "qwen4-35b-a3b/"+b[0]+stopped+" model="+dir+"/"+own+b[1]+".strata table="+dir+"/"+own+"PLE-Q4.gguf image="+dir+"/"+own+"Vision.strata draft="+dir+"/"+own+"MTP-ptq-e45bb9529f2e.strata"+end)
		}
		return out
	}
	check := func(end string) []Build {
		t.Helper()
		builds := r.scan(t, g)[0].Builds
		if got := shorts(builds); !slices.Equal(got, want(end)) {
			t.Errorf("builds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want(end), "\n"))
		}
		return builds
	}
	names := []string{"tokenizer.json", "tokenizer_config.json", "chat_template.jinja", "generation_config.json"}
	missing := check(" tokenizer!" + strings.Join(names, " tokenizer!"))[0].Missing
	for _, m := range missing {
		if f, ok := CuratedFileWith(m.SHA256); !ok || f.Size != m.Size || path.Base(f.Path) != m.Name || m.Source != HubSource+strataRepo {
			t.Errorf("missing file %+v", m)
		}
	}
	// The tokenizer files at the place of the download complete a model in
	// any folder, but not files of another size.
	var tokens string
	for _, name := range names {
		f, _ := curatedTokenizer(qwen4Family, name)
		putFile(t, r.place.ModelsDir, f.LocalPath(), f.Size)
		tokens += " tokenizer=" + f.LocalPath()
	}
	for _, b := range check(tokens) {
		if c, ok := CuratedFor(b.Family, b.Build, b.Files); !ok || c.Build != b.Build {
			t.Errorf("%s is not the tested build: %+v", b.Title, b.Files[0])
		}
	}
	g = r.put(t, "packs", "my/packs")
	if b := r.scan(t, g)[0].Builds[0]; !b.CanStart || !strings.HasSuffix(short(b), tokens) {
		t.Errorf("a model in another folder: %s", short(b))
	}
	f, _ := curatedTokenizer(qwen4Family, "tokenizer.json")
	putFile(t, r.place.ModelsDir, f.LocalPath(), 5)
	if b := r.scan(t, g)[0].Builds[0]; b.CanStart || len(b.Missing) != 1 {
		t.Errorf("a tokenizer file of another size: %s", short(b))
	}
}

func TestDownloads(t *testing.T) {
	dir := t.TempDir()
	for name, size := range map[string]int64{
		"strata/o--r/a.strata": 10, "strata/o--r/b.gguf.part": 4,
		"strata/o--r/Q4/m-00001-of-00002.gguf": 6, "strata/o--r/Q4/m-00002-of-00002.gguf": 7,
		"strata/o--r/Q8/m-00002-of-00002.gguf": 8,
		"strata/o--r/tokenizer/tokenizer.json": 1, "strata/o--r/tokenizer/chat_template.jinja.part": 2,
		"strata/mine.strata": 3,
		// Not downloads of a model.
		"strata/prepared/key/models/x.gguf": 9, "strata/.x/y.gguf": 9, "strata/.z.gguf": 9, "strata/o--r/README.md": 9, "strata/o--r/config.json": 9, "o--r/c.gguf": 9,
	} {
		putFile(t, dir, name, size)
	}
	var got []string
	for _, d := range Downloads(dir) {
		line := strings.TrimPrefix(d.Path, "strata/") + " " + sizeText(d.Size) + " " + strings.Join(d.Files, ",")
		if d.Unfinished {
			line += " unfinished"
		}
		got = append(got, strings.ReplaceAll(line, "strata/", ""))
	}
	size := func(n int64) string { return " " + sizeText(n) + " " }
	want := []string{
		"mine.strata" + size(3) + "mine.strata",
		"o--r/Q4/m-00001-of-00002.gguf" + size(13) + "o--r/Q4/m-00001-of-00002.gguf,o--r/Q4/m-00002-of-00002.gguf",
		"o--r/Q8/m-00001-of-00002.gguf" + size(8) + "o--r/Q8/m-00002-of-00002.gguf unfinished",
		"o--r/a.strata" + size(10) + "o--r/a.strata",
		"o--r/b.gguf" + size(4) + "o--r/b.gguf unfinished",
		"o--r/tokenizer" + size(3) + "o--r/tokenizer/chat_template.jinja,o--r/tokenizer/tokenizer.json unfinished",
	}
	if !slices.Equal(got, want) {
		t.Errorf("downloads\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if d := Downloads(t.TempDir()); len(d) != 0 {
		t.Errorf("downloads of an empty folder: %+v", d)
	}
}

func TestHas(t *testing.T) {
	r := newScanRig(t)
	reg := models.NewRegistry(t.TempDir(), r.place.ModelsDir)
	add := func(file string) {
		t.Helper()
		if err := reg.Add(&models.Model{ID: file, ModelID: file, FilePath: filepath.Join(r.place.ModelsDir, file), Arch: "qwen4exp"}); err != nil {
			t.Fatal(err)
		}
	}
	r.gguf(t, "u--q/Q4/m-00001-of-00002.gguf", "qwen4exp", 300)
	r.gguf(t, "u--q/Q4/m-00002-of-00002.gguf", "qwen4exp", 301)
	add("u--q/Q4/m-00001-of-00002.gguf")
	const own = "Qwen4-35B-A3B-"
	putFile(t, r.place.ModelsDir, "strata/x/"+own+"Compact.strata", 500)
	putFile(t, r.place.ModelsDir, "strata/x/half.gguf.part", 50)
	putFile(t, r.place.ModelsDir, "strata/x/tokenizer/tokenizer.json", 7)
	putFile(t, r.place.ModelsDir, "strata/x/n-00001-of-00002.gguf", 1)
	putFile(t, r.place.ModelsDir, "strata/y/n-00002-of-00002.gguf", 2)
	have := Have(r.place.ModelsDir, reg)
	file := func(name string, size int64) HubFile { return HubFile{Repo: "a/b", Path: name, Size: size} }
	for _, tc := range []struct {
		files []HubFile
		want  bool
	}{
		{nil, false},
		{[]HubFile{file("Q4/m-00001-of-00002.gguf", 300), file("Q4/m-00002-of-00002.gguf", 301)}, true},
		{[]HubFile{file("Q4/m-00001-of-00002.gguf", 300), file("Q4/m-00002-of-00002.gguf", 302)}, false},
		{[]HubFile{file("n-00001-of-00002.gguf", 1), file("n-00002-of-00002.gguf", 2)}, false}, // in two folders
		{[]HubFile{file(own+"Compact-v3.strata", 500)}, true},
		{[]HubFile{file(own+"Compact-v3.strata", 501)}, false}, // the earlier file
		{[]HubFile{file("half.gguf", 50)}, false},
		{[]HubFile{file("tokenizer/tokenizer.json", 7)}, false},
	} {
		if got := Has(have, tc.files); got != tc.want {
			t.Errorf("Has(%+v) = %v, want %v", tc.files, got, tc.want)
		}
	}
}
