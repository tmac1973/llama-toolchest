package strata

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

var (
	radeon1 = monitor.GPUInfo{Index: 1, Arch: "gfx1201", UniqueID: "076bfd618766e98c"}
	rtx1    = monitor.GPUInfo{Index: 1, Arch: "sm_89", Driver: "580.95.05"}
)

// prepareRig is a host install with the model files of an instance, and an
// engine whose container does what Strata's setup does.
type prepareRig struct {
	*testing.T
	eng   *radiancetest.FakeEngine
	place managed.Place
	inst  Instance
	opts  PrepareOptions
	// needs are the files that each image makes from a model, below the
	// prepared folder.
	needs map[string][]string
	// draftWorks false is a draft model that setup cannot use.
	draftWorks bool
	// maxGPUs is on how many GPUs Strata runs the model, 0 for any number.
	maxGPUs int
	// specs are the containers that ran, claims the claimed folders.
	specs  []containerapi.CreateSpec
	claims []string
	lines  []string
}

func newPrepareRig(t *testing.T) *prepareRig {
	t.Helper()
	root := t.TempDir()
	r := &prepareRig{T: t, eng: radiancetest.NewFakeEngine(root), inst: testInstance(), draftWorks: true}
	r.place = managed.NewPlace(radiance.Placement{Mode: radiance.PlaceHost, DataDir: filepath.Join(root, "data"), ModelsDir: filepath.Join(root, "models"),
		Engine: containerapi.Version{Engine: "podman"}, KeepGroups: true, LabelDisable: true})
	r.needs = map[string][]string{r.inst.Image: {"models/trunk.gguf", "packs/tokenizer.json"}}
	r.opts = PrepareOptions{GPUs: []monitor.GPUInfo{radeon1},
		OnLine: func(l string) { r.lines = append(r.lines, l) },
		Claim:  func(name string) { r.claims = append(r.claims, name) }}
	// The first shard has a draft layer, as Unsloth's Qwen4 has.
	var b gguftest.Builder
	b.String("general.architecture", "qwen4exp").Tensor("blk.40.nextn.eh_proj.weight", []uint64{1}, gguftest.F32, 0)
	for i, f := range r.inst.Model.Files {
		var head []byte
		if i == 0 {
			head = b.Bytes()
			f.Size = int64(len(head))
		}
		putFile(t, r.place.ModelsDir, f.Path, f.Size, head...)
	}
	r.eng.OnStart = r.setup
	return r
}

// option is the value of an option in a command; "" when it is not there.
func option(cmd []string, name string) string {
	if i := slices.Index(cmd, name); i >= 0 && i+1 < len(cmd) {
		return cmd[i+1]
	}
	return ""
}

func mountAt(spec containerapi.CreateSpec, target string) (containerapi.Mount, bool) {
	i := slices.IndexFunc(spec.Mounts, func(m containerapi.Mount) bool { return m.Target == target })
	if i < 0 {
		return containerapi.Mount{}, false
	}
	return spec.Mounts[i], true
}

// configGPU is the GPU part of the run config: the numbers as setup got them,
// or one of them for a model that it does not split.
func (r *prepareRig) configGPU(cmd []string) any {
	var numbers []int
	for _, n := range strings.Split(option(cmd, "--gpus"), ",") {
		if n, err := strconv.Atoi(n); err == nil {
			numbers = append(numbers, n)
		}
	}
	if len(numbers) < 2 || r.maxGPUs == 1 {
		n, _ := strconv.Atoi(cmp.Or(option(cmd, "--gpu"), "0"))
		return n
	}
	return numbers[:min(len(numbers), cmp.Or(r.maxGPUs, len(numbers)))]
}

