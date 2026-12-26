package basalt

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// checkRig is a host install with one model file and a fake engine.
type checkRig struct {
	eng   *radiancetest.FakeEngine
	place Place
	inst  Instance
	// spec is the container that ran; config is what it found at /data.
	spec   containerapi.CreateSpec
	config []byte
}

// newCheckRig returns a rig whose check container prints logs and ends
// with code; with nil logs it does not end.
func newCheckRig(t *testing.T, code int, logs []string) *checkRig {
	t.Helper()
	root := t.TempDir()
	r := &checkRig{eng: radiancetest.NewFakeEngine(root), inst: goldenInstance()}
	r.place = NewPlace(radiance.Placement{Mode: radiance.PlaceHost, DataDir: filepath.Join(root, "data"), ModelsDir: filepath.Join(root, "models")})
	r.eng.Images[DefaultImage] = true
	r.eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		r.spec = spec
		r.config, _ = os.ReadFile(filepath.Join(spec.Mounts[0].Source, ConfigFile))
		if entries, _ := os.ReadDir(spec.Mounts[0].Source); len(entries) != 1 {
			t.Errorf("files in the check's folder: %v", entries)
		}
		return logs != nil, code, logs
	}
	for _, m := range r.inst.Models {
		p := filepath.Join(ModelsDir(r.place.ModelsDir), m.File)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	return r
}

// clean fails the test when the check left its container or its folder.
func (r *checkRig) clean(t *testing.T) {
	t.Helper()
	if n := r.eng.Containers(); n != 0 {
		t.Errorf("%d containers left", n)
	}
	if left, _ := filepath.Glob(filepath.Join(r.place.DataDir, "basalt", "*")); len(left) != 0 {
		t.Errorf("folders left: %v", left)
	}
}

// answer is an answer of the 0.11.0 image to "config check --json", split
// into lines as a container's log is.
func answer(ok bool, errs ...any) []string {
	if errs == nil {
		errs = []any{}
	}
	b, _ := json.MarshalIndent(map[string]any{"file": "/data/basalt_config.json", "ok": ok, "errors": errs}, "", "  ")
	return strings.Split(string(b), "\n")
}

func problem(path any, message string) any {
	return map[string]any{"path": path, "message": message}
}

func TestCheckAccepted(t *testing.T) {
	r := newCheckRig(t, 0, append([]string{"a line on standard error"}, append(answer(true), "another")...))
	// Left by a toolchest that was killed.
	r.eng.Create(context.Background(), containerapi.CreateSpec{Name: checkContainerName("bas0")})
	if err := Check(context.Background(), r.eng, r.inst, r.place, nil); err != nil {
		t.Fatal(err)
	}
	r.clean(t)

	want := limited(containerapi.CreateSpec{
		Name: "llama-toolchest-check-basalt-bas0", Image: DefaultImage, User: r.place.User, NetworkMode: "none",
		Entrypoint: []string{"basalt"}, Cmd: []string{"config", "check", "/data/basalt_config.json", "--json"},
		Labels: map[string]string{"llama-toolchest.basalt-check": "bas0"},
		Mounts: []containerapi.Mount{{Type: "bind", Source: checkDir(r.place.DataDir, "bas0"), Target: "/data", ReadOnly: true}},
	})
	if !reflect.DeepEqual(r.spec, want) {
		t.Errorf("got  %+v\nwant %+v", r.spec, want)
	}
	if config, _ := WriteConfig(r.inst); string(r.config) != string(config) {
		t.Errorf("the container found the config %q", r.config)
	}
}

// The messages are the 0.11.0 image's own.
func TestCheckRefused(t *testing.T) {
	r := newCheckRig(t, 1, answer(false,
		problem("models[1]", "--bogus-key is not an engine flag"),
		problem("models[0].idle-unload", "one value, not a list"),
		problem("models[0].vision", "vision: use one of off, dynamic, cpu or a GPU number"),
		problem("server.nope", `not a server option (engine flags go under "engine")`),
		problem("engine", "--bogus is not an engine flag"),
		problem(nil, "cannot read: No such file or directory"),
		problem("models[7]", "no such model")))
	err := Check(context.Background(), r.eng, r.inst, r.place, nil)
	want := `Basalt refused the settings:
model org/q4<small>: --bogus-key is not an engine flag
model qwen4: idle-unload: one value, not a list
model qwen4: vision: use one of off, dynamic, cpu or a GPU number
server.nope: not a server option (engine flags go under "engine")
engine: --bogus is not an engine flag
cannot read: No such file or directory
models[7]: no such model`
	if err == nil || err.Error() != want {
		t.Errorf("got:\n%v\nwant:\n%s", err, want)
	}
	r.clean(t)
}

