package radiance

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

const ktqSet = "radiance-ktq-2.14.0-r0.7.19"

func TestListPluginSets(t *testing.T) {
	dir := t.TempDir()
	if got := ListPluginSets(dir); got != nil {
		t.Errorf("no folder: %+v", got)
	}
	write := func(file string) {
		t.Helper()
		p := filepath.Join(dir, "rad-plugins", file)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("12345"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		ktqSet + "/architectures/a.so", ktqSet + "/LICENSE",
		"mine/kernels/k.so",
		"quant-only/quantizers/q.so",
		// None of these is a set.
		"no-plugins/architectures/readme.txt", "flat/a.so", "file.so",
		".download/architectures/a.so", "with space/architectures/a.so",
	} {
		write(f)
	}
	want := []PluginSet{
		{Name: "mine", SizeBytes: 5},
		{Name: "quant-only", SizeBytes: 5},
		{Name: ktqSet, RadianceVersion: "2.14.0", Build: "r0.7.19", SizeBytes: 10},
	}
	got := ListPluginSets(dir)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if got[0].Label() != "mine" || got[2].Label() != "radiance-ktq r0.7.19 (Radiance 2.14.0)" || PluginSetLabel("") != "" {
		t.Errorf("labels %q, %q", got[0].Label(), got[2].Label())
	}
}

func TestValidatePluginSets(t *testing.T) {
	glm := slices.IndexFunc(curatedModels, func(c Curated) bool { return c.Kernels != "" })
	for name, tc := range map[string]struct {
		change func(*Instance)
		want   string // "" is accepted
	}{
		"a set":            {func(i *Instance) { i.Plugins, i.PrevPlugins = ktqSet, "mine" }, ""},
		"a path":           {func(i *Instance) { i.Plugins = "../rad" }, "is not the name of a folder"},
		"a hidden folder":  {func(i *Instance) { i.Plugins = ".download" }, "is not the name of a folder"},
		"an earlier path":  {func(i *Instance) { i.PrevPlugins = "a/b" }, "is not the name of a folder"},
		"two search paths": {func(i *Instance) { i.Plugins, i.Env = "mine", []string{"RADIANCE_HOME=/x"} }, "choose a plugin set or set RADIANCE_HOME"},
		"own search path":  {func(i *Instance) { i.Env = []string{"RADIANCE_HOME=/x"} }, ""},
		"other variables":  {func(i *Instance) { i.Plugins, i.Env = "mine", []string{"RADIANCE_HOMES=/x"} }, ""},
		"a kernel list":    {func(i *Instance) { i.Plugins, i.Models[0].Curated = "mine", curatedModels[glm].ID }, "m needs its own list of kernel libraries"},
		"a list, and none": {func(i *Instance) { i.Models[0].Curated = curatedModels[glm].ID }, ""},
		"an earlier set":   {func(i *Instance) { i.PrevPlugins, i.Models[0].Curated = "mine", curatedModels[glm].ID }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			inst := testInstance(0)
			tc.change(&inst)
			err := Validate(inst)
			if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// A set is on the search path, before the image's own plugins, in every
// container of the instance. Without one nothing changes.
func TestPluginSetEnvironment(t *testing.T) {
	r := newRig(t)
	radiancetest.WritePluginSet(t, r.p.ModelsDir, "mine")
	radiancetest.WriteRadFile(t, r.p.ModelsDir, "o--r/m.rad", "mistrallarge5", "ktq")
	r.eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ ktq")
	plain := testInstance(0)
	plain.Env = []string{"RADIANCE_DS41_CHAIN=1"}
	with := plain
	with.Plugins = "mine"
	home := "RADIANCE_HOME=" + r.p.ModelsDir + "/rad-plugins/mine:/opt/radiance/share/radiance"

	before, _, err := BuildSpec(plain, r.p, r.gpus)
	if err != nil {
		t.Fatal(err)
	}
	if before.Labels[LabelEnv] != EnvHash(plain.Env) || len(before.Env) != 3 {
		t.Errorf("without a set: %q, %v", before.Env, before.Labels)
	}
	spec, _, err := BuildSpec(with, r.p, r.gpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(spec.Env) != 4 || spec.Env[1] != home {
		t.Errorf("env %q", spec.Env)
	}
	if h := spec.Labels[LabelEnv]; h == before.Labels[LabelEnv] || h == "" {
		t.Errorf("env label %q", h)
	}
	if !reflect.DeepEqual(spec.Mounts, before.Mounts) {
		t.Errorf("mounts %+v", spec.Mounts)
	}
	if !slices.Equal(plain.Env, with.Env) {
		t.Errorf("the instance's own variables changed: %q", with.Env)
	}
	// A container from before the instance had a set is not taken back.
	for want, c := range map[string][2]any{
		"environment changed": {with, before.Labels},
		"":                    {with, spec.Labels},
	} {
		if why := r.m.adoptMismatch(c[0].(Instance), c[1].(map[string]string), r.p, r.gpus); why != want {
			t.Errorf("adopt: %q, want %q", why, want)
		}
	}

	if err := r.m.Check(context.Background(), with, r.p); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.eng.CheckEnv, home) {
		t.Errorf("config check: %q", r.eng.CheckEnv)
	}
	if got := r.m.PluginProblems(context.Background(), with, r.p); got != nil {
		t.Fatalf("plugin check: %q", got)
	}
	if env := r.eng.PluginsRuns[0].Env; !slices.Contains(env, home) {
		t.Errorf("plugin check: %q", env)
	}
}

func TestPluginProblemsWithASet(t *testing.T) {
	r := newRig(t)
	radiancetest.WriteRadFile(t, r.p.ModelsDir, "o--r/m.rad", "mistrallarge5", "ktq")
	r.eng.PluginsLogs = radiancetest.PluginLines("quokka @ ktq")
	problems := func(set string) string {
		inst := testInstance(0)
		inst.Plugins = set
		return strings.Join(r.m.PluginProblems(context.Background(), inst, r.p), "\n")
	}
	if got := problems("mine"); got != "The plugin set mine is not in "+r.p.ModelsDir+"/rad-plugins. Choose another one, or put it back." {
		t.Errorf("a missing set: %q", got)
	}
	if n := len(r.eng.PluginsRuns); n != 0 {
		t.Errorf("%d runs for a missing set", n)
	}
	for set, want := range map[string]string{
		"mine": "No plugin of radiance:1 or of mine can load m: it needs one for mistrallarge5 at ktq. The radiance-ktq plugin set has plugins for this format. Choose or download it under Plugins.",
		// No hint to the set it has.
		ktqSet: "No plugin of radiance:1 or of radiance-ktq r0.7.19 (Radiance 2.14.0) can load m: it needs one for mistrallarge5 at ktq.",
	} {
		radiancetest.WritePluginSet(t, r.p.ModelsDir, set)
		if got := problems(set); got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}

	// The answer is kept until the set's files change.
	r.eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ ktq")
	if got := problems("mine"); got == "" {
		t.Error("the set was read again without a change")
	}
	so := filepath.Join(PluginSetDir(r.p.ModelsDir, "mine"), "architectures", "plugin.so")
	if err := os.WriteFile(so, []byte("a longer plugin than before"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := problems("mine"); got != "" {
		t.Errorf("after the set changed: %q", got)
	}
}

// Radiance would skip a folder that is not there and then say that it
// cannot load the model, so such an instance does not start, and one that
// runs is not stopped for it.
func TestMissingPluginSet(t *testing.T) {
	r := newRig(t)
	r.up.Store(true)
	ctx := context.Background()
	radiancetest.WritePluginSet(t, r.p.ModelsDir, "mine")
	inst := testInstance(0)
	inst.Plugins = "mine"
	cid := r.start(inst)
	r.waitState("main", process.StateRunning)
	if err := os.RemoveAll(PluginSetDir(r.p.ModelsDir, "mine")); err != nil {
		t.Fatal(err)
	}
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "The plugin set mine is not in") {
			t.Errorf("%s: %v", what, err)
		}
	}
	refused("RestartAsync", r.m.RestartAsync(inst, r.p, r.gpus))
	refused("Restart", r.m.Restart(ctx, inst, r.p, r.gpus))
	refused("ChangeImage", r.m.ChangeImage(ctx, inst, "radiance:1", r.p, r.gpus))
	if st := r.m.Status("main"); st.State != process.StateRunning || st.ContainerID != cid || r.eng.Called("stop ") != 0 {
		t.Errorf("the running container was touched: %+v, %v", st, r.eng.Calls)
	}
	if err := r.m.Stop("main"); err != nil {
		t.Fatal(err)
	}
	refused("Start", r.m.Start(ctx, inst, r.p, r.gpus))
	refused("StartAsync", r.m.StartAsync(inst, r.p, r.gpus))
	if st := r.m.Status("main"); st.State != process.StateStopped || r.eng.Called("create ") != 1 {
		t.Errorf("state %+v, %v", st, r.eng.Calls)
	}

	err := CheckPluginSet("/srv/a:b", inst)
	if err == nil || !strings.Contains(err.Error(), "has a colon") {
		t.Errorf("a colon: %v", err)
	}
	if err := CheckPluginSet("/srv/a:b", testInstance(0)); err != nil {
		t.Errorf("a colon without a set: %v", err)
	}
}

func TestUsesPluginSet(t *testing.T) {
	for name, tc := range map[string]struct {
		plugins, home string
		want          bool
	}{
		"its set":             {"mine", "", true},
		"another set":         {"mine-2", "", false},
		"in the search path":  {"", "/m/rad-plugins/mine:/opt/radiance/share/radiance", true},
		"a folder in it":      {"", "/opt/radiance/share/radiance:/m/rad-plugins/mine/build/", true},
		"a longer name":       {"", "/m/rad-plugins/mine-2", false},
		"the folder above it": {"", "/m/rad-plugins", false},
		"none":                {"", "", false},
	} {
		inst := Instance{Plugins: tc.plugins}
		if tc.home != "" {
			inst.Env = []string{"A=/m/rad-plugins/mine", "RADIANCE_HOME=" + tc.home}
		}
		if got := inst.UsesPluginSet("/m", "mine"); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