// setup is Strata's setup.
func (r *prepareRig) setup(spec containerapi.CreateSpec) (bool, int, []string) {
	r.specs = append(r.specs, spec)
	data := spec.Mounts[0].Source
	needs := slices.Clone(r.needs[spec.Image])
	args := []string{"--native", "/data/Strata-data/models/trunk.gguf"}
	config := map[string]any{"exe": "component:strata-engine", "gpu": r.configGPU(spec.Cmd), "big": json.Number("12345678901234567890"), "text": "a<b"}
	if option(spec.Cmd, "--mtp") == "on" && r.draftWorks {
		needs = append(needs, "mtp/dense.bin")
		config["qwen4_mtp_mode"] = "on"
	}
	for _, file := range needs {
		part, _, _ := strings.Cut(file, "/")
		m, finished := mountAt(spec, "/data/Strata-data/"+part)
		dir := filepath.Dir(m.Source)
		if !finished {
			m, _ = mountAt(spec, "/data/Strata-data")
			dir = m.Source
		}
		if _, err := os.Stat(filepath.Join(dir, file)); err == nil {
			continue
		}
		if m.ReadOnly {
			return true, 1, []string{"  [OK] model files", "OSError: [Errno 30] Read-only file system: '" + file + "'"}
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(spec.Image+file), 0o644); err != nil {
			r.Error(err)
		}
	}
	config["args"] = args
	text, _ := json.Marshal(config)
	if err := os.WriteFile(filepath.Join(data, "install", "strata-qwen4.json"), text, 0o644); err != nil {
		r.Error(err)
	}
	return true, 0, []string{"  [OK] model files", "All set."}
}

func (r *prepareRig) prepare() (string, error) {
	return Prepare(context.Background(), r.eng, r.inst, r.place, r.opts)
}

func (r *prepareRig) mustPrepare() string {
	r.Helper()
	name, err := r.prepare()
	if err != nil {
		r.Fatal(err)
	}
	return name
}

// folder is the folder that the last prepare made.
func (r *prepareRig) folder() string { return Folders.Dir(r.place.DataDir, r.inst.ID) + "+prepare" }

// files are the files below a folder, with their times and contents.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		text, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[rel] = info.ModTime().String() + " " + string(text)
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func (r *prepareRig) prepared() []string { return names(r.T, preparedRoot(r.place.ModelsDir)) }

// clean fails the test when a failed prepare left something.
func (r *prepareRig) clean(prepared ...string) {
	r.Helper()
	if n := r.eng.Containers(); n != 0 {
		r.Errorf("%d containers left", n)
	}
	if _, err := os.Lstat(r.folder()); !errors.Is(err, os.ErrNotExist) {
		r.Errorf("the folder of the prepare is left: %v", err)
	}
	if got := r.prepared(); !slices.Equal(got, prepared) {
		r.Errorf("prepared folders %q, want %q", got, prepared)
	}
}

