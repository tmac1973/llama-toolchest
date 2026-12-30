package strata

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPreparedKey(t *testing.T) {
	r := newPrepareRig(t)
	key := func(m Model) string {
		t.Helper()
		k, err := PreparedKey(r.place.ModelsDir, m)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	m := r.inst.Model
	first := key(m)
	same := m
	same.Files = slices.Clone(m.Files)
	slices.Reverse(same.Files)
	same.Name, same.Context, same.NoDraft = "other", 1, true
	if key(same) != first {
		t.Error("another order of the files, or other settings, change the key")
	}
	image := filepath.Join(r.place.ModelsDir, m.Files[2].Path)
	model := filepath.Join(r.place.ModelsDir, m.Files[0].Path)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(image, past, past); err != nil || key(m) != first {
		t.Errorf("the image file changes the key: %v", err)
	}
	if err := os.Chtimes(model, past, past); err != nil || key(m) == first {
		t.Errorf("a file with another time has the same key: %v", err)
	}
	m.Build = "a b/../ü"
	if k := key(m); !strings.HasPrefix(k, "qwen4-35b-a3b-a-b-..---") || filepath.Base(k) != k {
		t.Errorf("key %q", k)
	}
	m.Family = "../x"
	if k, err := PreparedKey(r.place.ModelsDir, m); err == nil {
		t.Errorf("key %q", k)
	}
}

func TestRemovePrepared(t *testing.T) {
	models := t.TempDir()
	const key = "qwen4-UD-Q4_K_XL-0123456789ab"
	root := preparedRoot(models)
	for _, name := range []string{key, key + "+2", key + "+3", "other-x-0123456789ab", key + ".01234567.new"} {
		putFile(t, root, name+"/models/a", 5)
		putFile(t, root, name+"/packs/b", 7)
	}
	putFile(t, models, "outside/models/a", 5)
	link := "link-x-0123456789ab"
	if err := os.Symlink(filepath.Join(models, "outside"), filepath.Join(root, link)); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int64{key: 12, key + "+2": 12, "gone-x-0123456789ab": 0, "../outside": 0, link: 0} {
		if got := PreparedBytes(models, name); got != want {
			t.Errorf("%s takes %d bytes, want %d", name, got, want)
		}
	}
	for name, want := range map[string]bool{key: true, key + "+2": true, key + "+0": false, "other-x-0123456789ab": false, "": false} {
		if got := PreparedFor(name, key); got != want {
			t.Errorf("%q is for %s: %v", name, key, got)
		}
	}
	if PreparedFor("", "") {
		t.Error("an instance without prepared files has those of a model without a key")
	}
	if freed, err := RemovePrepared(models, key, []string{"x", key}); freed != 0 || err != nil {
		t.Errorf("a folder in use: %d, %v", freed, err)
	}
	for _, name := range []string{"", ".", "..", "../outside", key + "/models", key + "+", key + "+0", key + "+02", key + ".01234567.new", "outside", link} {
		if freed, err := RemovePrepared(models, name, nil); freed != 0 || err == nil {
			t.Errorf("%q: %d, %v", name, freed, err)
		}
	}
	if freed, err := RemovePrepared(models, key+"+2", []string{key}); freed != 12 || err != nil {
		t.Errorf("remove: %d, %v", freed, err)
	}
	if freed, err := RemovePrepared(models, key+"+2", nil); freed != 0 || err != nil {
		t.Errorf("a folder that is gone: %d, %v", freed, err)
	}
	want := []string{link, "other-x-0123456789ab", key, key + "+3", key + ".01234567.new"}
	slices.Sort(want)
	if got := names(t, root); !slices.Equal(got, want) {
		t.Errorf("folders %q, want %q", got, want)
	}
	if got := files(t, filepath.Join(models, "outside")); len(got) != 1 {
		t.Errorf("behind the link: %q", got)
	}
}

func TestCommitAndUndo(t *testing.T) {
	r := newPrepareRig(t)
	data := r.place.DataDir
	dir := Folders.Dir(data, "main")
	state := func() []string { return names(t, filepath.Dir(dir)) }
	if err := Commit(data, "main"); err == nil {
		t.Error("a commit without a prepare")
	}
	r.mustPrepare()
	putFile(t, dir+"+prepare", "first", 1)
	if err := Commit(data, "main"); err != nil || !slices.Equal(state(), []string{"main"}) {
		t.Fatalf("first commit: %v, %q", err, state())
	}
	if err := Commit(data, "main"); err == nil || !slices.Equal(state(), []string{"main"}) {
		t.Errorf("a commit without a prepare: %v, %q", err, state())
	}
	has := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	r.mustPrepare()
	if !has("first") {
		t.Error("the prepare changed the instance's folder")
	}
	if err := Commit(data, "main"); err != nil || has("first") || !slices.Equal(state(), []string{"main", "main+old"}) {
		t.Errorf("second commit: %v, %q", err, state())
	}
	if err := Undo(data, "main"); err != nil || !has("first") || !slices.Equal(state(), []string{"main"}) {
		t.Errorf("undo: %v, %q", err, state())
	}
	r.mustPrepare()
	if err := errors.Join(Commit(data, "main"), DropOld(data, "main")); err != nil || has("first") || !slices.Equal(state(), []string{"main"}) {
		t.Errorf("commit and drop: %v, %q", err, state())
	}
	// A new instance has no folder after an undo.
	r.inst.ID = "new"
	r.mustPrepare()
	if err := errors.Join(Commit(data, "new"), Undo(data, "new")); err != nil || !slices.Equal(state(), []string{"main"}) {
		t.Errorf("undo of a new instance: %v, %q", err, state())
	}
	for _, id := range []string{"..", "", "a/b"} {
		if Commit(data, id) == nil || Undo(data, id) == nil || DropOld(data, id) == nil || Discard(data, r.place.ModelsDir, id) == nil {
			t.Errorf("the name %q is accepted", id)
		}
	}
}

// A save of the name for clients makes no new folder, so the name may not
// count, nor what Prepare returns.
func TestSettingsHash(t *testing.T) {
	inst := testInstance()
	want := settingsHash(inst)
	inst.Model.Name, inst.Model.Prepared, inst.ID, inst.Port, inst.APIKey = "other", "x", "other", 1, "key"
	if settingsHash(inst) != want {
		t.Error("a setting that needs no prepare changes the hash")
	}
	for name, change := range map[string]func(*Instance){
		"GPU": func(i *Instance) { i.GPUs = []int{0} }, "image": func(i *Instance) { i.Image = "x" },
		"context": func(i *Instance) { i.Model.Context++ }, "draft": func(i *Instance) { i.Model.NoDraft = true },
		"setup": func(i *Instance) { i.SetupArgs = "" }, "environment": func(i *Instance) { i.Env = nil },
	} {
		inst := testInstance()
		change(&inst)
		if settingsHash(inst) == want {
			t.Errorf("%s does not change the hash", name)
		}
	}
}

func TestRecover(t *testing.T) {
	r := newPrepareRig(t)
	data, models := r.place.DataDir, r.place.ModelsDir
	key := r.mustPrepare()
	strata := filepath.Join(data, "strata")
	put := func(folder string, inst Instance) {
		putFile(t, strata, folder+"/install/settings", 64, []byte(settingsHash(inst))...)
		putFile(t, strata, folder+"/"+folder, 1)
	}
	changed := r.inst
	changed.Image = "strata:2"
	at := func(id string, inst Instance) Instance { inst.ID = id; return inst }
	// Killed before the second rename.
	put("half+old", r.inst)
	// Killed before the store had the change, and after it.
	put("before", changed)
	put("before+old", r.inst)
	put("after", changed)
	put("after+old", r.inst)
	// No instance, and nothing to do.
	put("gone", changed)
	put("gone+old", r.inst)
	put("idle", r.inst)
	putFile(t, strata, "scan.json", 1)
	// Killed in a prepare: its unfinished folder goes, and one of another
	// toolchest stays until it is old.
	putFile(t, strata, "work+prepare/new-folder", 25, []byte("a-b-0123456789ab.00000000.new")[:25]...)
	for _, name := range []string{"a-b-0123456789ab.11111111.new", "a-b-0123456789ab.22222222.new", "a-b-0123456789ab.33333333.new"} {
		putFile(t, preparedRoot(models), name+"/models/x", 1)
	}
	putFile(t, strata, "work+prepare/new-folder", 29, []byte("a-b-0123456789ab.11111111.new")...)
	past := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(filepath.Join(preparedRoot(models), "a-b-0123456789ab.33333333.new"), past, past); err != nil {
		t.Fatal(err)
	}
	if err := Recover(data, models, []Instance{at("half", r.inst), at("before", r.inst), at("after", changed), at("idle", r.inst)}); err != nil {
		t.Fatal(err)
	}
	if got, want := names(t, strata), []string{"after", "before", "gone", "half", "idle", "scan.json"}; !slices.Equal(got, want) {
		t.Errorf("folders %q, want %q", got, want)
	}
	for id, want := range map[string]string{"half": "half+old", "before": "before+old", "after": "after", "gone": "gone", "idle": "idle"} {
		if _, err := os.Stat(filepath.Join(strata, id, want)); err != nil {
			t.Errorf("%s has the wrong folder: %v", id, err)
		}
	}
	if got, want := names(t, preparedRoot(models)), []string{"a-b-0123456789ab.22222222.new", key}; !slices.Equal(got, want) {
		t.Errorf("prepared folders %q, want %q", got, want)
	}
	if err := Recover(t.TempDir(), t.TempDir(), nil); err != nil {
		t.Errorf("nothing there: %v", err)
	}
}

// The new-folder file of a killed toolchest cannot name another folder.
func TestDiscardNamesOnlyUnfinished(t *testing.T) {
	r := newPrepareRig(t)
	key := r.mustPrepare()
	for _, name := range []string{key, "../../x.01234567.new", ".."} {
		putFile(t, r.folder(), "new-folder", int64(len(name)), []byte(name)...)
		if err := Discard(r.place.DataDir, r.place.ModelsDir, "main"); err == nil {
			t.Errorf("%q is accepted", name)
		}
		if _, err := os.Stat(r.folder()); err == nil {
			t.Errorf("%q: the prepare's folder is left", name)
		}
	}
	if got := r.prepared(); !slices.Equal(got, []string{key}) {
		t.Errorf("prepared folders %q", got)
	}
}
