package strata

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

func TestCompleteFiles(t *testing.T) {
	dir := t.TempDir()
	gguf := func(name, arch string) int64 {
		var b gguftest.Builder
		b.String("general.architecture", arch)
		putFile(t, dir, name, int64(len(b.Bytes())), b.Bytes()...)
		return int64(len(b.Bytes()))
	}
	model := gguf("q/m-00001-of-00002.gguf", "qwen4exp")
	gguf("q/m-00002-of-00002.gguf", "qwen4exp")
	image := gguf("q/mmproj-F16.gguf", "clip")
	putFile(t, dir, "n/Compact.strata", 7)

	got := CompleteFiles(dir, []File{
		{Path: "q/m-00001-of-00002.gguf", Size: 1},
		{Path: "q/m-00002-of-00002.gguf"}, // also found as a shard of the first
		{Path: "q/mmproj-F16.gguf"},
		{Path: "n/Compact.strata"},
		{Path: "q/gone.gguf", Size: 9},
		{Path: "../secret.gguf", Size: 9},
	})
	want := []File{
		{Path: "q/m-00001-of-00002.gguf", Size: model, Role: RoleModel},
		{Path: "q/m-00002-of-00002.gguf", Size: model, Role: got[1].Role},
		{Path: "q/mmproj-F16.gguf", Size: image, Role: RoleImage},
		{Path: "n/Compact.strata", Size: 7},
		{Path: "q/gone.gguf", Size: 9},
		{Path: "../secret.gguf", Size: 9},
	}
	if !slices.Equal(got, want) || got[1].Role == "" {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestValidateAsked(t *testing.T) {
	inst := testInstance()
	inst.Model.Family, inst.Model.Build, inst.Model.Vision = "", "", ""
	inst.Model.Files = []File{{Path: "a.strata"}, {Path: "b.strata"}}
	if err := ValidateAsked(inst); err != nil {
		t.Error(err)
	}
	if f := inst.Model.Files; f[0].Role != "" || f[1].Role != "" || inst.Model.Family != "" {
		t.Errorf("the check changed the instance: %+v", inst.Model)
	}
	inst.Model.Files[0].Path = "../a.strata"
	if err := ValidateAsked(inst); err == nil {
		t.Error("a file outside the models folder is accepted")
	}
	inst.Model.Files = nil
	if err := ValidateAsked(inst); err == nil {
		t.Error("a model without files is accepted")
	}
}

func TestChooseBuild(t *testing.T) {
	r := newScanRig(t)
	qwen, image, glimmer := r.put(t, "qwen4", "q"), r.put(t, "qwen4-image", "i"), r.put(t, "glimmer", "g")
	packs, noTable, unknown := r.put(t, "packs", "p"), r.put(t, "packs-no-table", "n"), r.put(t, "unknown", "u")
	ownset := r.put(t, "ownset", "o")
	for _, name := range tokenizerFiles["qwen4-35b-a3b"] {
		putFile(t, r.place.ModelsDir, "p/tokenizer/"+name, 7)
		packs = append(packs, File{Path: "p/tokenizer/" + name, Role: RoleTokenizer})
	}
	found := r.scan(t, qwen, image, glimmer, packs, noTable, unknown, ownset)

	choose := func(i int, m Model) (Model, Build) {
		t.Helper()
		m, b, err := ChooseBuild(found[i], m)
		if err != nil {
			t.Fatal(err)
		}
		return m, b
	}
	// Optional files are missing, and that is no reason to refuse.
	m, b := choose(0, Model{Name: "qwen", Context: 4096, Files: qwen[:1]})
	if m.Family != "qwen4-35b-a3b" || m.Build != "UD-Q4_K_XL" || m.Vision != VisionOff || m.Name != "qwen" || m.Context != 4096 ||
		len(m.Files) != 2 || m.Files[0].Role != RoleModel || m.ReadsImages() || b.NeedBytes() != b.PreparedBytes || b.PreparedBytes == 0 {
		t.Errorf("model %+v of the build %+v", m, b)
	}
	if m, _ := choose(1, Model{}); m.Vision != VisionGPU || !m.ReadsImages() {
		t.Errorf("a model with its image file: %+v", m)
	}
	if m, _ := choose(1, Model{Vision: VisionOff}); m.Vision != VisionOff || m.ReadsImages() {
		t.Errorf("a model with its image file and images off: %+v", m)
	}
	// Two builds share a folder and files. One of Strata's own builds says no
	// size of its prepared files, so it is a part of the model file.
	m, b = choose(3, Model{Family: "qwen4-35b-a3b", Build: "Balanced"})
	size := m.Files[0].Size
	if m.Build != "Balanced" || !strings.HasSuffix(m.Files[0].Path, "Balanced.strata") || b.NeedBytes() != size*40/100 || size == 0 {
		t.Errorf("model %+v, which needs %d", m, b.NeedBytes())
	}

	for _, c := range []struct {
		i     int
		m     Model
		words string
	}{
		{3, Model{}, "more than one model for Strata: qwen4-35b-a3b Compact, qwen4-35b-a3b Balanced. Set the family and the build"},
		{3, Model{Family: "qwen4-35b-a3b", Build: "Ultra"}, "more than one model for Strata"},
		{4, Model{Family: "qwen4-35b-a3b", Build: "Compact"}, "that are not there: Qwen4-35B-A3B-PLE-Q4.gguf ("},
		{5, Model{}, found[5].Reason},
		{6, Model{}, found[6].Builds[0].Reason},
		{0, Model{Files: append(slices.Clone(qwen), File{Path: "q/other.gguf"})}, "Strata does not use the file q/other.gguf for "},
	} {
		if m, _, err := ChooseBuild(found[c.i], c.m); err == nil || c.words == "" || !strings.Contains(err.Error(), c.words) || m.Files != nil {
			t.Errorf("%+v: %+v, %v; want %q", c.m, m, err, c.words)
		}
	}
	if _, _, err := ChooseBuild(Found{Builds: []Build{{Title: "X"}}}, Model{}); err == nil || !strings.Contains(err.Error(), "cannot start X") {
		t.Errorf("a build that cannot start and says no reason: %v", err)
	}
}

func TestSizeText(t *testing.T) {
	for size, want := range map[int64]string{3 << 29: "1.5 GiB", 1 << 30: "1.0 GiB", 5 << 20: "5.0 MiB", 1 << 19: "0.5 MiB"} {
		if got := sizeText(size); got != want {
			t.Errorf("%d = %s, want %s", size, got, want)
		}
	}
}

// NeedsPrepare is false for what only toolchest or the container uses.
func TestNeedsPrepare(t *testing.T) {
	old := testInstance()
	for name, change := range map[string]func(*Instance){
		"id": func(i *Instance) { i.ID = "x" }, "key": func(i *Instance) { i.APIKey = "x" }, "port": func(i *Instance) { i.Port = 5 },
		"name": func(i *Instance) { i.Model.Name = "x" }, "lock": func(i *Instance) { i.Locked = true },
		"auto-start": func(i *Instance) { i.AutoStart = true }, "idle stop": func(i *Instance) { i.IdleStopMin = 5 },
	} {
		now := testInstance()
		if change(&now); NeedsPrepare(old, now) {
			t.Errorf("a change of the %s needs a prepare", name)
		}
	}
	for name, change := range map[string]func(*Instance){
		"GPU": func(i *Instance) { i.GPUs = []int{0} }, "image": func(i *Instance) { i.Image = "x" },
		"context": func(i *Instance) { i.Model.Context = 5 }, "options": func(i *Instance) { i.SetupArgs = "" }, "environment": func(i *Instance) { i.Env = nil },
		"file size": func(i *Instance) { i.Model.Files[0].Size++ },
	} {
		now := testInstance()
		if change(&now); !NeedsPrepare(old, now) {
			t.Errorf("a change of the %s needs no prepare", name)
		}
	}
}

func TestCheckFiles(t *testing.T) {
	r := newPrepareRig(t)
	for i, f := range r.inst.Model.Files {
		r.inst.Model.Files[i] = CompleteFiles(r.place.ModelsDir, []File{{Path: f.Path, Role: f.Role}})[0]
	}
	r.inst.Model.Prepared = r.mustPrepare()
	if err := Commit(r.place.DataDir, r.inst.ID); err != nil {
		t.Fatal(err)
	}
	check := func(when, words string) {
		t.Helper()
		err := CheckFiles(r.inst, r.place.DataDir, r.place.ModelsDir)
		if words == "" && err != nil || words != "" && (err == nil || !strings.Contains(err.Error(), words)) {
			t.Errorf("%s: %v; want %q", when, err, words)
		}
	}
	// away moves a file or a folder away, and back after the check.
	away := func(what, words string) {
		t.Helper()
		if err := os.Rename(what, what+"-away"); err != nil {
			t.Fatal(err)
		}
		check("without "+filepath.Base(what), words)
		if err := os.Rename(what+"-away", what); err != nil {
			t.Fatal(err)
		}
	}
	check("all is there", "")
	model := filepath.Join(r.place.ModelsDir, filepath.FromSlash(r.inst.Model.Files[0].Path))
	folder := Folders.Dir(r.place.DataDir, r.inst.ID)
	away(model, filepath.Base(model))
	away(filepath.Join(preparedRoot(r.place.ModelsDir), r.inst.Model.Prepared), "the prepared files are missing. Save the instance again to make them")
	away(folder, "Save the instance again")
	away(filepath.Join(folder, linksDir), "is not right. Save the instance again")
	if err := os.Truncate(model, r.inst.Model.Files[0].Size+1); err != nil {
		t.Fatal(err)
	}
	check("another size", "has changed. Save the instance again")
	if err := os.Truncate(model, r.inst.Model.Files[0].Size); err != nil {
		t.Fatal(err)
	}
	check("all is there again", "")
	r.inst.Model.Prepared = ""
	check("never prepared", "the prepared files are missing")
	r.inst.Model.Prepared = "../.."
	check("a folder outside", "the prepared files are missing")
}