func TestPrepare(t *testing.T) {
	r := newPrepareRig(t)
	key, err := PreparedKey(r.place.ModelsDir, r.inst.Model)
	if err != nil || !strings.HasPrefix(key, "qwen4-35b-a3b-UD-Q4_K_XL-") {
		t.Fatalf("key %q, %v", key, err)
	}
	spaceAsked := 0
	r.opts.NeedSpace = func() error { spaceAsked++; return nil }
	if name := r.mustPrepare(); name != key || spaceAsked != 1 || !slices.Equal(r.claims, []string{key}) || !slices.Equal(r.prepared(), []string{key}) {
		t.Errorf("name %q, want %q; space asked %d times, claims %q, folders %q", name, key, spaceAsked, r.claims, r.prepared())
	}
	if want := []string{"  [OK] model files", "All set."}; !slices.Equal(r.lines, want) {
		t.Errorf("lines %q", r.lines)
	}
	// What is left for the server.
	dir := r.folder()
	if got, want := names(t, dir), []string{"Strata-data", "config", "home", "install", "model", "state"}; !slices.Equal(got, want) {
		t.Errorf("the instance's folder has %q, want %q", got, want)
	}
	if got := names(t, filepath.Join(dir, "Strata-data")); len(got) != 0 {
		t.Errorf("Strata-data has %q", got)
	}
	text, _ := os.ReadFile(filepath.Join(dir, "install", "strata-qwen4.json"))
	for _, want := range []string{`"gpu": 0`, `"big": 12345678901234567890`, `"text": "a<b"`, `"exe": "component:strata-engine"`} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the run config has no %s:\n%s", want, text)
		}
	}
	if on, err := DraftState(dir); err != nil || !on {
		t.Errorf("draft model %v, %v", on, err)
	}
	if got := readLinks(t, filepath.Join(dir, "model")); len(got) != 3 {
		t.Errorf("links %v", got)
	}
	if n := r.eng.Containers(); n != 0 {
		t.Errorf("%d containers left", n)
	}

	// A second instance uses the same files, and writes nothing.
	before := files(t, preparedRoot(r.place.ModelsDir))
	r.inst.ID = "second"
	if name := r.mustPrepare(); name != key || spaceAsked != 1 {
		t.Errorf("second instance: %q, space asked %d times", name, spaceAsked)
	}
	if after := files(t, preparedRoot(r.place.ModelsDir)); len(after) != 3 || !maps.Equal(before, after) {
		t.Errorf("the prepared files changed: %q, before %q", after, before)
	}
}

// Each image gets a folder with its files, and no folder changes.
func TestPrepareOtherImages(t *testing.T) {
	r := newPrepareRig(t)
	key := r.mustPrepare()
	dir := filepath.Join(preparedRoot(r.place.ModelsDir), key)
	first := files(t, dir)
	// The folder of another model is never tried.
	other := "qwen4-35b-a3b-UD-Q4_K_XL-0123456789ab"
	putFile(t, preparedRoot(r.place.ModelsDir), other+"/models/a", 1)
	for i, image := range []string{"strata:2", "strata:3"} {
		r.needs[image] = append(slices.Clone(r.needs[r.inst.Image]), "packs/new"+image)
		r.inst.Image, r.claims = image, nil
		want := key + "+" + string(rune('2'+i))
		if name := r.mustPrepare(); name != want {
			t.Errorf("%s: %q, want %q", image, name, want)
		}
	}
	if want := []string{key + "+2", key, key + "+3"}; !slices.Equal(r.claims, want) {
		t.Errorf("claims %q, want %q", r.claims, want)
	}
	if after := files(t, dir); !maps.Equal(first, after) {
		t.Errorf("the first folder changed: %q, before %q", after, first)
	}
	// The instance's own folder comes first.
	r.inst.Image, r.inst.Model.Prepared, r.claims = "strata:2", key+"+2", nil
	if name := r.mustPrepare(); name != key+"+2" || len(r.claims) != 1 {
		t.Errorf("own folder: %q, claims %q", name, r.claims)
	}
	// Only the second one is left, or none has the files of the image.
	for _, name := range []string{key, key + "+3"} {
		if freed, err := RemovePrepared(r.place.ModelsDir, name, nil); err != nil || freed == 0 {
			t.Fatalf("remove %s: %d, %v", name, freed, err)
		}
	}
	r.inst.Model.Prepared = ""
	if name := r.mustPrepare(); name != key+"+2" {
		t.Errorf("with one folder left: %q", name)
	}
	r.inst.Image = "strata:3"
	if name := r.mustPrepare(); name != key+"+3" {
		t.Errorf("a new folder after a gap: %q", name)
	}
	// A folder that has not all its parts is not used.
	if err := os.RemoveAll(filepath.Join(preparedRoot(r.place.ModelsDir), key+"+3", "mtp")); err != nil {
		t.Fatal(err)
	}
	if name := r.mustPrepare(); name != key+"+4" {
		t.Errorf("a damaged folder: %q", name)
	}
}

