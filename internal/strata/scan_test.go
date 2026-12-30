package strata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

const testImage = ImageRepo + ":" + TestedVersion + "-" + FlavorRDNA4

// scanRig is a host install and an engine whose container answers as Strata
// 0.2.44 did. The answers in testdata/scan come from its own scan code, run
// on files with the published names and sizes. Only custom.json is written by
// hand, after its code and a scan of the real model.
type scanRig struct {
	eng     *radiancetest.FakeEngine
	place   managed.Place
	scanner *Scanner
	// answers are the lines by the names of the files in a folder.
	answers map[string]string
	// spec is the last container, and scans has the files of each folder
	// that each container saw.
	spec  containerapi.CreateSpec
	scans [][]string
}

func newScanRig(t *testing.T) *scanRig {
	t.Helper()
	root := t.TempDir()
	r := &scanRig{eng: radiancetest.NewFakeEngine(root), scanner: NewScanner(), answers: map[string]string{}}
	r.place = managed.NewPlace(radiance.Placement{Mode: radiance.PlaceHost, DataDir: filepath.Join(root, "data"), ModelsDir: filepath.Join(root, "models")})
	if err := os.Mkdir(r.place.ModelsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	r.eng.Images[testImage] = true
	saved, _ := filepath.Glob("testdata/scan/*.json")
	for _, file := range saved {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, f := range readFixture(t, strings.TrimSuffix(filepath.Base(file), ".json")) {
			names = append(names, f.Name)
		}
		slices.Sort(names)
		r.answers[strings.Join(names, " ")] = strings.TrimSpace(string(text))
	}
	r.eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		r.spec = spec
		out := []string{"a line on standard error"}
		var seen []string
		folders, _ := os.ReadDir(spec.Mounts[0].Source)
		for _, folder := range folders {
			var names []string
			entries, _ := os.ReadDir(filepath.Join(spec.Mounts[0].Source, folder.Name()))
			for _, e := range entries {
				if e.Type()&fs.ModeSymlink != 0 || e.Type().IsRegular() {
					names = append(names, e.Name())
				}
			}
			slices.Sort(names)
			key := strings.Join(names, " ")
			seen = append(seen, key)
			if line, ok := r.answers[key]; ok {
				out = append(out, folder.Name()+" "+line, "")
			}
		}
		slices.Sort(seen)
		r.scans = append(r.scans, seen)
		return true, 0, out
	}
	return r
}

type fixtureFile struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// readFixture returns the files that a saved answer is about.
func readFixture(t *testing.T, name string) []fixtureFile {
	t.Helper()
	var got struct {
		Files []fixtureFile `json:"files"`
	}
	text, err := os.ReadFile(filepath.Join("testdata/scan", name+".json"))
	if err == nil {
		err = json.Unmarshal(text, &got)
	}
	if err != nil {
		t.Fatal(err)
	}
	return got.Files
}

// put makes the files of a saved answer in a folder of the library, and
// returns them as a group without roles.
func (r *scanRig) put(t *testing.T, fixture, dir string) Group {
	t.Helper()
	var g Group
	for _, f := range readFixture(t, fixture) {
		p := path.Join(dir, f.Name)
		putFile(t, r.place.ModelsDir, p, f.Bytes)
		g = append(g, File{Path: p, Size: f.Bytes})
	}
	return g
}

func (r *scanRig) scan(t *testing.T, groups ...Group) []Found {
	t.Helper()
	found, err := r.scanner.Scan(context.Background(), r.eng, r.place, testImage, groups)
	if err != nil {
		t.Fatal(err)
	}
	r.clean(t)
	return found
}