// An image whose program does not know the command, or breaks.
func TestCheckNoResult(t *testing.T) {
	var many []string
	for range 30 {
		many = append(many, "early")
	}
	for name, logs := range map[string][]string{
		"no JSON":        append(many, "{", "last words"),
		"other JSON":     {"{", `  "hello": 1`, "}", "last words"},
		"no reason":      append(answer(false), "last words"),
		"nothing at all": {},
	} {
		r := newCheckRig(t, 2, logs)
		err := Check(context.Background(), r.eng, r.inst, r.place, nil)
		if err == nil || !strings.Contains(err.Error(), "could not check the settings (exit code 2)") {
			t.Fatalf("%s: %v", name, err)
		}
		if len(logs) > 0 && !strings.HasSuffix(err.Error(), "last words") {
			t.Errorf("%s: the output is missing: %v", name, err)
		}
		if n := strings.Count(err.Error(), "early"); n > 20 {
			t.Errorf("%s: %d old lines", name, n)
		}
		r.clean(t)
	}
}

func TestCheckTimeout(t *testing.T) {
	defer func(d time.Duration) { checkTimeout = d }(checkTimeout)
	checkTimeout = 50 * time.Millisecond
	r := newCheckRig(t, 0, nil)
	if err := Check(context.Background(), r.eng, r.inst, r.place, nil); err == nil || !strings.Contains(err.Error(), "did not end within 50ms") {
		t.Errorf("err = %v", err)
	}
	r.clean(t)

	// The caller's own end is not a timeout. This one comes during the
	// create, which the engine finishes.
	checkTimeout = time.Minute
	r = newCheckRig(t, 0, nil)
	ctx, cancel := context.WithCancel(context.Background())
	r.eng.OnCall = func(_ context.Context, call string) error {
		if strings.HasPrefix(call, "create ") {
			cancel()
		}
		return nil
	}
	if err := Check(ctx, r.eng, r.inst, r.place, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	r.clean(t)
}

func TestCheckPull(t *testing.T) {
	r := newCheckRig(t, 0, answer(true))
	r.eng.Images = map[string]bool{}
	var lines []string
	if err := Check(context.Background(), r.eng, r.inst, r.place, func(l string) { lines = append(lines, l) }); err != nil {
		t.Fatal(err)
	}
	if len(lines) == 0 || lines[0] != "Pulling image "+DefaultImage {
		t.Errorf("progress = %q", lines)
	}

	r = newCheckRig(t, 0, answer(true))
	r.eng.Images, r.eng.PullErr = map[string]bool{}, errors.New("no such tag")
	if err := Check(context.Background(), r.eng, r.inst, r.place, nil); err == nil || !strings.Contains(err.Error(), "no such tag") {
		t.Errorf("failed pull: %v", err)
	}
	r.clean(t)
}

// Missing files are found before the pull, all of them at once.
func TestCheckModelFiles(t *testing.T) {
	r := newCheckRig(t, 0, answer(true))
	root := ModelsDir(r.place.ModelsDir)
	outside := filepath.Join(r.place.ModelsDir, "outside.basalt")
	os.WriteFile(outside, []byte("x"), 0o644)
	os.Symlink(outside, filepath.Join(root, "link.basalt"))
	os.Symlink("small.basalt", filepath.Join(root, "inside.basalt"))
	os.Mkdir(filepath.Join(root, "folder.basalt"), 0o755)
	for _, f := range []string{"partly.basalt.part", "two-01.basalt", "two-02.basalt.part", "both-01.basalt", "both-02.basalt"} {
		os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644)
	}

	r.eng.Images = map[string]bool{}
	bad := r.inst
	bad.Models = []ModelEntry{{Name: "a", File: "gone.basalt"}, {Name: "b", File: "link.basalt"}, {Name: "c", File: "folder.basalt"}, {Name: "d", File: "inside.basalt"}, {Name: "e", File: "partly.basalt"},
		{Name: "f", File: "two-01.basalt"}, {Name: "g", File: "both-01.basalt"}}
	err := Check(context.Background(), r.eng, bad, r.place, nil)
	want := `model a: the file gone.basalt is missing
model b: link.basalt is a link to a file outside the basalt folder, which the container cannot see
model c: folder.basalt is not a file
model e: the file partly.basalt is not downloaded in full
model f: the file two-02.basalt is not downloaded in full`
	if err == nil || err.Error() != want {
		t.Errorf("got:\n%v\nwant:\n%s", err, want)
	}
	if n := r.eng.Called("pull"); n != 0 {
		t.Error("the image was pulled before the files were checked")
	}
	r.place.ModelsDir = filepath.Join(root, "none")
	if err := Check(context.Background(), r.eng, r.inst, r.place, nil); err == nil {
		t.Error("no models folder: no error")
	}
	r.clean(t)
}

// No instance ID gives the container or the folder of another instance's
// check.
func TestCheckNamesAreTheirOwn(t *testing.T) {
	for _, id := range []string{"a-check", "check-a", "check", "a+check", "check-basalt-a"} {
		inst := qwen4()
		inst.ID = id
		if Validate(inst) != nil {
			continue
		}
		if ContainerName(id) == checkContainerName("a") || Dir("/d", id) == checkDir("/d", "a") {
			t.Errorf("instance %q shares a name with the check of instance a", id)
		}
	}
}
