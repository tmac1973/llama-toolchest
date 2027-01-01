package radiance

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func inkling() Instance {
	return Instance{
		ID: "rad0", GPUs: []int{0}, Image: "stilldeadcode/radiance:2.4.1",
		Models: []ModelEntry{{
			Name: "inkling-2-mini", File: "StillDeadcode--inkling-2-mini-iq4r-v4/inkling-2-mini-iq4r-v4.rad",
			TP: 1, MaxModelLen: 65536, ExtraYAML: "kv-cache-dtype: i8\nnum-speculative-tokens: 7\n",
		}},
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	if _, err := os.Stat(StorePath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an empty store wrote a file")
	}
	added, err := s.Add(inkling())
	if err != nil {
		t.Fatal(err)
	}
	if len(added.APIKey) < 40 {
		t.Errorf("API key %q: want a random key", added.APIKey)
	}
	if fi, err := os.Stat(StorePath(dir)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("store file: %v, mode %v; want 0600", err, fi.Mode().Perm())
	}
	if _, err := s.Add(inkling()); !errors.Is(err, ErrIDTaken) {
		t.Errorf("second add: %v", err)
	}

	// An update without a key keeps the stored one.
	upd := inkling()
	upd.GPUs = []int{1}
	if got, err := s.Update(upd); err != nil || got.APIKey != added.APIKey {
		t.Fatalf("update: %v, key kept %v", err, got.APIKey == added.APIKey)
	}

	s2 := Load(dir)
	got, err := s2.Instance("rad0")
	if err != nil || got.GPUs[0] != 1 || got.APIKey != added.APIKey || got.Models[0].MaxModelLen != 65536 {
		t.Fatalf("reloaded = %+v, %v", got, err)
	}
	if inst, ok := s2.ModelOwner("inkling-2-mini"); !ok || inst.ID != "rad0" {
		t.Errorf("ModelOwner = %+v, %v", inst, ok)
	}
	if _, ok := s2.ModelOwner("other"); ok {
		t.Error("ModelOwner found an unknown name")
	}

	// Copies out of the store do not write into it.
	list := s2.Instances()
	list[0].GPUs[0] = 7
	list[0].Models[0].Name = "changed"
	if inst, _ := s2.Instance("rad0"); inst.GPUs[0] != 1 || inst.Models[0].Name != "inkling-2-mini" {
		t.Error("changing a listed instance changed the store")
	}

	// A model name another instance serves is refused.
	other := inkling()
	other.ID = "rad1"
	if _, err := s2.Add(other); err == nil || !strings.Contains(err.Error(), `already served by Radiance instance "rad0"`) {
		t.Errorf("clashing name: %v", err)
	}

	if err := s2.Delete("rad0"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Delete("rad0"); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	if _, err := s2.Update(inkling()); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a deleted instance: %v", err)
	}
}

// The JSON keys are snake_case, as the plan's field test edits them by
// hand.
func TestStoreJSONKeys(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	inst := inkling()
	inst.AllowIOURing, inst.AutoStart, inst.PrevImage = true, true, "stilldeadcode/radiance:2.4.0"
	if _, err := s.Add(inst); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(StorePath(dir))
	for _, key := range []string{`"schema_version": 1`, `"gpus"`, `"image"`, `"prev_image"`, `"allow_io_uring": true`,
		`"auto_start": true`, `"api_key"`, `"max_model_len": 65536`, `"extra_yaml"`, `"tp": 1`, `"file"`} {
		if !bytes.Contains(raw, []byte(key)) {
			t.Errorf("radiance.json lacks %s:\n%s", key, raw)
		}
	}
}

func TestValidate(t *testing.T) {
	mod := func(f func(*Instance)) Instance {
		inst := inkling()
		inst.APIKey = "k"
		f(&inst)
		return inst
	}
	cases := []struct {
		name string
		inst Instance
		want string
	}{
		{"bad ID", mod(func(i *Instance) { i.ID = "Rad 0" }), "lowercase letters"},
		{"ID is the radiance folder", mod(func(i *Instance) { i.ID = "." }), `instance name "." needs a letter or a digit`},
		{"ID is the data folder", mod(func(i *Instance) { i.ID = ".." }), `instance name ".." needs a letter or a digit`},
		{"no GPU", mod(func(i *Instance) { i.GPUs = nil }), "at least one GPU"},
		{"negative GPU", mod(func(i *Instance) { i.GPUs = []int{-1} }), "does not exist"},
		{"GPU twice", mod(func(i *Instance) { i.GPUs = []int{1, 1} }), "listed twice"},
		{"bad port", mod(func(i *Instance) { i.Port = 70000 }), "not a port number"},
		{"no image", mod(func(i *Instance) { i.Image = " " }), "choose an image"},
		{"no models", mod(func(i *Instance) { i.Models = nil }), "at least one model"},
		{"server in YAML", mod(func(i *Instance) { i.ExtraYAML = "server:\n  port: 9000\n" }), `may not set "server.port": llama-toolchest sets it`},
		{"server with kernels and more", mod(func(i *Instance) { i.ExtraYAML = "server: {kernels: x, port: 1}" }), `may not set "server.port"`},
		{"server not a mapping", mod(func(i *Instance) { i.ExtraYAML = "server: 5" }), `may not set "server": llama-toolchest sets it, but for server.kernels`},
		{"empty kernel order", mod(func(i *Instance) { i.ExtraYAML = "server: {kernels: ' , '}" }), "server.kernels must name kernel libraries"},
		{"kernel order of numbers", mod(func(i *Instance) { i.ExtraYAML = "server: {kernels: [a, 1]}" }), "server.kernels must name kernel libraries"},
		{"cards in YAML", mod(func(i *Instance) { i.ExtraYAML = "cards: all\n" }), `may not set "cards"`},
		{"YAML not a mapping", mod(func(i *Instance) { i.ExtraYAML = "- a\n- b\n" }), "mapping"},
		{"broken YAML", mod(func(i *Instance) { i.ExtraYAML = "memory: [\n" }), "instance YAML"},
		{"name with space", mod(func(i *Instance) { i.Models[0].Name = "a b" }), "spaces or commas"},
		{"empty name", mod(func(i *Instance) { i.Models[0].Name = "" }), "spaces or commas"},
		{"name twice", mod(func(i *Instance) { i.Models = append(i.Models, i.Models[0]) }), "used twice"},
		{"no file", mod(func(i *Instance) { i.Models[0].File = "" }), "choose a model file"},
		{"absolute file", mod(func(i *Instance) { i.Models[0].File = "/etc/passwd" }), "relative"},
		{"file escapes", mod(func(i *Instance) { i.Models[0].File = "../../config/radiance.json" }), "not a clean path"},
		{"file not clean", mod(func(i *Instance) { i.Models[0].File = "a/./b.rad" }), "not a clean path"},
		{"tp 0", mod(func(i *Instance) { i.Models[0].TP = 0 }), "tp must be from 1 to 1"},
		{"tp above GPUs", mod(func(i *Instance) { i.Models[0].TP = 2 }), "tp must be from 1 to 1"},
		{"negative context", mod(func(i *Instance) { i.Models[0].MaxModelLen = -1 }), "may not be negative"},
		{"model YAML broken", mod(func(i *Instance) { i.Models[0].ExtraYAML = "a: [" }), "model inkling-2-mini YAML"},
		{"env without =", mod(func(i *Instance) { i.Env = []string{"RADIANCE_DS41_CHAIN"} }), "NAME=value"},
		{"env bad name", mod(func(i *Instance) { i.Env = []string{"1X=1"} }), "may not start with a digit"},
		{"env sets the key", mod(func(i *Instance) { i.Env = []string{"RADIANCE_API_KEY=x"} }), "RADIANCE_API_KEY may not be set"},
		{"env moves GPUs", mod(func(i *Instance) { i.Env = []string{"HIP_VISIBLE_DEVICES=1"} }), "chooses the GPUs"},
		{"env twice", mod(func(i *Instance) { i.Env = []string{"A=1", "A=2"} }), "set twice"},
		{"env line break", mod(func(i *Instance) { i.Env = []string{"A=1\nB=2"} }), "line breaks"},
	}
	for _, c := range cases {
		err := Validate(c.inst)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want an error with %q", c.name, err, c.want)
		}
	}
	ok := mod(func(i *Instance) {
		i.GPUs = []int{0, 1}
		i.Models[0].TP = 2
		i.ExtraYAML = "memory:\n  gpu-headroom-mib: 300\n"
		i.Models = append(i.Models, ModelEntry{Name: "asr", File: "Qwen--Qwen3-ASR-1.7B", TP: 1})
		i.Env = []string{"RADIANCE_DS41_CHAIN=1", "EMPTY=", "WITH_EQUALS=a=b"}
	})
	if err := Validate(ok); err != nil {
		t.Errorf("a valid two-GPU instance: %v", err)
	}
}