// clean fails the test when a scan left its container or its folder.
func (r *scanRig) clean(t *testing.T) {
	t.Helper()
	if n := r.eng.Containers(); n != 0 {
		t.Errorf("%d containers left", n)
	}
	if _, err := os.Lstat(Folders.Dir(r.place.DataDir, scanDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the scan's folder is left: %v", err)
	}
}

// short is a build in one line: its name, whether it starts, its files by
// role, and "?" or "!" with each missing file, optional or not.
func short(b Build) string {
	out := []string{b.Family + "/" + b.Build}
	if b.Custom {
		out = append(out, "custom")
	}
	if !b.CanStart {
		out = append(out, "stopped")
	}
	for _, f := range b.Files {
		out = append(out, f.Role+"="+f.Path)
	}
	for _, m := range b.Missing {
		mark := "!"
		if m.Optional {
			mark = "?"
		}
		out = append(out, m.Role+mark+m.Name)
	}
	return strings.Join(out, " ")
}

func shorts(builds []Build) (out []string) {
	for _, b := range builds {
		out = append(out, short(b))
	}
	return out
}

func TestScan(t *testing.T) {
	r := newScanRig(t)
	qwen := r.put(t, "qwen4", "u/q")
	groups := []Group{
		qwen,
		r.put(t, "glimmer", "u/g"),
		r.put(t, "qwen36", "u/q36"),
		r.put(t, "ownset", "me/tune"),
		r.put(t, "unknown", "x/y"),
		r.put(t, "packs", "strata/n--q"),
		r.put(t, "packs-no-table", "strata/n--q2"),
		{{Path: "none.gguf"}},
		{{Path: "a.gguf"}},
	}
	putFile(t, r.place.ModelsDir, "a.gguf", 1) // the container gives no answer for it
	for _, name := range []string{"tokenizer.json", "tokenizer_config.json", "chat_template.jinja", "generation_config.json"} {
		putFile(t, r.place.ModelsDir, "strata/n--q/tokenizer/"+name, 7)
	}
	found := r.scan(t, groups...)

	const own = "Qwen4-35B-A3B-"
	tokens := " tokenizer=strata/n--q/tokenizer/tokenizer.json tokenizer=strata/n--q/tokenizer/tokenizer_config.json tokenizer=strata/n--q/tokenizer/chat_template.jinja tokenizer=strata/n--q/tokenizer/generation_config.json"
	pack := func(name string) string {
		return "qwen4-35b-a3b/" + name + " model=strata/n--q/" + own + name + ".strata table=strata/n--q/" + own + "PLE-Q4.gguf image=strata/n--q/" + own + "Vision.strata draft=strata/n--q/" + own + "MTP.strata" + tokens
	}
	noTable := func(name string) string {
		return "qwen4-35b-a3b/" + name + " stopped model=strata/n--q2/" + own + name + ".strata image=strata/n--q2/" + own + "Vision.strata draft=strata/n--q2/" + own + "MTP.strata" +
			" table!" + own + "PLE-Q4.gguf tokenizer!tokenizer.json tokenizer!tokenizer_config.json tokenizer!chat_template.jinja tokenizer!generation_config.json"
	}
	want := [][]string{
		{"qwen4-35b-a3b/UD-Q4_K_XL model=u/q/" + own + "UD-Q4_K_XL-00001-of-00002.gguf table=u/q/" + own + "UD-Q4_K_XL-00002-of-00002.gguf image?mmproj-BF16.gguf"},
		{"glimmer/UD-Q4_K_XL model=u/g/Muse-Glimmer-1.5-30B-UD-Q4_K_XL.gguf image?mmproj-Muse-Glimmer-1.5-30B-Q8_0.gguf draft?dflash-Muse-Glimmer-1.5-30B-Q4_K.gguf"},
		{"qwen36/UD-Q4_K_XL model=u/q36/Qwen3.6-35B-A3B-UD-Q4_K_XL.gguf image?mmproj-F16.gguf"},
		{"/My-Qwen4-Tune-Q4_K_M custom stopped model=me/tune/My-Qwen4-Tune-Q4_K_M-00001-of-00002.gguf model=me/tune/My-Qwen4-Tune-Q4_K_M-00002-of-00002.gguf"},
		nil,
		{pack("Compact"), pack("Balanced")},
		{noTable("Compact"), noTable("Balanced")},
		nil,
		nil,
	}
	for i := range groups {
		if got := shorts(found[i].Builds); !slices.Equal(got, want[i]) {
			t.Errorf("group %d:\n%s\nwant\n%s", i, strings.Join(got, "\n"), strings.Join(want[i], "\n"))
		}
	}
	for i, want := range map[int]string{4: "Strata does not know this model, or its files", 7: "the file none.gguf is missing", 8: "Strata gave no answer"} {
		if !strings.Contains(found[i].Reason, want) {
			t.Errorf("group %d: reason %q, want %q", i, found[i].Reason, want)
		}
	}
	if b := found[3].Builds[0]; b.Reason != unknownModel {
		t.Errorf("a build that Strata cannot start: %q", b.Reason)
	}
	b := found[0].Builds[0]
	if b.Title != "Qwen4-35B-A3B UD-Q4_K_XL" || b.PreparedBytes != 24125226112+81944 || b.Reason != "" || b.Files[1].Size != 11520258240 {
		t.Errorf("build %+v", b)
	}
	if m := b.Missing[0]; m.Size != 902822144 || len(m.SHA256) != 64 || m.Source != "Hugging Face unsloth/Qwen4-35B-A3B-GGUF" {
		t.Errorf("missing file %+v", m)
	}
	if b := found[6].Builds[0]; b.Reason != "" || !b.needsFiles() {
		t.Errorf("a build with missing files: %+v", b)
	}

	wantSpec := r.place.LimitedSpec("llama-toolchest-scan-strata", testImage)
	wantSpec.Init = false
	wantSpec.Entrypoint, wantSpec.Cmd = []string{"/bin/sh", "-c"}, []string{scanScript}
	wantSpec.Env = []string{"STRATA_NO_ACQUIRE=1", "STRATA_NO_AUTO_UPDATE=1", "STRATA_UPDATE_CHECK=0"}
	wantSpec.Labels = map[string]string{"llama-toolchest.strata-scan": "1"}
	wantSpec.NetworkMode = "none"
	wantSpec.Mounts = []containerapi.Mount{
		{Type: "bind", Source: Folders.Dir(r.place.DataDir, "+scan"), Target: "/scan", ReadOnly: true},
		{Type: "bind", Source: r.place.ModelsDir, Target: "/models", ReadOnly: true},
	}
	if !reflect.DeepEqual(r.spec, wantSpec) {
		t.Errorf("container\n%+v\nwant\n%+v", r.spec, wantSpec)
	}
}

// A file whose role toolchest knows goes with the build, also when Strata
// does not list it.
func TestScanKeepsKnownRoles(t *testing.T) {
	r := newScanRig(t)
	g := r.put(t, "qwen36", "u/q36")
	g[0].Role = RoleModel
	putFile(t, r.place.ModelsDir, "u/mmproj-other.gguf", 5)
	putFile(t, r.place.ModelsDir, "u/notes.gguf", 5)
	g = append(g, File{Path: "u/mmproj-other.gguf", Role: RoleImage}, File{Path: "u/notes.gguf"})
	text, _ := os.ReadFile("testdata/scan/qwen36.json")
	r.answers["Qwen3.6-35B-A3B-UD-Q4_K_XL.gguf mmproj-other.gguf notes.gguf"] = strings.TrimSpace(string(text))
	got := shorts(r.scan(t, g)[0].Builds)
	if want := []string{"qwen36/UD-Q4_K_XL model=u/q36/Qwen3.6-35B-A3B-UD-Q4_K_XL.gguf image=u/mmproj-other.gguf image?mmproj-F16.gguf"}; !slices.Equal(got, want) {
		t.Errorf("builds %q, want %q", got, want)
	}
}

// The files of an instance have its tokenizer files too.
func TestScanTokenizerFilesOnce(t *testing.T) {
	r := newScanRig(t)
	g := r.put(t, "nemochonk", "strata/n")
	for _, name := range tokenizerFiles["nemochonk"] {
		putFile(t, r.place.ModelsDir, "strata/n/tokenizer/"+name, 7)
		g = append(g, File{Path: "strata/n/tokenizer/" + name, Role: RoleTokenizer})
	}
	b := r.scan(t, g)[0].Builds[0]
	if n := len(b.Files); !b.CanStart || n != 7 || validateFiles(b.Files) != nil {
		t.Errorf("%d files, want 7: %s", n, short(b))
	}
	if err := os.Remove(filepath.Join(r.place.ModelsDir, "strata/n/tokenizer/tekken.json")); err != nil {
		t.Fatal(err)
	}
	if b := r.scan(t, g[:3])[0].Builds[0]; b.CanStart || len(b.Missing) != 1 || b.Missing[0].Name != "tekken.json" {
		t.Errorf("without tekken.json: %s", short(b))
	}
}

// A model that Strata does not publish runs as the build closest to it.
func TestScanCustom(t *testing.T) {
	r := newScanRig(t)
	g := r.put(t, "custom", "u/s")
	g[0].Role, g[1].Role = RoleModel, RoleImage
	b := r.scan(t, g)[0].Builds[0]
	if want := "inkling-2-mini/SQ-20 custom model=u/s/Swift-Inkling-2-Mini-Q4_K_M.gguf image=u/s/mmproj-Swift-Inkling-2-Mini-BF16.gguf"; short(b) != want {
		t.Errorf("build %q, want %q", short(b), want)
	}
}

func TestScanCache(t *testing.T) {
	r := newScanRig(t)
	a, b := r.put(t, "qwen36", "a"), r.put(t, "glimmer", "b")
	first := r.scan(t, a, b)
	if again := r.scan(t, a, b); len(r.scans) != 1 || !reflect.DeepEqual(again, first) {
		t.Errorf("%d containers for the same files; %+v, want %+v", len(r.scans), again, first)
	}
	// Another toolchest process has the answers too.
	r.scanner = NewScanner()
	c := r.put(t, "unknown", "c")
	r.scan(t, a, b, c)
	if want := []string{"Some-Model-Q4_K_M.gguf"}; len(r.scans) != 2 || !slices.Equal(r.scans[1], want) {
		t.Errorf("scans %q, want one more for the new file only", r.scans)
	}
	// Another time of the file, another role, another image.
	file := filepath.Join(r.place.ModelsDir, a[0].Path)
	if err := os.Chtimes(file, time.Time{}, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	r.scan(t, a, b, c)
	b[0].Role = RoleModel
	r.scan(t, a, b, c)
	if len(r.scans) != 4 {
		t.Errorf("%d containers, want 4", len(r.scans))
	}
	if _, err := r.scanner.Scan(context.Background(), r.eng, r.place, testImage+"x", []Group{a}); err != nil || len(r.scans) != 5 {
		t.Errorf("another image: %v, %d containers, want 5", err, len(r.scans))
	}
	cache := filepath.Join(r.place.DataDir, "strata", "scan.json")
	if info, err := os.Stat(cache); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("cache: %v, %v", info, err)
	}
	// A cache of another version, or a damaged one, is not used.
	for _, text := range []string{`{"version":99,"answers":{}}`, "{"} {
		n := len(r.scans)
		if err := os.WriteFile(cache, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if r.scan(t, a); len(r.scans) != n+1 {
			t.Errorf("cache %q was used", text)
		}
	}
}

// What is not an answer of Strata is not kept.
func TestScanBadAnswers(t *testing.T) {
	r := newScanRig(t)
	const name = "Some-Model-Q4_K_M.gguf"
	g := r.put(t, "unknown", "u")
	for line, want := range map[string]string{
		"!ModuleNotFoundError: strata": "Strata could not look at these files: ModuleNotFoundError: strata",
		"!":                            "it gave no reason",
		"Traceback":                    "cannot be read",
		`{"builds":`:                   "cannot be read",
		`{"message":"hello"}`:          "cannot be read",
	} {
		r.answers[name] = line
		n := len(r.scans)
		for range 2 {
			if got := r.scan(t, g)[0]; len(got.Builds) != 0 || !strings.Contains(got.Reason, want) {
				t.Errorf("%q: %+v, want %q", line, got, want)
			}
		}
		if len(r.scans) != n+2 {
			t.Errorf("%q was kept", line)
		}
	}
}

func TestScanFailures(t *testing.T) {
	r := newScanRig(t)
	g := []Group{r.put(t, "unknown", "u")}
	r.eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) { return true, 1, []string{"sh: no such file"} }
	if _, err := r.scanner.Scan(context.Background(), r.eng, r.place, testImage, g); err == nil || !strings.Contains(err.Error(), "(exit code 1):\nsh: no such file") {
		t.Errorf("a failed container: %v", err)
	}
	r.clean(t)

	r.eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) { return false, 0, nil }
	old := scanTimeout
	scanTimeout = 50 * time.Millisecond
	defer func() { scanTimeout = old }()
	if _, err := r.scanner.Scan(context.Background(), r.eng, r.place, testImage, g); err == nil || !strings.Contains(err.Error(), "within 50ms") {
		t.Errorf("a container that does not end: %v", err)
	}
	r.clean(t)

	// A scan waits for the one before it, as long as its caller does.
	unlock, err := r.scanner.lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := r.scanner.Scan(ctx, r.eng, r.place, testImage, g); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second scan at the same time: %v", err)
	}
	unlock()

	// Without files to look at, there is no container.
	r.eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) { t.Error("a container ran"); return true, 0, nil }
	if found := r.scan(t, Group{{Path: "none.gguf"}}); found[0].Reason == "" {
		t.Errorf("a missing file: %+v", found)
	}
	r.scan(t)
}