// Setup can go on without a file that it could not write.
func TestPrepareReadOnlyWithoutError(t *testing.T) {
	r := newPrepareRig(t)
	key := r.mustPrepare()
	r.eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		_, code, lines := r.setup(spec)
		if _, finished := mountAt(spec, "/data/Strata-data/models"); finished {
			lines = append(lines, "  [X]  [Errno 30] Read-only file system", "drafting is off")
		}
		return true, code, lines
	}
	if name := r.mustPrepare(); name != key+"+2" {
		t.Errorf("name %q", name)
	}
}

func TestPrepareWithoutDraftModel(t *testing.T) {
	r := newPrepareRig(t)
	r.inst.Model.NoDraft = true
	name := r.mustPrepare()
	if len(r.specs) != 2 || option(r.specs[0].Cmd, "--mtp") != "on" || option(r.specs[1].Cmd, "--mtp") != "off" {
		t.Fatalf("%d runs: %+v", len(r.specs), r.specs)
	}
	if _, err := os.Stat(filepath.Join(preparedRoot(r.place.ModelsDir), name, "mtp", "dense.bin")); err != nil {
		t.Errorf("the prepared folder has no draft model: %v", err)
	}
	if on, err := DraftState(r.folder()); err != nil || on {
		t.Errorf("draft model %v, %v", on, err)
	}
	// Later, one run is enough.
	if again := r.mustPrepare(); again != name || len(r.specs) != 3 {
		t.Errorf("%q, %d runs", again, len(r.specs))
	}
	if _, err := RemovePrepared(r.place.ModelsDir, name, nil); err != nil {
		t.Fatal(err)
	}

	// A draft model that cannot be prepared does not matter when it is off.
	// An instance that wants it gets a folder of its own.
	r.draftWorks, r.specs = false, nil
	if got := r.mustPrepare(); got != name || len(r.specs) != 2 || option(r.specs[1].Cmd, "--mtp") != "off" {
		t.Errorf("%q, %d runs", got, len(r.specs))
	}
	if n := r.prepared(); !slices.Equal(n, []string{name}) {
		t.Errorf("folders %q", n)
	}
	r.draftWorks, r.inst.Model.NoDraft = true, false
	if got := r.mustPrepare(); got != name+"+2" {
		t.Errorf("with the draft model: %q", got)
	}
	r.inst.Model.NoDraft = true
	if _, err := RemovePrepared(r.place.ModelsDir, name+"+2", nil); err != nil {
		t.Fatal(err)
	}

	// A second run that fails leaves no folder that no instance uses.
	if _, err := RemovePrepared(r.place.ModelsDir, name, nil); err != nil {
		t.Fatal(err)
	}
	r.eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if option(spec.Cmd, "--mtp") == "off" {
			return true, 1, []string{"  [X]  no"}
		}
		return r.setup(spec)
	}
	if _, err := r.prepare(); err == nil {
		t.Error("no error")
	}
	r.clean()
}

func TestPrepareDraftModelFails(t *testing.T) {
	r := newPrepareRig(t)
	r.draftWorks = false
	if _, err := r.prepare(); err == nil || !strings.Contains(err.Error(), "could not prepare the draft model. Turn the draft model off") {
		t.Errorf("error %v", err)
	}
	r.clean()
}