// A name whose config folder is not the instance's own is refused for a
// new and for a renamed instance.
func TestStoreRefusesFolderNames(t *testing.T) {
	s := Load(t.TempDir())
	if _, err := s.Add(inkling()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		".":                                "needs a letter or a digit",
		"..":                               "needs a letter or a digit",
		filepath.Base(SeccompPath("data")): "used by llama-toolchest itself",
		"convert":                          "used by llama-toolchest itself",
	} {
		inst := inkling()
		inst.ID, inst.Models[0].Name = id, "other"
		if _, err := s.Add(inst); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("add %q: %v; want an error with %q", id, err, want)
		}
		if _, err := s.Rename("rad0", inst); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("rename to %q: %v; want an error with %q", id, err, want)
		}
	}
	if list := s.Instances(); len(list) != 1 || list[0].ID != "rad0" {
		t.Errorf("instances = %+v, want rad0 alone", list)
	}
	// Names that only look like them are fine.
	for _, id := range []string{"...", "a..b", ".a", "convert-1"} {
		inst := inkling()
		inst.ID = id
		if _, err := s.Rename(s.Instances()[0].ID, inst); err != nil {
			t.Errorf("rename to %q: %v", id, err)
		}
	}
}

// RemoveConfigDir deletes the instance's own folder and nothing else,
// whatever ID a store file has.
func TestRemoveConfigDir(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	keep := []string{
		filepath.Join(data, "config", "radiance.json"),
		filepath.Join(data, "models", "a.gguf"),
		filepath.Join(data, "radiance", "convert", "corpora", "c.jsonl"),
		filepath.Join(data, "radiance", "other", "radiance.yaml"),
		filepath.Join(filepath.Dir(data), "outside"),
		SeccompPath(data),
	}
	for _, f := range keep {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"", ".", "..", "../..", "../models", "main/../other", "other/", "convert", "seccomp-radiance.json"} {
		if err := RemoveConfigDir(data, id); err == nil {
			t.Errorf("RemoveConfigDir(%q) gave no error", id)
		}
		for _, f := range keep {
			if _, err := os.Stat(f); err != nil {
				t.Fatalf("RemoveConfigDir(%q) deleted %s", id, f)
			}
		}
	}

	if err := SaveConfig(data, "main", []byte("x")); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time there is nothing to delete
		if err := RemoveConfigDir(data, "main"); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(ConfigDir(data, "main")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("main's folder is still there: %v", err)
	}
	for _, f := range keep {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("RemoveConfigDir(main) deleted %s", f)
		}
	}
}

