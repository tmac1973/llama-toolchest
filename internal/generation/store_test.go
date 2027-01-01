package generation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
)

func testSet(id string) ModelSet {
	return ModelSet{ID: id, Name: id, Kind: KindSD, Recipe: "ming-image",
		Components: []Component{{Slot: "diffusion_model", Path: "/m/dit.gguf"}}}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	if err := s.AddModelSet(testSet("ming-image")); err != nil {
		t.Fatal(err)
	}
	inst := Instance{ID: "ming", Name: "ming", ModelSetID: "ming-image", GPU: 1, Port: 8081,
		ReservedMiB: 19456, ExtraArgs: []string{"--offload-to-cpu"}, Enabled: true}
	if err := s.AddInstance(inst); err != nil {
		t.Fatal(err)
	}

	again := Load(dir)
	got, err := again.Instance("ming")
	if err != nil {
		t.Fatal(err)
	}
	if got.GPU != 1 || got.ReservedMiB != 19456 || !got.Enabled || got.ExtraArgs[0] != "--offload-to-cpu" {
		t.Errorf("reloaded instance = %+v, want the saved one", got)
	}
	if sets := again.ModelSets(); len(sets) != 1 || sets[0].Recipe != "ming-image" {
		t.Errorf("reloaded sets = %+v", sets)
	}
	if info, err := os.Stat(StorePath(dir)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("store file mode: %v %v, want 0600", info, err)
	}
}

// A store that is only read never creates a file, so installs that never
// use generation backends gain nothing on disk.
func TestStoreMissingFileIsEmptyAndNotCreated(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	if len(s.ModelSets()) != 0 || len(s.Instances()) != 0 {
		t.Error("a missing file should load as an empty store")
	}
	if _, err := os.Stat(StorePath(dir)); !os.IsNotExist(err) {
		t.Errorf("Load created %s: %v", StorePath(dir), err)
	}
}

func TestStoreRejectsUnknownSchema(t *testing.T) {
	dir := t.TempDir()
	path := StorePath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"schema_version": 99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Load(dir)
	if r := s.ReadOnlyReason(); !strings.Contains(r, "schema 99") {
		t.Fatalf("reason %q, want the newer schema version", r)
	}
	if err := s.AddModelSet(testSet("a")); !errors.Is(err, jsonstore.ErrReadOnly) {
		t.Errorf("AddModelSet = %v, want a read-only refusal", err)
	}
}