func TestPrepareFailures(t *testing.T) {
	long := make([]string, 100)
	for i := range long {
		long[i] = "line"
	}
	for name, tc := range map[string]struct {
		code  int
		lines []string
		want  string
		not   string
	}{
		"Strata's own error": {1, append(slices.Clone(long), "  [OK] engine", "  [X]  tokenizer files were not found", "       put them there", "", "Setup stopped."),
			"(exit code 1):\n[X]  tokenizer files were not found\n       put them there\n\nSetup stopped.", "[OK]"},
		"a refused option": {2, []string{"usage: setup.py [-h]", "                [--yes]", "setup.py: error: argument --vision: invalid choice: 'off'"},
			"(exit code 2):\nsetup.py: error: argument --vision", "usage"},
		"another error": {137, append(slices.Clone(long), "Killed"), strings.Repeat("line\n", 19) + "Killed", strings.Repeat("line\n", 20)},
		"no run config": {0, []string{"All set."}, "made 0 run configs", ""},
		"a file to download": {1, []string{"  [X]  This computer could not connect to huggingface.co (it looks offline), so the tokenizer could not be downloaded.", "       Check that"},
			"Strata needs a file that is not there: the tokenizer. Strata runs without internet access", "Check that"},
		"another image file": {1, []string{"  [X]  This computer could not connect to huggingface.co (it looks offline), so the picture reader could not be downloaded."},
			"Strata cannot use the image file mmproj-BF16.gguf for this model. Turn image input off", "huggingface"},
	} {
		r := newPrepareRig(t)
		r.eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) { return true, tc.code, tc.lines }
		_, err := r.prepare()
		if err == nil || !strings.Contains(err.Error(), tc.want) || tc.not != "" && strings.Contains(err.Error(), tc.not) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
		r.clean()
	}

	r := newPrepareRig(t)
	r.eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		os.WriteFile(filepath.Join(spec.Mounts[0].Source, "install", "strata-other.json"), []byte("{}"), 0o644)
		return r.setup(spec)
	}
	if _, err := r.prepare(); err == nil || !strings.Contains(err.Error(), "made 2 run configs") {
		t.Errorf("two run configs: %v", err)
	}
	r.clean()

	r = newPrepareRig(t)
	r.opts.NeedSpace = func() error { return errors.New("no space") }
	if _, err := r.prepare(); err == nil || err.Error() != "no space" || len(r.specs) != 0 {
		t.Errorf("no space: %v, %d runs", err, len(r.specs))
	}
	r.clean()

	// A run that does not end.
	r.opts.NeedSpace = nil
	r.eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) { return false, 0, []string{"working"} }
	old := prepareTimeout
	prepareTimeout = 50 * time.Millisecond
	_, err := r.prepare()
	prepareTimeout = old
	if err == nil || !strings.Contains(err.Error(), "within 50ms") {
		t.Errorf("timeout: %v", err)
	}
	r.clean()
	ctx, cancel := context.WithCancel(context.Background())
	r.opts.OnLine = func(string) { cancel() }
	if _, err := Prepare(ctx, r.eng, r.inst, r.place, r.opts); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	r.clean()

	// A file that is gone, before anything is made.
	if err := os.Remove(filepath.Join(r.place.ModelsDir, r.inst.Model.Files[1].Path)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.prepare(); err == nil || !strings.Contains(err.Error(), "is missing") {
		t.Errorf("missing file: %v", err)
	}
	r.clean()
}