func TestWriteConfigOneGPU(t *testing.T) {
	inst := inkling()
	got, err := WriteConfig(inst, "0.0.0.0", 8000, "/data/models")
	if err != nil {
		t.Fatal(err)
	}
	want := `# Written by llama-toolchest for Radiance instance rad0. Changes here are
# overwritten: edit the instance on the Server page instead.
cards:
  - 0
memory:
  gpu-headroom-mib: 160
models:
  inkling-2-mini:
    kv-cache-dtype: i8
    max-model-len: 65536
    model: /data/models/rad/StillDeadcode--inkling-2-mini-iq4r-v4/inkling-2-mini-iq4r-v4.rad
    num-speculative-tokens: 7
    tp: 1
scheduler:
  load-timeout: 600s
server:
  api-key-env: RADIANCE_API_KEY
  host: 0.0.0.0
  port: 8000
`
	if string(got) != want {
		t.Errorf("config:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(string(got), inst.APIKey) && inst.APIKey != "" {
		t.Error("the API key is in the config file")
	}
	again, _ := WriteConfig(inst, "0.0.0.0", 8000, "/data/models")
	if !bytes.Equal(got, again) {
		t.Error("the same instance gave different bytes")
	}
}

func TestWriteConfigTwoGPUs(t *testing.T) {
	inst := Instance{
		ID: "rad01", GPUs: []int{2, 3}, Image: "x",
		ExtraYAML: "memory:\n  gpu-headroom-mib: 300\n  host-mib: 49152\nscheduler:\n  swap-hold: 60s\ndefaults:\n  ttl: 15m\n",
		Models: []ModelEntry{
			{Name: "big", File: "a/big.rad", TP: 2, ExtraYAML: "model: /etc/evil.rad\nmax-model-len: 1\npriority: 10\n", MaxModelLen: 200000},
			{Name: "small", File: "b/small.rad", TP: 1},
		},
	}
	got, err := WriteConfig(inst, "127.0.0.1", 8090, "/srv/models")
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	for _, want := range []string{
		"cards:\n  - 0\n  - 1\n", // renumbered from 0
		"gpu-headroom-mib: 300",  // the instance YAML wins over the default
		"host-mib: 49152",        // and adds keys
		"load-timeout: 600s",     // the default stays beside the YAML's key
		"swap-hold: 60s",
		"defaults:\n  ttl: 15m",
		"model: /srv/models/rad/a/big.rad", // never the entry YAML's model
		"max-model-len: 1",                 // the entry YAML wins over the field
		"priority: 10",
		"  small:\n    model: /srv/models/rad/b/small.rad\n    tp: 1\n",
		"host: 127.0.0.1\n  port: 8090",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("config lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "evil") {
		t.Errorf("an entry YAML set the model path:\n%s", s)
	}
}

func TestSaveConfig(t *testing.T) {
	dir := t.TempDir()
	if err := SaveConfig(dir, "rad0", []byte("a: 1\n")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(ConfigPath(dir, "rad0"))
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("config file: %v, mode %v", err, fi.Mode().Perm())
	}
	if ConfigPath(dir, "rad0") != dir+"/radiance/rad0/radiance.yaml" {
		t.Errorf("ConfigPath = %s", ConfigPath(dir, "rad0"))
	}
}

// Every curated model is a valid one-model instance on as many GPUs as its tp, notes its
// source, and keeps its file in the <Owner>--<repo> download folder.
func TestCuratedModels(t *testing.T) {
	list := CuratedModels()
	if len(list) != 8 {
		t.Fatalf("%d curated models, want 8", len(list))
	}
	for _, st := range list {
		gpus := make([]int, max(st.Entry.TP, 1))
		for i := range gpus {
			gpus[i] = i
		}
		inst := Instance{ID: "x", GPUs: gpus, Image: "i", APIKey: "k", Models: []ModelEntry{st.Entry}}
		if err := Validate(inst); err != nil {
			t.Errorf("%s: %v", st.ID, err)
		}
		if st.Source == "" || st.Entry.Curated != st.ID || st.SizeGiB <= 0 {
			t.Errorf("%s: source %q, curated model %q, size %v", st.ID, st.Source, st.Entry.Curated, st.SizeGiB)
		}
		folder := strings.Replace(st.Repo, "/", "--", 1) + "/"
		if !strings.HasPrefix(st.Entry.File, folder) || !strings.HasSuffix(st.Entry.File, st.Files[0]) {
			t.Errorf("%s: file %q is not %s%s", st.ID, st.Entry.File, folder, st.Files[0])
		}
		if _, err := WriteConfig(inst, "0.0.0.0", 8000, "/data/models"); err != nil {
			t.Errorf("%s: %v", st.ID, err)
		}
	}
	if _, ok := FindCurated("minicpm5-2b"); !ok {
		t.Error("FindCurated(minicpm5-2b) not found")
	}
	list[0].Files[0] = "changed"
	if s, _ := FindCurated(list[0].ID); s.Files[0] == "changed" {
		t.Error("changing a returned curated model changed the list")
	}
}

// A curated model's instance settings and kernel order go into the
// config, under the instance's own YAML, whether the row was added as
// the curated model or only serves its file; other instances get none.
func TestWriteConfigCuratedNeeds(t *testing.T) {
	glm, ok := FindCurated("glm-5.3-flash")
	if !ok {
		t.Fatal("no glm-5.3-flash")
	}
	inst := Instance{ID: "glm", GPUs: []int{0, 1, 2, 3}, Image: "x", Models: []ModelEntry{glm.Entry}}
	got, err := WriteConfig(inst, "0.0.0.0", 8000, "/m")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"load-timeout: 1800s", "kernels: glm,libr4d,libavx,libref", "checkpoint-slots: 400"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("config lacks %q:\n%s", want, got)
		}
	}
	hand := glm.Entry
	hand.Curated, hand.Name = "", "mine"
	inst.Models = []ModelEntry{hand}
	inst.ExtraYAML = "scheduler:\n  load-timeout: 3600s\n"
	got, _ = WriteConfig(inst, "0.0.0.0", 8000, "/m")
	if s := string(got); !strings.Contains(s, "load-timeout: 3600s") || !strings.Contains(s, "kernels: glm,") {
		t.Errorf("a hand-made row with the file, under the instance's YAML:\n%s", s)
	}
	if got, _ := WriteConfig(inkling(), "0.0.0.0", 8000, "/m"); strings.Contains(string(got), "kernels") {
		t.Errorf("an instance without such a model got kernels:\n%s", got)
	}
}