func TestStoreIDsAreUnique(t *testing.T) {
	s := Load(t.TempDir())
	if err := s.AddModelSet(testSet("a")); err != nil {
		t.Fatal(err)
	}
	if err := s.AddModelSet(testSet("a")); !errors.Is(err, ErrIDTaken) {
		t.Errorf("second AddModelSet: %v, want ErrIDTaken", err)
	}
	if err := s.AddInstance(Instance{ID: "x", ModelSetID: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddInstance(Instance{ID: "x", ModelSetID: "a"}); !errors.Is(err, ErrIDTaken) {
		t.Errorf("second AddInstance: %v, want ErrIDTaken", err)
	}
	if err := s.AddInstance(Instance{ID: "y", ModelSetID: "missing"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddInstance with an unknown set: %v, want ErrNotFound", err)
	}
}

func TestDeleteModelSetRefusedWhileUsed(t *testing.T) {
	s := Load(t.TempDir())
	_ = s.AddModelSet(testSet("a"))
	_ = s.AddInstance(Instance{ID: "x", ModelSetID: "a"})

	if err := s.DeleteModelSet("a"); !errors.Is(err, ErrInUse) {
		t.Fatalf("DeleteModelSet: %v, want ErrInUse", err)
	}
	if err := s.DeleteInstance("x"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteModelSet("a"); err != nil {
		t.Errorf("DeleteModelSet after the instance is gone: %v", err)
	}
}

func TestAssignPort(t *testing.T) {
	s := Load(t.TempDir())
	_ = s.AddModelSet(testSet("a"))
	for _, p := range []int{8081, 8083} {
		_ = s.AddInstance(Instance{ID: string(rune('a' + p - 8081)), ModelSetID: "a", Port: p})
	}
	if p, err := s.AssignPort(8081, 4); err != nil || p != 8082 {
		t.Errorf("AssignPort = %d, %v; want 8082 (lowest free)", p, err)
	}
	if _, err := s.AssignPort(8081, 1); !errors.Is(err, ErrNoPort) {
		t.Errorf("AssignPort on a full range: %v, want ErrNoPort", err)
	}
}

func TestEditInstance(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	_ = s.AddModelSet(testSet("a"))
	_ = s.AddInstance(Instance{ID: "x", ModelSetID: "a", Port: 8081, ReservedMiB: 1024})
	if err := s.EditInstance("x", func(i *Instance) { i.LastVideo = LastVideo{Frames: 33, Seconds: 68} }); err != nil {
		t.Fatal(err)
	}
	reloaded := Load(dir)
	got, err := reloaded.Instance("x")
	if err != nil || got.LastVideo.Seconds != 68 || got.ReservedMiB != 1024 {
		t.Errorf("after EditInstance and reload: %+v, %v", got, err)
	}
	if err := s.EditInstance("missing", func(*Instance) {}); !errors.Is(err, ErrNotFound) {
		t.Errorf("EditInstance on a missing instance: %v, want ErrNotFound", err)
	}
}

func TestModelsDir(t *testing.T) {
	if got := ModelsDir(&config.Config{DataDir: "/data"}); got != "/data/models/gen-models" {
		t.Errorf("default = %q, want /data/models/gen-models", got)
	}
	if got := ModelsDir(&config.Config{DataDir: "/data", ModelsDir: "/mnt/llm/models/"}); got != "/mnt/llm/models/gen-models" {
		t.Errorf("with ModelsDir = %q, want /mnt/llm/models/gen-models", got)
	}
}

// Sets and instances leave and enter the store as copies: changing one a
// caller holds must not change the store's, or a download recording a
// file's path races with a page reading the same set.
func TestStoreHandsOutCopies(t *testing.T) {
	s := Load(t.TempDir())
	set := testSet("a")
	if err := s.AddModelSet(set); err != nil {
		t.Fatal(err)
	}
	set.Components[0].Path = "/changed-after-add"
	got, _ := s.ModelSet("a")
	got.Components[0].Path = "/changed-after-get"
	got.LaunchArgs = append(got.LaunchArgs[:0], "--changed")
	all := s.ModelSets()
	all[0].Components[0].Path = "/changed-in-list"
	if again, _ := s.ModelSet("a"); again.Components[0].Path != testSet("a").Components[0].Path {
		t.Errorf("stored component path = %q, changed through a copy", again.Components[0].Path)
	}

	if err := s.AddInstance(Instance{ID: "x", ModelSetID: "a", ExtraArgs: []string{"--steps", "4"}}); err != nil {
		t.Fatal(err)
	}
	inst, _ := s.Instance("x")
	inst.ExtraArgs[1] = "99"
	s.Instances()[0].ExtraArgs[0] = "--changed"
	if again, _ := s.Instance("x"); again.ExtraArgs[0] != "--steps" || again.ExtraArgs[1] != "4" {
		t.Errorf("stored extra args = %q, changed through a copy", again.ExtraArgs)
	}
}

// On load a catalog set's max frames go down to its entry's, and the 720p
// HunyuanVideo sets stored with their old limit of 69 go up to 121; custom
// sets and other values stay.
func TestLoadFixesMaxFrames(t *testing.T) {
	dir := t.TempDir()
	s := Load(dir)
	video := func(id, catalogID string, frames int) ModelSet {
		return ModelSet{ID: id, Name: id, Kind: KindVideo, CatalogID: catalogID, MaxFrames: frames}
	}
	for _, m := range []ModelSet{
		video("hy720", "hunyuan15-i2v-720p", 69), video("hy720-short", "hunyuan15-i2v-720p", 33),
		video("hy480", "hunyuan15-i2v-480p", 69), video("wan", "wan22-i2v-a14b", 121), video("mine", "", 69),
	} {
		if err := s.AddModelSet(m); err != nil {
			t.Fatal(err)
		}
	}
	again := Load(dir)
	for id, want := range map[string]int{"hy720": 121, "hy720-short": 33, "hy480": 69, "wan": 81, "mine": 69} {
		got, err := again.ModelSet(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.MaxFrames != want {
			t.Errorf("%s max frames = %d, want %d", id, got.MaxFrames, want)
		}
	}
}