func TestPrepareSpec(t *testing.T) {
	r := newPrepareRig(t)
	key := r.mustPrepare()
	r.opts.RAMLocked = true
	r.mustPrepare()
	dir, root := r.folder(), preparedRoot(r.place.ModelsDir)
	setup := []string{"/opt/strata/terminal/python/bin/python3", "setup.py", "--yes", "--no-start",
		"--family", "qwen4-35b-a3b", "--model", "UD-Q4_K_XL", "--gguf-dir", "/model", "--data-dir", "/data/Strata-data",
		"--context", "65536", "--parallel", "2", "--vision", "gpu",
		"--mtp", "on", "--mtp-sidecar", "/model/m-00001-of-00002.gguf", "--gpu", "1", "--thinking", "on"}
	mounts := []containerapi.Mount{
		{Type: "bind", Source: dir, Target: "/data"},
		{Type: "bind", Source: r.place.ModelsDir, Target: "/models", ReadOnly: true},
		{Type: "bind", Source: filepath.Join(dir, "model"), Target: "/model", ReadOnly: true},
	}
	want := containerapi.CreateSpec{
		Name: "llama-toolchest-prepare-strata-main", Image: r.inst.Image, User: r.place.User,
		Entrypoint: []string{"/usr/bin/tini", "--"}, Cmd: setup, WorkingDir: "/opt/strata/terminal",
		Env: []string{"STRATA_GDN_TC=1", "STRATA_CONTROL_INSTALL=1", "STRATA_NEED_ENGINE=1", "STRATA_NO_AUTO_UPDATE=1", "STRATA_UPDATE_CHECK=0",
			"PYTHONNOUSERSITE=1", "PYTHONPATH=/opt/strata/terminal"},
		Labels:         map[string]string{"llama-toolchest.strata-prepare": "main"},
		NetworkMode:    "none",
		ReadOnlyRootfs: true, Tmpfs: map[string]string{"/tmp": "", "/run": "size=16m,mode=1777"},
		CapDrop: []string{"ALL"}, PidsLimit: 2048, SecurityOpt: []string{"no-new-privileges", "label=disable"},
		MemlockUnlimited: true, ShmSizeBytes: 2 << 30, StopTimeout: 60,
	}
	// The first run made the prepared folder, under another name.
	made, _ := mountAt(r.specs[0], "/data/Strata-data")
	if !strings.HasPrefix(made.Source, filepath.Join(root, key)+".") || !partialName.MatchString(filepath.Base(made.Source)) || made.ReadOnly {
		t.Errorf("a new prepared folder: %+v", made)
	}
	want.Mounts = append(slices.Clone(mounts), made)
	if !reflect.DeepEqual(r.specs[0], want) {
		t.Errorf("first run\n%+v\nwant\n%+v", r.specs[0], want)
	}
	// The second one ran next to an instance.
	want.Env = append(want.Env, "NUMPY_MADVISE_HUGEPAGE=0")
	want.Mounts = slices.Clone(mounts)
	for _, part := range []string{"models", "packs", "mtp"} {
		want.Mounts = append(want.Mounts, containerapi.Mount{Type: "bind", Source: filepath.Join(root, key, part), Target: "/data/Strata-data/" + part, ReadOnly: true})
	}
	if !reflect.DeepEqual(r.specs[1], want) {
		t.Errorf("second run\n%+v\nwant\n%+v", r.specs[1], want)
	}

	// An NVIDIA card is there as a device, and is the only one that Strata
	// sees.
	r.opts.GPUs = []monitor.GPUInfo{rtx1}
	script := ""
	r.eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		text, _ := os.ReadFile(filepath.Join(spec.Mounts[0].Source, "bin", "nvidia-smi"))
		script = string(text)
		return r.setup(spec)
	}
	r.mustPrepare()
	setup[slices.Index(setup, "--gpu")+1] = "0"
	want.Cmd = append([]string{"/bin/sh", "-c", `PATH="/data/bin:$PATH" exec "$@"`, "sh"}, setup...)
	want.CDIDevices = []string{"nvidia.com/gpu=1"}
	want.ReadOnlyRootfs = false // Podman
	if !reflect.DeepEqual(r.specs[2], want) {
		t.Errorf("NVIDIA\n%+v\nwant\n%+v", r.specs[2], want)
	}
	if script != totalMemoryScript {
		t.Errorf("nvidia-smi is %q", script)
	}
	if got := names(t, dir); slices.Contains(got, "bin") {
		t.Errorf("the server's folder has %q", got)
	}
	r.place.Engine.Engine = "docker"
	r.mustPrepare()
	if !r.specs[3].ReadOnlyRootfs {
		t.Error("the root is writable on Docker")
	}
}