// The instance YAML's kernel order goes into the config, over a curated
// model's, and may be text or a list.
func TestWriteConfigKernels(t *testing.T) {
	glm, _ := FindCurated("glm-5.3-flash")
	for yaml, want := range map[string]string{
		"server: {kernels: 'libr4d:spechub'}":              "libr4d,spechub",
		"server:\n  kernels: [halo, libr4d]\n":             "halo,libr4d",
		"scheduler: {warm-up: false}":                      "glm,libr4d,libavx,libref",
		"server: {kernels: x}\nmemory: {host-mib: 1024}\n": "x",
	} {
		inst := Instance{ID: "glm", GPUs: []int{0, 1, 2, 3}, Image: "x", ExtraYAML: yaml, Models: []ModelEntry{glm.Entry}}
		if err := Validate(inst); err != nil {
			t.Errorf("%s: %v", yaml, err)
		}
		got, err := WriteConfig(inst, "127.0.0.1", 8090, "/m")
		if block := "server:\n  api-key-env: RADIANCE_API_KEY\n  host: 127.0.0.1\n  kernels: " + want + "\n  port: 8090\n"; err != nil || !strings.Contains(string(got), block) {
			t.Errorf("%s: %v, config lacks %q:\n%s", yaml, err, block, got)
		}
	}
}