// gguf makes a GGUF file with a header, whose size a saved answer has.
func (r *scanRig) gguf(t *testing.T, name, arch string, size int64, tensors ...string) string {
	t.Helper()
	var b gguftest.Builder
	b.String("general.architecture", arch)
	for _, tensor := range tensors {
		b.Tensor(tensor, []uint64{1}, gguftest.F32, 0)
	}
	putFile(t, r.place.ModelsDir, name, size, b.Bytes()...)
	return filepath.Join(r.place.ModelsDir, filepath.FromSlash(name))
}

func TestLibrary(t *testing.T) {
	r := newScanRig(t)
	reg := models.NewRegistry(t.TempDir(), r.place.ModelsDir)
	add := func(id, file, arch string) {
		t.Helper()
		if err := reg.Add(&models.Model{ID: id, ModelID: id, FilePath: filepath.Join(r.place.ModelsDir, file), Arch: arch}); err != nil {
			t.Fatal(err)
		}
	}
	const own = "Qwen4-35B-A3B-"
	r.put(t, "qwen4", "u--q/Q4")
	add("qwen4", "u--q/Q4/"+own+"UD-Q4_K_XL-00001-of-00002.gguf", "qwen4exp")
	image := r.gguf(t, "u--q/mmproj-BF16.gguf", "clip", 902822144)
	cfg, err := reg.GetConfig("qwen4")
	if err != nil {
		t.Fatal(err)
	}
	cfg.MmprojPath = image
	if err := reg.SetConfig("qwen4", cfg); err != nil {
		t.Fatal(err)
	}
	r.put(t, "glimmer", "u--g")
	add("glimmer", "u--g/Muse-Glimmer-1.5-30B-UD-Q4_K_XL.gguf", "muse-glimmer")
	r.put(t, "unknown", "x--y")
	add("other", "x--y/Some-Model-Q4_K_M.gguf", "llama")
	// Left out: an incomplete model, and one that toolchest cannot read.
	putFile(t, r.place.ModelsDir, "z/half-00001-of-00002.gguf", 5)
	add("half", "z/half-00001-of-00002.gguf", "llama")
	putFile(t, r.place.ModelsDir, "z/odd.gguf", 5)
	add("odd", "z/odd.gguf", "")

	// Downloads: Strata's own builds with their table, which is a GGUF, and
	// without tokenizer files; and what Strata made itself.
	for _, f := range readFixture(t, "packs") {
		if strings.HasSuffix(f.Name, ".gguf") {
			r.gguf(t, "strata/n--q/"+f.Name, "qwen4exp", f.Bytes, "per_layer_token_embd.weight")
		} else {
			putFile(t, r.place.ModelsDir, "strata/n--q/"+f.Name, f.Bytes)
		}
	}
	putFile(t, r.place.ModelsDir, "strata/n--q/"+own+"Ultra.strata.part", 5)
	putFile(t, r.place.ModelsDir, "strata/prepared/key/models/trunk40.gguf", 5)
	putFile(t, r.place.ModelsDir, "strata/.cache/x.strata", 5)

	library := func() Library {
		t.Helper()
		lib, err := r.scanner.Library(context.Background(), r.eng, r.place, testImage, reg)
		if err != nil {
			t.Fatal(err)
		}
		r.clean(t)
		return lib
	}
	lib := library()
	pack := func(name string) string {
		return "qwen4-35b-a3b/" + name + " stopped model=strata/n--q/" + own + name + ".strata table=strata/n--q/" + own + "PLE-Q4.gguf image=strata/n--q/" + own + "Vision.strata draft=strata/n--q/" + own + "MTP.strata" +
			" tokenizer!tokenizer.json tokenizer!tokenizer_config.json tokenizer!chat_template.jinja tokenizer!generation_config.json"
	}
	const glimmer = "glimmer/UD-Q4_K_XL model=u--g/Muse-Glimmer-1.5-30B-UD-Q4_K_XL.gguf"
	want := []string{
		pack("Balanced"), pack("Compact"),
		"qwen4-35b-a3b/UD-Q4_K_XL model=u--q/Q4/" + own + "UD-Q4_K_XL-00001-of-00002.gguf table=u--q/Q4/" + own + "UD-Q4_K_XL-00002-of-00002.gguf image=u--q/mmproj-BF16.gguf",
		glimmer + " image?mmproj-Muse-Glimmer-1.5-30B-Q8_0.gguf draft?dflash-Muse-Glimmer-1.5-30B-Q4_K.gguf",
	}
	if got := shorts(lib.Builds); !slices.Equal(got, want) {
		t.Errorf("builds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if lib.Image != testImage || len(lib.Unknown) != 1 || lib.Unknown[0].Path != "x--y/Some-Model-Q4_K_M.gguf" || !strings.Contains(lib.Unknown[0].Reason, "does not know") {
		t.Errorf("image %s, unknown %+v", lib.Image, lib.Unknown)
	}
	if library(); len(r.scans) != 1 {
		t.Errorf("containers %q, want one", r.scans)
	}

	// A downloaded draft model completes the model of the library. One of
	// another size does not.
	const draft = "dflash-Muse-Glimmer-1.5-30B-Q4_K.gguf"
	r.gguf(t, "strata/a--old/"+draft, "dflash", 77)
	if library(); len(r.scans) != 1 {
		t.Errorf("containers %q, want none for a file of another size", r.scans)
	}
	r.gguf(t, "strata/i--g/"+draft, "dflash", 1645665280)
	want[3] = glimmer + " draft=strata/i--g/" + draft + " image?mmproj-Muse-Glimmer-1.5-30B-Q8_0.gguf"
	for range 2 {
		if got := shorts(library().Builds); !slices.Equal(got, want) {
			t.Errorf("builds\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	if len(r.scans) != 2 || !slices.Equal(r.scans[1], []string{draft + " Muse-Glimmer-1.5-30B-UD-Q4_K_XL.gguf"}) &&
		!slices.Equal(r.scans[1], []string{"Muse-Glimmer-1.5-30B-UD-Q4_K_XL.gguf " + draft}) {
		t.Errorf("containers %q, want one more for the model with its draft model", r.scans)
	}

	// The answers about files that are gone are removed.
	answers := func() int {
		var c scanCache
		text, _ := os.ReadFile(filepath.Join(r.place.DataDir, "strata", "scan.json"))
		if err := json.Unmarshal(text, &c); err != nil {
			t.Fatal(err)
		}
		return len(c.Answers)
	}
	before := answers()
	if err := os.RemoveAll(filepath.Join(r.place.ModelsDir, "strata")); err != nil {
		t.Fatal(err)
	}
	if lib := library(); len(lib.Builds) != 2 || before != 6 || answers() != 3 {
		t.Errorf("%d builds, %d answers before and %d after; want 2, 6 and 3", len(lib.Builds), before, answers())
	}
}

// A download folder with GGUF models: each is looked at with the companion
// files, and never with another model. A model in a folder of the repo gets
// the companion files of the repo too.
func TestDownloadGroups(t *testing.T) {
	r := newScanRig(t)
	const dir = "strata/o--r/"
	r.gguf(t, dir+"a-Q4.gguf", "inkling2", 100, "blk.0.attn_q.weight")
	r.gguf(t, dir+"a-Q8.gguf", "inkling2", 200, "blk.0.attn_q.weight")
	r.gguf(t, dir+"b-00001-of-00002.gguf", "qwen4exp", 300)
	r.gguf(t, dir+"b-00002-of-00002.gguf", "qwen4exp", 301, "per_layer_token_embd.weight")
	r.gguf(t, dir+"c-00001-of-00003.gguf", "qwen4exp", 302)
	r.gguf(t, dir+"mmproj-a.gguf", "clip", 400)
	r.gguf(t, dir+"draft.gguf", "dflash", 500, "blk.0.attn_q.weight")
	r.gguf(t, dir+"table.gguf", "qwen4exp", 600, "per_layer_token_embd.weight")
	putFile(t, r.place.ModelsDir, dir+"broken.gguf", 9)
	putFile(t, r.place.ModelsDir, dir+"README.md", 9)
	putFile(t, r.place.ModelsDir, dir+"sub/x.strata", 9)
	putFile(t, r.place.ModelsDir, dir+"sub/x-v3.strata", 10)

	groups, have := downloadGroups(r.place.ModelsDir)
	var got []string
	for _, g := range groups {
		var names []string
		for _, f := range g {
			names = append(names, fmt.Sprintf("%s:%s:%d", strings.TrimPrefix(f.Path, dir), f.Role, f.Size))
		}
		got = append(got, strings.Join(names, " "))
	}
	slices.Sort(got)
	const with = " table.gguf::600 draft.gguf:draft:500 mmproj-a.gguf:image:400"
	want := []string{"a-Q4.gguf:model:100" + with, "a-Q8.gguf:model:200" + with, "b-00001-of-00002.gguf:model:300 b-00002-of-00002.gguf:model:301" + with, "broken.gguf:model:9" + with,
		"sub/x-v3.strata::10 table.gguf::600 draft.gguf::500 mmproj-a.gguf::400", "sub/x.strata::9 table.gguf::600 draft.gguf::500 mmproj-a.gguf::400"}
	if !slices.Equal(got, want) {
		t.Errorf("groups\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(have) != 11 {
		t.Errorf("%d files can complete a model, want 11: %+v", len(have), have)
	}
}

// Strata's scan names one draft file of Glimmer, and its setup takes the
// others too.
func TestLibraryOtherDraftFile(t *testing.T) {
	r := newScanRig(t)
	reg := models.NewRegistry(t.TempDir(), r.place.ModelsDir)
	const model = "Muse-Glimmer-1.5-30B-UD-Q4_K_XL.gguf"
	r.put(t, "glimmer", "u--g")
	if err := reg.Add(&models.Model{ID: "g", ModelID: "g", FilePath: filepath.Join(r.place.ModelsDir, "u--g", model), Arch: "muse-glimmer"}); err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile("testdata/scan/glimmer.json")
	for _, draft := range []string{"dflash-Muse-Glimmer-1.5-30B-Q4_K_M.gguf", "dflash-Muse-Glimmer-2.0-30B-Q4_K_M.gguf"} {
		r.answers[model+" "+draft] = strings.TrimSpace(string(text))
	}
	builds := func() string {
		t.Helper()
		lib, err := r.scanner.Library(context.Background(), r.eng, r.place, testImage, reg)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(shorts(lib.Builds), "\n")
	}
	const start, end = "glimmer/UD-Q4_K_XL model=u--g/" + model, " image?mmproj-Muse-Glimmer-1.5-30B-Q8_0.gguf draft?dflash-Muse-Glimmer-1.5-30B-Q4_K.gguf"
	r.gguf(t, "strata/x/dflash-Muse-Glimmer-2.0-30B-Q4_K_M.gguf", "dflash", 70)
	if got := builds(); got != start+end {
		t.Errorf("the draft file of another model: %s", got)
	}
	r.gguf(t, "strata/y/dflash-Muse-Glimmer-1.5-30B-Q4_K_M.gguf", "dflash", 70)
	if got, want := builds(), start+" draft=strata/y/dflash-Muse-Glimmer-1.5-30B-Q4_K_M.gguf"+end; got != want {
		t.Errorf("builds\n%s\nwant\n%s", got, want)
	}
}