func TestSetupCommand(t *testing.T) {
	r := newPrepareRig(t)
	command := func(change func(*Instance), gpus ...monitor.GPUInfo) string {
		t.Helper()
		inst := testInstance()
		inst.SetupArgs = ""
		change(&inst)
		options, _, err := draftOptions(r.place.ModelsDir, inst.Model)
		if err != nil {
			t.Fatal(err)
		}
		cmd, err := (&preparer{inst: inst, opts: PrepareOptions{GPUs: gpus}}).setupCommand(options)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.Index(cmd, "--family")
		return strings.Join(cmd[i:], " ")
	}
	pack := func(i *Instance) {
		i.Model.Build = "Compact"
		i.Model.Files = []File{{Path: "strata/q/Qwen4-35B-A3B-Compact.strata", Role: RoleModel}, {Path: "strata/q/Qwen4-35B-A3B-PLE-Q4.gguf", Role: RoleTable},
			{Path: "strata/q/Qwen4-35B-A3B-Vision.strata", Role: RoleImage}, {Path: "strata/q/Qwen4-35B-A3B-MTP.strata", Role: RoleDraft}}
	}
	for name, tc := range map[string]struct {
		change func(*Instance)
		want   string
	}{
		"Strata's own build": {pack, "--family qwen4-35b-a3b --model Compact --gguf-dir /model --data-dir /data/Strata-data --context 65536 --parallel 2 --vision gpu --mtp on --gpu 1"},
		"without its draft model": {func(i *Instance) { pack(i); i.Model.Files = i.Model.Files[:3] },
			"--family qwen4-35b-a3b --model Compact --gguf-dir /model --data-dir /data/Strata-data --context 65536 --parallel 2 --vision gpu --gpu 1"},
		"Glimmer, defaults": {func(i *Instance) {
			i.Model = Model{Name: "g", Family: "glimmer", Build: "UD-Q4_K_XL", Vision: VisionCPU,
				Files: []File{{Path: "g/g.gguf", Role: RoleModel}, {Path: "g/dflash.gguf", Role: RoleDraft}, {Path: "g/mmproj.gguf", Role: RoleImage}}}
		}, "--family glimmer --model UD-Q4_K_XL --gguf-dir /model --data-dir /data/Strata-data --parallel 1 --vision cpu --gpu 1"},
		"a fine-tune in Strata's own format": {func(i *Instance) {
			pack(i)
			i.Model.Custom = true
			i.Model.Files[0].Path = "strata/n/My-Tune-Compact.strata"
			i.Model.Files[3] = File{Path: "strata/n/My-Tune-MTP.strata", Role: RoleDraft, Name: "Qwen4-35B-A3B-MTP.strata"}
		}, "--family qwen4-35b-a3b --model Compact --gguf-dir /model/My-Tune-Compact.strata --data-dir /data/Strata-data --context 65536 --parallel 2 --vision gpu --custom-label=My-Tune-Compact --mtp on --gpu 1"},
		"custom, no image file": {func(i *Instance) {
			i.Model = Model{Name: "s", Family: "inkling-2-mini", Build: "SQ-20", Custom: true, Vision: VisionGPU, KV: "int8",
				Files: []File{{Path: "s/Swift-Inkling-2-Mini-Q4_K_M.gguf", Role: RoleModel}}}
			i.SetupArgs = `--tier "a b"`
		}, "--family inkling-2-mini --model SQ-20 --gguf-dir /model/Swift-Inkling-2-Mini-Q4_K_M.gguf --data-dir /data/Strata-data --parallel 1 --vision no --kv int8 --custom-label=Swift-Inkling-2-Mini-Q4_K_M --gpu 1 --tier a b"},
	} {
		if got := command(tc.change, radeon1); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, tc.want)
		}
	}
	if got := customLabel(Model{Files: []File{{Path: "a/My-Tune-00001-of-00002.gguf"}}}); got != "My-Tune" {
		t.Errorf("label of a split model: %q", got)
	}
	// A Qwen4 GGUF without a draft layer.
	r.gguf("x/plain.gguf", "blk.0.attn_q.weight")
	if options, has, err := draftOptions(r.place.ModelsDir, Model{Family: "qwen4-35b-a3b", Files: []File{{Path: "x/plain.gguf", Role: RoleModel}}}); options != nil || has || err != nil {
		t.Errorf("no draft layer: %q, %v, %v", options, has, err)
	}
	if _, _, err := draftOptions(r.place.ModelsDir, Model{Family: "qwen4-35b-a3b", Files: []File{{Path: "unsloth/q/mmproj-BF16.gguf", Role: RoleModel}}}); err == nil {
		t.Error("a file that is no GGUF is accepted")
	}
}