// Radiance refuses gpu-memory-mib beside gpu-headroom-mib, so toolchest's
// default headroom goes away for it. Two values of the user are both
// written: Radiance's check explains them.
func TestWriteConfigHeadroom(t *testing.T) {
	for yaml, want := range map[string]string{
		"":                                "memory:\n  gpu-headroom-mib: 160\n",
		"memory: {host-mib: 1024}":        "memory:\n  gpu-headroom-mib: 160\n  host-mib: 1024\n",
		"memory: {gpu-memory-mib: 20000}": "memory:\n  gpu-memory-mib: 20000\n",
		"memory: {gpu-headroom-mib: 300}": "memory:\n  gpu-headroom-mib: 300\n",
		"memory: {gpu-memory-mib: 20000, gpu-headroom-mib: 300}": "memory:\n  gpu-headroom-mib: 300\n  gpu-memory-mib: 20000\n",
	} {
		inst := inkling()
		inst.ExtraYAML = yaml
		got, err := WriteConfig(inst, "0.0.0.0", 8000, "/m")
		if err != nil || !strings.Contains(string(got), want+"models:") {
			t.Errorf("%q: %v, config lacks %q:\n%s", yaml, err, want, got)
		}
	}
}

func TestParseEnv(t *testing.T) {
	got := ParseEnv("RADIANCE_DS41_CHAIN=1\r\n\n  # a note\n SPACED = keep \nWITH_EQUALS=a=b\nNO_EQUALS\n")
	want := []string{"RADIANCE_DS41_CHAIN=1", "SPACED= keep ", "WITH_EQUALS=a=b", "NO_EQUALS"}
	if !slices.Equal(got, want) {
		t.Errorf("ParseEnv = %q; want %q", got, want)
	}
	if got := ParseEnv(" \n"); got != nil {
		t.Errorf("blank text = %q", got)
	}
}

func TestStoreRename(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	first := inkling()
	first.ID = "alpha"
	added, err := s.Add(first)
	if err != nil {
		t.Fatal(err)
	}
	second := inkling()
	second.ID = "beta"
	second.Models[0].Name = "other-model"
	if _, err := s.Add(second); err != nil {
		t.Fatal(err)
	}

	// Renaming to a taken ID fails.
	clash := added
	clash.ID = "beta"
	if _, err := s.Rename("alpha", clash); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("rename to taken ID: got %v, want ErrIDTaken", err)
	}

	// Renaming preserves order, API key, and its own model name without self-clash.
	renamed := added
	renamed.ID = "primary"
	renamed.APIKey = ""
	got, err := s.Rename("alpha", renamed)
	if err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if got.ID != "primary" || got.APIKey != added.APIKey {
		t.Errorf("renamed = %+v, want ID=primary APIKey=%q", got, added.APIKey)
	}
	if _, err := s.Instance("alpha"); !errors.Is(err, ErrNotFound) {
		t.Errorf("old ID still present: %v", err)
	}
	list := s.Instances()
	if len(list) != 2 || list[0].ID != "primary" || list[1].ID != "beta" {
		t.Errorf("order after rename: %+v", list)
	}
}
