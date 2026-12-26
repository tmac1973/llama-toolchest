package basalt

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// qwen4 is an instance with the pack that was tested.
func qwen4() Instance {
	return Instance{
		ID: "bas0", GPU: 0, Image: DefaultImage,
		Models: []ModelEntry{{Name: "qwen4", File: "o--r/Qwen4.basalt", MaxContext: 131072, KV: "int8", Vision: VisionDynamic}},
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	if _, err := os.Stat(StorePath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an empty store wrote a file")
	}
	added, err := s.Add(qwen4())
	if err != nil {
		t.Fatal(err)
	}
	if len(added.APIKey) < 40 {
		t.Errorf("API key has %d characters: want a random key", len(added.APIKey))
	}
	if fi, err := os.Stat(StorePath(dir)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("store file: %v, mode %v; want 0600", err, fi.Mode().Perm())
	}
	if _, err := s.Add(qwen4()); !errors.Is(err, ErrIDTaken) {
		t.Errorf("second add: %v", err)
	}

	// An update without a key keeps the stored one.
	upd := qwen4()
	upd.GPU, upd.Models[0].MaxContext = 1, 4096
	if got, err := s.Update(upd); err != nil || got.APIKey != added.APIKey {
		t.Fatalf("update: %v, key kept %v", err, got.APIKey == added.APIKey)
	}

	s2 := Load(dir)
	got, err := s2.Instance("bas0")
	if err != nil || got.GPU != 1 || got.APIKey != added.APIKey || got.Models[0].MaxContext != 4096 {
		t.Fatalf("reloaded = %+v, %v", got, err)
	}
	if inst, ok := s2.ModelOwner("qwen4"); !ok || inst.ID != "bas0" {
		t.Errorf("ModelOwner = %+v, %v", inst, ok)
	}
	if _, ok := s2.ModelOwner(""); ok {
		t.Error("ModelOwner found an empty name")
	}

	// Copies out of the store do not write into it.
	s2.Instances()[0].Models[0].Name = "changed"
	if inst, _ := s2.Instance("bas0"); inst.Models[0].Name != "qwen4" {
		t.Error("changing a listed instance changed the store")
	}

	// A model name another instance serves is refused, on an add and on a
	// rename.
	other := qwen4()
	other.ID = "bas1"
	if _, err := s2.Add(other); err == nil || !strings.Contains(err.Error(), `already served by Basalt instance "bas0"`) {
		t.Errorf("clashing name: %v", err)
	}
	other.Models[0].Name = "second"
	if _, err := s2.Add(other); err != nil {
		t.Fatal(err)
	}
	clash := qwen4()
	clash.ID = "bas2"
	if _, err := s2.Rename("bas1", clash); err == nil || !strings.Contains(err.Error(), "already served") {
		t.Errorf("rename with a clashing name: %v", err)
	}
	clash.ID = "bas1"
	if _, err := s2.Rename("bas0", clash); !errors.Is(err, ErrIDTaken) {
		t.Errorf("rename to a taken name: %v", err)
	}

	// A rename keeps the key, the models and the place in the list.
	clash.ID = "main"
	if got, err := s2.Rename("bas0", clash); err != nil || got.ID != "main" || got.APIKey != added.APIKey {
		t.Errorf("rename: %v, ID %q", err, got.ID)
	}
	if list := s2.Instances(); len(list) != 2 || list[0].ID != "main" {
		t.Errorf("after the rename: %+v", list)
	}

	if err := s2.Delete("main"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Delete("main"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	if _, err := s2.Update(qwen4()); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a deleted instance: %v", err)
	}
}

// The keys that Radiance's store also has are the same.
func TestStoreJSONKeys(t *testing.T) {
	dir := t.TempDir()
	inst := goldenInstance()
	inst.Port, inst.PrevImage, inst.AutoStart, inst.IdleStopMin, inst.Locked = 8095, "old", true, 5, true
	inst.Models[0].Curated = "c"
	if _, err := Load(dir).Add(inst); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(StorePath(dir))
	for _, key := range []string{`"schema_version": 1`, `"id"`, `"gpu"`, `"port": 8095`, `"image"`, `"prev_image"`, `"auto_start": true`,
		`"idle_stop_min": 5`, `"locked": true`, `"api_key"`, `"extra_json"`, `"name"`, `"file"`, `"max_context": 131072`, `"kv"`, `"vision"`, `"curated"`} {
		if !bytes.Contains(raw, []byte(key)) {
			t.Errorf("basalt.json lacks %s:\n%s", key, raw)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := Validate(qwen4()); err != nil {
		t.Fatalf("a good instance: %v", err)
	}
	if err := Validate(goldenInstance()); err != nil {
		t.Fatalf("a good instance with extra settings: %v", err)
	}
	server := func(settings string) func(*Instance) {
		return func(i *Instance) { i.ExtraJSON = `{"server": {` + settings + `}}` }
	}
	entry := func(settings string) func(*Instance) {
		return func(i *Instance) { i.Models[0].ExtraJSON = settings }
	}
	file := func(f string) func(*Instance) { return func(i *Instance) { i.Models[0].File = f } }
	for _, c := range []struct {
		name string
		mod  func(*Instance)
		want string
	}{
		{"bad ID", func(i *Instance) { i.ID = "Bas 0" }, "lowercase letters"},
		{"no ID", func(i *Instance) { i.ID = "" }, "lowercase letters"},
		{"ID with a folder", func(i *Instance) { i.ID = "a/b" }, "lowercase letters"},
		{"ID is the folder above", func(i *Instance) { i.ID = ".." }, "needs a letter"},
		{"ID is the folder itself", func(i *Instance) { i.ID = "." }, "needs a letter"},
		{"negative GPU", func(i *Instance) { i.GPU = -1 }, "does not exist"},
		{"bad port", func(i *Instance) { i.Port = 70000 }, "not a port number"},
		{"negative idle stop", func(i *Instance) { i.IdleStopMin = -1 }, "idle stop"},
		{"no image", func(i *Instance) { i.Image = " " }, "choose an image"},
		{"no models", func(i *Instance) { i.Models = nil }, "at least one model"},
		{"name with space", func(i *Instance) { i.Models[0].Name = "a b" }, "spaces or commas"},
		{"name twice", func(i *Instance) { i.Models = append(i.Models, i.Models[0]) }, "used twice"},
		{"no file", file(""), "choose a model file"},
		{"file outside", file("../x.basalt"), "not a path inside"},
		{"file outside, later", file("a/../../x.basalt"), "not a path inside"},
		{"absolute file", file("/x.basalt"), "not a path inside"},
		{"file path not clean", file("a//x.basalt"), "not a path inside"},
		{"other file", file("x.gguf"), "not a .basalt file"},
		{"unfinished file", file("x.basalt.part"), "not a .basalt file"},
		{"negative context", func(i *Instance) { i.Models[0].MaxContext = -1 }, "context may not be negative"},
		{"two KV words", func(i *Instance) { i.Models[0].KV = "int8 bf16" }, "must be one word"},
		{"unknown vision", func(i *Instance) { i.Models[0].Vision = "gpu" }, "off, dynamic or cpu"},

		{"broken JSON", func(i *Instance) { i.ExtraJSON = `{"server": ` }, "instance settings: not valid JSON"},
		{"two objects", func(i *Instance) { i.ExtraJSON = `{} {}` }, "text after the object"},
		{"a list", func(i *Instance) { i.ExtraJSON = `[]` }, "must be a JSON object"},
		{"null", func(i *Instance) { i.ExtraJSON = `null` }, "must be a JSON object"},
		{"models in JSON", func(i *Instance) { i.ExtraJSON = `{"models": []}` }, `not "models"`},
		{"version in JSON", func(i *Instance) { i.ExtraJSON = `{"version": 1}` }, `not "version"`},
		{"server is not an object", func(i *Instance) { i.ExtraJSON = `{"server": null}` }, `"server" must be a JSON object`},
		{"host", server(`"host": "::"`), "server.host may not be set: llama-toolchest sets it"},
		{"port", server(`"port": 1`), "server.port may not be set"},
		{"listen-fd", server(`"listen-fd": 3`), "server.listen-fd may not be set"},
		{"web-host", server(`"web-host": "::"`), "server.web-host may not be set"},
		{"web-port", server(`"web-port": 1`), "server.web-port may not be set"},
		{"lazy", server(`"lazy": false`), "server.lazy may not be set"},
		{"max-loaded-models", server(`"max-loaded-models": 2`), "server.max-loaded-models may not be set: an instance has one GPU"},
		{"key in the file", server(`"api-key-file": "/x"`), "server.api-key-file may not be set"},
		{"engine GPU", func(i *Instance) { i.ExtraJSON = `{"engine": {"gpu": 1}}` }, "engine.gpu may not be set"},

		// Basalt reads all of these as the same setting.
		{"underscore", server(`"Listen_FD": 3`), "server.Listen_FD may not be set"},
		{"with dashes", server(`" --port": 1`), "may not be set"},
		{"other key spelling", server(`"apiKey": "x"`), "server.apiKey may not be set"},

		{"model settings are a list", entry(`[]`), "model qwen4: settings: must be a JSON object"},
		{"alias", entry(`{"alias": "x"}`), "alias may not be set: use the name field"},
		{"model", entry(`{"model": "x"}`), "model may not be set: use the file field"},
		{"max-context", entry(`{"max_context": 1}`), "max_context may not be set: use the context field"},
		{"kv", entry(`{"kv": "int8"}`), "kv may not be set: use the KV cache field"},
		{"vision", entry(`{"vision": "cpu"}`), "vision may not be set: use the image input field"},
		{"gpu", entry(`{"gpu": 1}`), "gpu may not be set: the instance sets it"},
	} {
		inst := qwen4()
		c.mod(&inst)
		if err := Validate(inst); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want %q", c.name, err, c.want)
		}
	}
}

// goldenInstance has two models and extra settings on both levels.
// testdata/basalt_config.json is its config, which the 0.11.0 image's
// "basalt config check" accepts.
func goldenInstance() Instance {
	return Instance{
		ID: "bas0", Image: DefaultImage, APIKey: "secret",
		ExtraJSON: `{"server": {"max-queue": 4, "queue-timeout": 30.50}, "engine": {"ram-reserve-mib": 4096}}`,
		Models: []ModelEntry{
			{Name: "qwen4", File: "jesdga--Qwen4-35B-A3B-Basalt/Qwen4-35B-A3B-NVFP4.basalt", MaxContext: 131072, KV: "int8", Vision: VisionDynamic,
				ExtraJSON: `{"idle-unload": 600, "temperature": 0.7}`},
			{Name: "org/q4<small>", File: "small.basalt"},
		},
	}
}

func TestWriteConfigGolden(t *testing.T) {
	got, err := WriteConfig(goldenInstance())
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "basalt_config.json")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		os.WriteFile(golden, got, 0o644)
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if bytes.Contains(got, []byte("secret")) {
		t.Error("the config holds the API key")
	}
	for range 20 {
		if again, _ := WriteConfig(goldenInstance()); !bytes.Equal(got, again) {
			t.Fatal("the same instance gave other bytes")
		}
	}
}

func TestPrepare(t *testing.T) {
	data := t.TempDir()
	dir := Dir(data, "bas0")
	if dir != filepath.Join(data, "basalt", "bas0") {
		t.Fatalf("Dir = %s", dir)
	}
	// An old folder with an open mode, and a link where the key goes.
	outside := filepath.Join(data, "outside")
	os.WriteFile(outside, []byte("keep"), 0o644)
	os.MkdirAll(dir, 0o755)
	os.Symlink(outside, filepath.Join(dir, KeyFile))

	inst := goldenInstance()
	// The tests' own user: a change to it is always allowed.
	if err := Prepare(dir, inst, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	want, _ := WriteConfig(inst)
	for name, content := range map[string]string{ConfigFile: string(want), KeyFile: "secret\n"} {
		p := filepath.Join(dir, name)
		got, err := os.ReadFile(p)
		if err != nil || string(got) != content {
			t.Errorf("%s = %q, %v", name, got, err)
		}
		if fi, err := os.Lstat(p); err != nil || fi.Mode() != 0o600 {
			t.Errorf("%s: %v, %v; want a file with mode 0600", name, fi.Mode(), err)
		}
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", fi.Mode())
	}
	if got, _ := os.ReadFile(outside); string(got) != "keep" {
		t.Errorf("the link's target now has %q", got)
	}
	if left, _ := os.ReadDir(dir); len(left) != 2 {
		t.Errorf("files in the folder: %v", left)
	}
	if err := Prepare(Dir(data, "new"), inst, -1, -1); err != nil {
		t.Errorf("a new folder, owner unchanged: %v", err)
	}
}

func TestMoveAndRemoveDir(t *testing.T) {
	data := t.TempDir()
	file := func(id string) string { return filepath.Join(Dir(data, id), "f") }
	for _, id := range []string{"a", "taken"} {
		os.MkdirAll(Dir(data, id), 0o755)
		os.WriteFile(file(id), []byte(id), 0o644)
	}
	if err := MoveDir(data, "a", "taken"); err == nil {
		t.Error("moved over a folder that is there")
	}
	if got, _ := os.ReadFile(file("taken")); string(got) != "taken" {
		t.Errorf("the folder that was there has %q", got)
	}
	if err := MoveDir(data, "a", "b"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file("b")); string(got) != "a" {
		t.Errorf("the moved folder has %q", got)
	}
	if err := MoveDir(data, "never-ran", "c"); err != nil {
		t.Errorf("an instance without a folder: %v", err)
	}
	// Names that are not a folder of their own.
	for _, id := range []string{"", ".", "..", "../x", "a/b"} {
		if MoveDir(data, "b", id) == nil || MoveDir(data, id, "d") == nil || RemoveDir(data, id) == nil {
			t.Errorf("the ID %q was accepted", id)
		}
	}
	if err := RemoveDir(data, "b"); err != nil {
		t.Error(err)
	}
	if err := RemoveDir(data, "b"); err != nil {
		t.Errorf("a folder that is gone: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(data, "basalt")); len(left) != 1 || left[0].Name() != "taken" {
		t.Errorf("folders left: %v", left)
	}
}

func TestParallel(t *testing.T) {
	entry := func(extra string) Instance { return Instance{Models: []ModelEntry{{Name: "m", ExtraJSON: extra}}} }
	both := entry(`{"max-running": 8}`)
	both.ExtraJSON = `{"engine": {"max-running": 3}}`
	all := entry("")
	all.ExtraJSON = `{"engine": {"max_running": 3}}`
	for _, tc := range []struct {
		name string
		inst Instance
		want int
	}{
		{"Basalt's default", entry(""), 1},
		{"the model's", entry(`{"max-running": 4}`), 4},
		{"with an underscore", entry(`{"max_running": 4}`), 4},
		{"as text", entry(`{"max-running": "4"}`), 4},
		{"not a count", entry(`{"max-running": 0}`), 1},
		{"for all models", all, 3},
		{"the model's before the one for all", both, 8},
		{"no such model", Instance{}, 1},
	} {
		if got := tc.inst.Parallel("m"); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestNeedsRestart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Instance)
		want   bool
	}{
		{"nothing", func(*Instance) {}, false},
		{"toolchest's own settings", func(i *Instance) { i.AutoStart, i.Locked, i.IdleStopMin, i.PrevImage = true, true, 5, "x" }, false},
		{"spaces in the extra settings", func(i *Instance) { i.ExtraJSON = strings.ReplaceAll(i.ExtraJSON, " ", "") }, false},
		{"name", func(i *Instance) { i.ID = "other" }, true},
		{"GPU", func(i *Instance) { i.GPU = 1 }, true},
		{"port", func(i *Instance) { i.Port = 8099 }, true},
		{"image", func(i *Instance) { i.Image = "basalt:2" }, true},
		{"key", func(i *Instance) { i.APIKey = "other" }, true},
		{"a model's context", func(i *Instance) { i.Models[0].MaxContext = 8192 }, true},
		{"the extra settings", func(i *Instance) { i.ExtraJSON = "" }, true},
	} {
		now := goldenInstance()
		tc.change(&now)
		if got := NeedsRestart(goldenInstance(), now); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestListModelFiles(t *testing.T) {
	models := t.TempDir()
	write := func(rel string, size int) {
		p := filepath.Join(models, "basalt", rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, make([]byte, size), 0o644)
	}
	write("o--repo/b.basalt", 10)
	write("loose.basalt", 5)
	write("o--repo/README.md", 1)
	write("o--repo/c.basalt.part", 1)
	write("o--repo/.hidden.basalt", 1)
	write(".cache/d.basalt", 1)
	write("a/b/deep.basalt", 1)
	// A pack in two parts, one of which is not there in full, and a pack
	// whose second download did not replace the file yet.
	write("two/big-01.basalt", 7)
	write("two/big-02.basalt.part", 3)
	write("two/old.basalt", 4)
	write("two/old.basalt.part", 2)
	os.MkdirAll(filepath.Join(models, "basalt", "folder.basalt"), 0o755)
	os.Symlink("b.basalt", filepath.Join(models, "basalt", "o--repo", "link.basalt"))
	os.Symlink("missing", filepath.Join(models, "basalt", "o--repo", "broken.basalt"))
	one := func(path string, size int64, unfinished bool) ModelFile {
		return ModelFile{Path: path, Files: []string{path}, SizeBytes: size, Unfinished: unfinished}
	}
	want := []ModelFile{
		one("a/b/deep.basalt", 1, false), one("loose.basalt", 5, false),
		one("o--repo/b.basalt", 10, false), one("o--repo/c.basalt", 1, true), one("o--repo/link.basalt", 10, false),
		{Path: "two/big-01.basalt", Files: []string{"two/big-01.basalt", "two/big-02.basalt"}, SizeBytes: 10, Unfinished: true},
		one("two/old.basalt", 4, false),
	}
	if got := ListModelFiles(models); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got := ListModelFiles(filepath.Join(models, "none")); len(got) != 0 {
		t.Errorf("missing folder: %+v", got)
	}
}

// The files of a pack in parts count once. A file that only looks like a
// part stays a pack of its own.
func TestPacks(t *testing.T) {
	got := Packs([]string{
		"x/A-02.basalt", "x/A-01.basalt", "x/A-03.basalt", "x/A-05.basalt", "x/A-UD-IQ1_M.basalt",
		"y/A-02.basalt", "B-01.basalt", "C-02.basalt",
	})
	want := [][]string{
		{"x/A-01.basalt", "x/A-02.basalt", "x/A-03.basalt"}, {"x/A-05.basalt"}, {"x/A-UD-IQ1_M.basalt"},
		{"y/A-02.basalt"}, {"B-01.basalt"}, {"C-02.basalt"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// Each curated pack makes a valid instance, and is found by its file in
// any folder.
func TestCurated(t *testing.T) {
	for _, c := range CuratedModels() {
		inst := qwen4()
		inst.Models = []ModelEntry{c.Entry}
		if err := Validate(inst); err != nil {
			t.Errorf("%s: %v", c.ID, err)
		}
		if want := strings.ReplaceAll(c.Repo, "/", "--") + "/" + c.File; c.Entry.File != want || c.Entry.Curated != c.ID {
			t.Errorf("%s: entry %+v, want the file %s", c.ID, c.Entry, want)
		}
		for _, file := range []string{c.Entry.File, filepath.Base(c.File)} {
			if got, ok := FindCurated(file, c.SizeBytes); !ok || got.ID != c.ID {
				t.Errorf("FindCurated(%s) = %q, %v", file, got.ID, ok)
			}
		}
		if _, ok := FindCurated(c.File, c.SizeBytes-1); ok {
			t.Errorf("%s: a file with another size was found", c.ID)
		}
	}
	if _, ok := FindCurated("other.basalt", 34_384_266_513); ok {
		t.Error("a file with another name was found")
	}
}