func (r *prepareRig) gguf(name string, tensors ...string) {
	var b gguftest.Builder
	b.String("general.architecture", "qwen4exp")
	for _, tensor := range tensors {
		b.Tensor(tensor, []uint64{1}, gguftest.F32, 0)
	}
	putFile(r.T, r.place.ModelsDir, name, int64(len(b.Bytes())), b.Bytes()...)
}

// The script gives the total memory for the free memory, and passes every
// other question on as it is.
func TestTotalMemoryScript(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no /bin/bash")
	}
	dir := t.TempDir()
	real, front := filepath.Join(dir, "real"), filepath.Join(dir, "front")
	for file, text := range map[string]string{real: "#!/bin/sh\nprintf '%s|' \"$@\"\n", front: strings.Replace(totalMemoryScript, "/usr/bin/nvidia-smi", real, 1)} {
		if err := os.WriteFile(file, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for ask, want := range map[string]string{
		"--query-gpu=index,name,memory.total,memory.free --format=csv,noheader": "--query-gpu=index,name,memory.total,memory.total|--format=csv,noheader|",
		"--query-gpu=memory.used,driver_version -i 0":                           "--query-gpu=memory.used,driver_version|-i|0|",
		"-L": "-L|",
	} {
		if got, err := exec.Command(front, strings.Fields(ask)...).Output(); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v; want %q", ask, got, err, want)
		}
	}
}

func TestImageState(t *testing.T) {
	for config, want := range map[string]bool{
		`{"vision": {"mmproj": "/model/mmproj.gguf"}, "args": []}`: true,
		`{"args": ["--mmproj", "/model/mmproj.gguf"]}`:             true,
		`{"args": ["--native", "x", "--vision", "/model/v"]}`:      true,
		`{"args": ["--native", "x"]}`:                              false,
		`{"vision": null, "args": ["--vision", "off"]}`:            false,
	} {
		dir := t.TempDir()
		putFile(t, dir, "install/profile", int64(len("strata-x.json")), []byte("strata-x.json")...)
		putFile(t, dir, "install/strata-x.json", int64(len(config)), []byte(config)...)
		if got, err := ImageState(dir); err != nil || got != want {
			t.Errorf("%s: %v, %v", config, got, err)
		}
	}
}

func TestDraftState(t *testing.T) {
	for config, want := range map[string]bool{
		`{"qwen4_mtp_mode": "on", "args": []}`:                        true,
		`{"qwen4_mtp_mode": "auto"}`:                                  false,
		`{"args": ["--model", "x", "--draft", "/model/dflash.gguf"]}`: true,
		`{"args": ["--mtp", "/data/mtp/rt", "--spec", "2"]}`:          true,
		`{"args": ["--mtp", "off"]}`:                                  false,
		`{"args": ["--dspark", "off", "--dspark-gguf", "/x"]}`:        true,
		`{"args": ["--spec", "2"]}`:                                   false,
		`{}`:                                                          false,
	} {
		dir := t.TempDir()
		putFile(t, dir, "install/profile", int64(len("strata-x.json")), []byte("strata-x.json")...)
		putFile(t, dir, "install/strata-x.json", int64(len(config)), []byte(config)...)
		if got, err := DraftState(dir); err != nil || got != want {
			t.Errorf("%s: %v, %v", config, got, err)
		}
	}
	if _, err := DraftState(t.TempDir()); err == nil || !strings.Contains(err.Error(), "not prepared") {
		t.Errorf("no folder: %v", err)
	}
}
