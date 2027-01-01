package radiance

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// pluginLines reads real output of rad-info --plugins.
func pluginLines(t *testing.T, file string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// ktqRow is a row that the radiance-ktq set adds.
var ktqRow = []string{
	"  22 nemochonk_ktq    0.1.0    architecture  mistrallarge5 @ ktq, mistrallarge5 @ exl3",
	"     /plugins/architectures/nemochonk_ktq.so",
}

func TestParsePlugins(t *testing.T) {
	stock := pluginLines(t, "plugins-2.14.0.txt")
	table, ok := ParsePlugins(stock)
	pairs, kinds := 0, map[string]int{}
	for _, p := range table.Plugins {
		pairs += len(p.Serves)
		kinds[p.Kind]++
		if p.Version == "" || !strings.HasSuffix(p.Path, ".so") {
			t.Errorf("row %+v", p)
		}
	}
	if !ok || table.Home != "/opt/radiance/share/radiance" || len(table.Errors) != 0 || pairs != 101 ||
		len(table.Plugins) != 77 || kinds["quantizers"] != 1 {
		t.Errorf("ok %v, home %q, errors %q, %d pairs, %d rows, kinds %v", ok, table.Home, table.Errors, pairs, len(table.Plugins), kinds)
	}
	if got := table.serving("mistrallarge5"); !slices.Equal(got, []RadNeed{{"mistrallarge5", ""}, {"mistrallarge5", "w8a8_fwht128"}}) {
		t.Errorf("mistrallarge5: %+v", got)
	}
	need := RadNeed{"mistrallarge5", "ktq"}
	if table.Serves(need) || !table.Serves(RadNeed{"mistrallarge5", ""}) || table.Serves(RadNeed{"nosuch", ""}) {
		t.Error("the stock image serves the wrong files")
	}
	if set, ok := ParsePlugins(slices.Concat(stock, ktqRow)); !ok || !set.Serves(need) || !set.Serves(RadNeed{"mistrallarge5", "exl3"}) {
		t.Error("the image with the set does not serve ktq and exl3")
	}

	table, ok = ParsePlugins(pluginLines(t, "plugins-refused.txt"))
	if ok || len(table.Errors) != 1 || !strings.HasPrefix(table.Errors[0], "plugin '/plugins/architectures/old_mistral.so' was built") {
		t.Errorf("refused: ok %v, errors %q", ok, table.Errors)
	}
	for name, lines := range map[string][]string{
		"nothing":                              nil,
		"no such option":                       {"rad-info: unrecognised argument '--plugins'. Try --help."},
		"rows that do not say what they serve": {"plugins on /x", "  1 hyv3 0.1.0 architecture hyv3"},
	} {
		if table, ok := ParsePlugins(lines); ok || len(table.Errors) != 0 {
			t.Errorf("%s: ok %v, %+v", name, ok, table)
		}
	}
}

func TestPluginProblems(t *testing.T) {
	r := newRig(t)
	r.eng.PluginsLogs = pluginLines(t, "plugins-2.14.0.txt")
	for file, need := range map[string][2]string{
		"o--r/ktq.rad":   {"mistrallarge5", "ktq"},
		"o--r/stock.rad": {"mistrallarge5", "w8a8_fwht128"},
		"o--r/plain.rad": {"qwen4exp", ""},
		"o--r/other.rad": {"quokka", "w8a8_fwht128"},
		// Radiance can give it to another plugin of the family.
		"o--r/fp8.rad": {"mistrallarge5", "fp8_e4m3"},
	} {
		radiancetest.WriteRadFile(t, r.p.ModelsDir, file, need[0], need[1])
	}
	bad := filepath.Join(r.p.ModelsDir, "rad", "o--r", "bad.rad")
	if err := os.WriteFile(bad, []byte("rad"), 0o644); err != nil {
		t.Fatal(err)
	}
	instance := func(files ...string) Instance {
		inst := testInstance(0)
		inst.Models = nil
		for _, f := range files {
			inst.Models = append(inst.Models, ModelEntry{Name: strings.TrimSuffix(filepath.Base(f), ".rad"), File: f, TP: 1})
		}
		return inst
	}
	problems := func(inst Instance) []string {
		return r.m.PluginProblems(context.Background(), inst, r.p)
	}

	if got := problems(instance("o--r/stock.rad", "o--r/plain.rad", "o--r/fp8.rad", "o--r/bad.rad", "o--r/missing.rad", "o--checkpoint")); got != nil {
		t.Errorf("models that load, or whose need is not known: %q", got)
	}
	want := []string{
		"No plugin of radiance:1 can load ktq: it needs one for mistrallarge5 at ktq. There are plugins for mistrallarge5 (unquantised), mistrallarge5 at w8a8_fwht128. The radiance-ktq plugin set has plugins for this format. Choose or download it under Plugins.",
		"No plugin of radiance:1 can load other: it needs one for quokka at w8a8_fwht128.",
	}
	if got := problems(instance("o--r/ktq.rad", "o--r/stock.rad", "o--r/other.rad")); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	err := r.m.CheckPlugins(context.Background(), instance("o--r/ktq.rad", "o--r/other.rad"), r.p)
	if err == nil || err.Error() != strings.Join(want, "\n") {
		t.Errorf("CheckPlugins: %v", err)
	}

	// All of that took one container. It had the models folder and no
	// GPUs or network, and it needed no config folder.
	if len(r.eng.PluginsRuns) != 1 {
		t.Fatalf("%d runs of rad-info, want 1", len(r.eng.PluginsRuns))
	}
	spec := r.eng.PluginsRuns[0]
	if len(spec.Mounts) != 1 || spec.Mounts[0].Target != r.p.ModelsDir || !spec.Mounts[0].ReadOnly || spec.NetworkMode != "none" || len(spec.Devices) != 0 {
		t.Errorf("spec %+v", spec)
	}
	if _, err := os.Stat(ConfigDir(r.p.DataDir, "main")); !os.IsNotExist(err) {
		t.Errorf("a config folder was made (%v)", err)
	}
	if n := len(r.eng.Ctrs); n != 0 {
		t.Errorf("%d containers left", n)
	}

	// Another environment is read again, and so is a RADIANCE_HOME each
	// time: the files there can change.
	inst := instance("o--r/ktq.rad")
	inst.Env = []string{"RADIANCE_KERNELS=glm"}
	problems(inst)
	problems(inst)
	if n := len(r.eng.PluginsRuns); n != 2 {
		t.Errorf("%d runs after another environment, want 2", n)
	}
	inst.Env = []string{"RADIANCE_HOME=/plugins:/opt/radiance/share/radiance"}
	r.eng.PluginsLogs = slices.Concat(r.eng.PluginsLogs, ktqRow)
	if got := problems(inst); got != nil {
		t.Errorf("with the set: %q", got)
	}
	if got := r.eng.PluginsRuns[2].Env; !slices.Equal(got, inst.Env) {
		t.Errorf("environment %q", got)
	}
	r.eng.PluginsExit, r.eng.PluginsLogs = 1, pluginLines(t, "plugins-refused.txt")
	got := problems(inst)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Radiance refused the plugins: plugin '/plugins/architectures/old_mistral.so' was built against ABI version 53") ||
		!strings.HasSuffix(got[0], "A plugin works only with the Radiance release it was built for.") {
		t.Errorf("refused: %q", got)
	}
	if n := len(r.eng.PluginsRuns); n != 4 {
		t.Errorf("%d runs with a RADIANCE_HOME, want 4", n)
	}
}

// Without a table of the image's plugins nothing is refused.
func TestPluginProblemsWithoutATable(t *testing.T) {
	for name, set := range map[string]func(*radiancetest.FakeEngine){
		"no output": func(e *radiancetest.FakeEngine) {},
		"old rad-info": func(e *radiancetest.FakeEngine) {
			e.PluginsExit, e.PluginsLogs = 2, []string{"rad-info: unrecognised argument '--plugins'. Try --help."}
		},
		"another error": func(e *radiancetest.FakeEngine) {
			e.PluginsExit, e.PluginsLogs = 1, []string{"E device: cannot open /dev/kfd"}
		},
		"no rad-info": func(e *radiancetest.FakeEngine) {
			e.OnCall = func(_ context.Context, call string) error {
				if strings.HasPrefix(call, "start ") {
					return &containerapi.APIError{Status: 400, Message: "rad-info: executable file not found"}
				}
				return nil
			}
		},
		"no image": func(e *radiancetest.FakeEngine) { e.Images = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			radiancetest.WriteRadFile(t, r.p.ModelsDir, "o--r/m.rad", "mistrallarge5", "ktq")
			set(r.eng)
			if got := r.m.PluginProblems(context.Background(), testInstance(0), r.p); got != nil {
				t.Errorf("got %q", got)
			}
		})
	}
}

func TestRefusedPluginsShowsAFew(t *testing.T) {
	got := refusedPlugins([]string{"plugin a", "device x", "plugin b", "plugin c", "plugin d", "plugin e"})
	if got != "Radiance refused the plugins: plugin a; plugin b; plugin c; and 2 more." {
		t.Errorf("got %q", got)
	}
}

// Notes about a kernel order: names that the image and the set do not have,
// and a set whose own libraries are left out.
func TestKernelNotes(t *testing.T) {
	r := newRig(t)
	stock := pluginLines(t, "plugins-2.14.0.txt")
	radiancetest.WritePluginSet(t, r.p.ModelsDir, "mine")
	withSet := slices.Concat(stock, []string{
		"  90 halo             0.1.0    kernels          4 kernel(s),   1 schema(s), built for gfx1201",
		"     " + filepath.Join(PluginSetDir(r.p.ModelsDir, "mine"), "kernels", "libhalo2.so"),
	})
	const leftOut = "The kernel order leaves out the libraries of the plugin set: halo. Add them to the list, or remove the list."
	for name, tc := range map[string]struct {
		yaml, set string
		env       []string
		want      []string
	}{
		"no order":              {},
		"no order with a set":   {set: "mine"},
		"every way to name one": {yaml: "server: {kernels: 'libr4d:r4d,spechub.so,/opt/x/libglm.so,libspechub'}"},
		"unknown":               {yaml: "server: {kernels: [libr4d, halo]}", want: []string{"The kernel order names halo. This image does not have it."}},
		"unknown in the variable": {env: []string{"RADIANCE_KERNELS=a:libr4d:b"},
			want: []string{"The kernel order names a, b. This image does not have them."}},
		"the YAML wins over the variable": {yaml: "server: {kernels: libr4d}", env: []string{"RADIANCE_KERNELS=nosuch"}},
		"an architecture is not one":      {yaml: "server: {kernels: hyv3}", want: []string{"The kernel order names hyv3. This image does not have it."}},
		"the set is left out":             {yaml: "server: {kernels: libr4d}", set: "mine", want: []string{leftOut}},
		"the set by its name":             {yaml: "server: {kernels: 'halo,libr4d'}", set: "mine"},
		"the set by its file":             {yaml: "server: {kernels: 'halo2,libr4d'}", set: "mine"},
		"both": {yaml: "server: {kernels: nosuch}", set: "mine",
			want: []string{"The kernel order names nosuch. This image and its plugin set do not have it.", leftOut}},
		"a set that is not there": {yaml: "server: {kernels: nosuch}", set: "gone"},
		"YAML that is not valid":  {yaml: "server: [", env: []string{"RADIANCE_KERNELS=nosuch"}},
	} {
		inst := testInstance(0)
		inst.ExtraYAML, inst.Env, inst.Plugins = tc.yaml, tc.env, tc.set
		r.eng.PluginsLogs = stock
		if tc.set != "" {
			r.eng.PluginsLogs = withSet
		}
		if got := r.m.KernelNotes(context.Background(), inst, r.p); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	// rad-info hides the libraries that the variable leaves out, so it runs
	// without it.
	for _, run := range r.eng.PluginsRuns {
		if slices.ContainsFunc(run.Env, func(kv string) bool { return strings.HasPrefix(kv, "RADIANCE_KERNELS") }) {
			t.Errorf("rad-info ran with %q", run.Env)
		}
	}
	// A curated model's order wins over the variable, and is not the user's.
	glm, _ := FindCurated("glm-5.3-flash")
	inst := testInstance(0)
	inst.Models, inst.Env = []ModelEntry{glm.Entry}, []string{"RADIANCE_KERNELS=nosuch"}
	if got := r.m.KernelNotes(context.Background(), inst, r.p); got != nil {
		t.Errorf("curated: %q", got)
	}
	inst = testInstance(0)
	inst.Image, inst.ExtraYAML = "gone:1", "server: {kernels: nosuch}"
	if got := r.m.KernelNotes(context.Background(), inst, r.p); got != nil {
		t.Errorf("an image that is not there: %q", got)
	}
}
