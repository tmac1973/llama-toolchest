package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// configYAML is a serve config for a model file.
func configYAML(model string, tp, context int, memory string) string {
	return fmt.Sprintf("memory: {%s}\nmodels:\n  m:\n    model: /models/%s\n    tp: %d\n    max-model-len: %d\n", memory, model, tp, context)
}

// configsServer has a repo o/r with these files, four GPUs of 32 GB, and
// 188 GiB of RAM: what a machine with 192 GiB reports.
func configsServer(t *testing.T, pages map[string]string) *Server {
	t.Helper()
	texts := map[string]string{}
	var files []modelsource.RepoFile
	for name, text := range pages {
		texts["o/r/"+name] = text
		files = append(files, modelsource.RepoFile{Path: name})
	}
	slices.SortFunc(files, func(a, b modelsource.RepoFile) int { return strings.Compare(a.Path, b.Path) })
	s := radianceCardServer(t, texts, map[string][]modelsource.RepoFile{"o/r": files})
	s.testGPUReadings = func() []monitor.GPUInfo {
		gpus := make([]monitor.GPUInfo, 4)
		for i := range gpus {
			gpus[i] = monitor.GPUInfo{Index: i, Arch: "gfx1201", VRAMTotalMiB: 32624}
		}
		return gpus
	}
	s.testHardware = &models.Hardware{RAMTotalMiB: 188 * 1024}
	return s
}

// A repo with a config for each number of GPUs and size of RAM, as the
// DeepSeek V4.1 ones have: 20 of them, with tp 1 first.
func manyConfigs(card string) map[string]string {
	pages := map[string]string{"README.md": card, "m.rad": ""}
	for tp := 1; tp <= 4; tp++ {
		for _, gib := range []int{64, 96, 128, 192, 256} {
			pages[fmt.Sprintf("configs/tp%d-ds41-%dgib.yaml", tp, gib)] = configYAML("m.rad", tp, tp*gib*1024, "")
		}
	}
	return pages
}

// The dialog offers the config that fits the chosen GPUs and the RAM, and
// lists the others with what they need.
func TestRadianceConfigList(t *testing.T) {
	s := configsServer(t, manyConfigs("# M\n"))
	all := "o--r/m.rad"
	const best = `<option value="" selected>Best fit: configs/tp%d-ds41-192gib.yaml (TP %d, %dK)</option>`
	wantTexts(t, getRadianceCard(t, s, all), []string{
		fmt.Sprintf(best, 4, 4, 768), `data-tp="4" data-context="768"`,
		`<option value="configs/tp1-ds41-64gib.yaml">configs/tp1-ds41-64gib.yaml (TP 1, 64K)</option>`,
		`configs/tp4-ds41-256gib.yaml (TP 4, 1024K, needs more RAM)</option>`,
	}, []string{"needs more GPUs", "this machine has"})

	// The chosen GPUs count, not those of the machine.
	page := cardWithFields(t, s, all, "&gpu=1&gpu=3")
	wantTexts(t, page, []string{fmt.Sprintf(best, 2, 2, 384), `data-tp="2"`, "configs/tp3-ds41-64gib.yaml (TP 3, 192K, needs more GPUs)"}, nil)

	// A pick stays when the GPUs change, and the best fit is the first of the
	// list then too. One that the repo does not have is no pick.
	pick := "&model_config=configs/tp2-ds41-96gib.yaml"
	page = cardWithFields(t, s, all, pick+"&gpu=0")
	wantTexts(t, page, []string{`<option value="configs/tp2-ds41-96gib.yaml" selected>configs/tp2-ds41-96gib.yaml (TP 2, 192K, needs more GPUs)</option>`,
		`<option value="">Best fit: configs/tp1-ds41-192gib.yaml`, `data-tp="2" data-context="192"`}, nil)
	if n := strings.Count(page, " selected>"); n != 1 {
		t.Errorf("%d selected:\n%s", n, page)
	}
	wantTexts(t, cardWithFields(t, s, all, "&model_config=gone.yaml"), []string{fmt.Sprintf(best, 4, 4, 768)}, nil)
}

func cardWithFields(t *testing.T, s *Server, file, fields string) string {
	t.Helper()
	rec := radianceAPI(s, "GET", "/api/radiance/models/card?model_file="+file+fields, "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

// The settings in the model card come first, unless they do not fit and a
// config file does.
func TestRadianceConfigsNextToTheCard(t *testing.T) {
	block := func(tp, context int, memory string) string {
		return "```yaml\n" + configYAML("m.rad", tp, context, memory) + "```\n"
	}
	two, four := configYAML("m.rad", 2, 65536, ""), configYAML("m.rad", 4, 65536, "")
	for name, tc := range map[string]struct {
		pages     map[string]string
		want, not []string
	}{
		"the card fits": {map[string]string{"README.md": block(2, 131072, ""), "a-tp4.yaml": four},
			[]string{`selected>Best fit: model card (TP 2, 128K)<`, `<option value="a-tp4.yaml">a-tp4.yaml (TP 4, 64K)<`}, nil},
		"the card needs more RAM": {map[string]string{"README.md": block(4, 131072, "host-mib: 233472"), "a-tp2.yaml": two},
			[]string{`selected>Best fit: a-tp2.yaml (TP 2, 64K)<`, `<option value="card">model card (TP 4, 128K, needs more RAM)<`}, nil},
		"the card needs larger GPUs": {map[string]string{"README.md": block(2, 131072, "gpu-memory-mib: 48000"), "a-tp2.yaml": two},
			[]string{`selected>Best fit: a-tp2.yaml (TP 2, 64K)<`, `model card (TP 2, 128K, needs larger GPUs)<`}, nil},
		"nothing fits": {map[string]string{"README.md": block(8, 131072, ""), "a-tp6.yaml": configYAML("m.rad", 6, 65536, "")},
			[]string{`selected>Best fit: model card (TP 8, 128K, needs more GPUs)<`, "These settings use TP 8, but this machine has 4 GPUs."}, nil},
		"a file with the card's settings": {map[string]string{"README.md": block(2, 65536, ""), "a-tp2.yaml": two},
			[]string{"Publisher's settings: TP 2, 64K"}, []string{"<select"}},
		"a file for another model": {map[string]string{"README.md": block(2, 131072, ""), "b-tp4.yaml": configYAML("b.rad", 4, 65536, "")},
			[]string{"Publisher's settings: TP 2, 128K"}, []string{"<select", "b-tp4"}},
	} {
		t.Run(name, func(t *testing.T) {
			wantTexts(t, getRadianceCard(t, configsServer(t, tc.pages), "o--r/m.rad"), tc.want, tc.not)
		})
	}
}

// Only configs for the model file are in the list: a config whose model has
// a name that ends the same is not one. When no config is for the file, the
// best of the others shows, as before, but no list.
func TestRadianceConfigsOfOtherModels(t *testing.T) {
	pages := map[string]string{
		"README.md": "# M\n", "a-tp1.yaml": configYAML("m.rad", 1, 65536, ""), "b-tp2.yaml": configYAML("m.rad", 2, 65536, ""),
		"c-tp4.yaml": configYAML("big-m.rad", 4, 65536, ""), "broken.yaml": "a: [", "recipes/x-tp4.yaml": configYAML("m.rad", 4, 65536, ""),
	}
	s := configsServer(t, pages)
	wantTexts(t, getRadianceCard(t, s, "o--r/m.rad"), []string{"Best fit: b-tp2.yaml", "a-tp1.yaml"}, []string{"c-tp4", "x-tp4", "broken"})
	wantTexts(t, getRadianceCard(t, s, "o--r/big-m.rad"), []string{"From the repo file c-tp4.yaml."}, []string{"<select"})
	wantTexts(t, getRadianceCard(t, s, "o--r/new.rad"), []string{"From the repo file c-tp4.yaml."}, []string{"<select"})
}

// The user can pick any config of the repo, so a download of the model gets
// the files of all of them.
func TestRadianceCompanionsOfEveryConfig(t *testing.T) {
	config := func(tp int, template string) string {
		return configYAML("m.rad", tp, 65536, "") + "    override-chat-template: /models/" + template + "\n"
	}
	s := configsServer(t, map[string]string{"README.md": "# M\n", "m.rad": "", "one.jinja": "", "two.jinja": "", "three.jinja": "",
		"tp1.yaml": config(1, "one.jinja"), "tp2.yaml": config(2, "two.jinja"), "tp4.yaml": config(4, "two.jinja")})
	if got := s.radianceCompanions(t.Context(), "o/r", "m.rad"); !slices.Equal(got, []string{"two.jinja", "one.jinja"}) {
		t.Errorf("companions = %v", got)
	}
}

func TestRankRadianceConfigs(t *testing.T) {
	// A file is name:tp:host-mib:gpu-memory-mib, with ! when the card names it.
	rank := func(rig radianceRig, files ...string) string {
		var configs []radianceConfig
		for _, f := range files {
			var c radianceConfig
			f, c.named = strings.CutSuffix(f, "!")
			parts := strings.Split(f+":::", ":")
			c.File = parts[0]
			for i, into := range []*int{&c.TP, &c.HostMiB, &c.GPUMiB} {
				if parts[i+1] != "" {
					if _, err := fmt.Sscan(parts[i+1], into); err != nil {
						t.Fatal(err)
					}
				}
			}
			c.needs()
			configs = append(configs, c)
		}
		rankRadianceConfigs(configs, rig)
		var out []string
		for _, c := range configs {
			out = append(out, c.File)
		}
		return strings.Join(out, " ")
	}
	rig := radianceRig{GPUs: 2, GPUMiB: 32624, RAMMiB: 125 * 1024}
	for name, tc := range map[string]struct {
		rig   radianceRig
		files []string
		want  string
	}{
		"GPUs":                     {rig, []string{"a:1", "b:4", "c:2", "d:3"}, "c a d b"},
		"no tp is 1":               {rig, []string{"a:", "b:2"}, "b a"},
		"RAM in the name":          {rig, []string{"a-64gib:2", "b-256gib:2", "c-128gib:2", "d-192gib:2"}, "c-128gib a-64gib d-192gib b-256gib"},
		"RAM that is pinned":       {rig, []string{"a:2:60000", "b:2:200000", "c:2:110000", "d:2"}, "c a d b"},
		"the name before the pin":  {rig, []string{"a-256gib:2:90000", "b-96gib:2:80000"}, "b-96gib a-256gib"},
		"fewer GPUs that fit":      {rig, []string{"a-256gib:2", "b-128gib:1"}, "b-128gib a-256gib"},
		"GPU memory in the name":   {rig, []string{"rx9070xt-16gb:1", "r9700-32gb:1", "pro-48gb:1"}, "r9700-32gb rx9070xt-16gb pro-48gb"},
		"GPU memory that is set":   {rig, []string{"a:1::15000", "b:1::31000", "c:1::47000"}, "b a c"},
		"the count of the GPUs":    {rig, []string{"tp2-2x24gb:2", "tp2-2x32gb:2"}, "tp2-2x32gb tp2-2x24gb"},
		"a large GB is RAM":        {rig, []string{"a-256gb:2", "b:2"}, "b a-256gb"},
		"the card names it":        {rig, []string{"a:2", "b:2!", "c:2"}, "b a c"},
		"all the same":             {rig, []string{"b:2", "a:2", "c:2"}, "b a c"},
		"an unknown machine":       {radianceRig{}, []string{"b:1:9", "a:4:8", "c:2:7"}, "b a c"},
		"RAM does not choose a tp": {rig, []string{"a-128gib:1", "b-64gib:2"}, "b-64gib a-128gib"},
	} {
		if got := rank(tc.rig, tc.files...); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}

// The rig has the smallest of the chosen GPUs.
func TestRadianceRig(t *testing.T) {
	s := configsServer(t, nil)
	s.testGPUReadings = func() []monitor.GPUInfo {
		return []monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 32624}, {Index: 1, VRAMTotalMiB: 16304}, {Index: 2, VRAMTotalMiB: 512, IsIGPU: true}}
	}
	const ram = 188 * 1024
	for _, tc := range []struct {
		chosen []string
		want   radianceRig
	}{
		{nil, radianceRig{2, 16304, ram}},
		{[]string{"0"}, radianceRig{1, 32624, ram}},
		{[]string{"0", "1"}, radianceRig{2, 16304, ram}},
	} {
		if got := s.radianceRig(tc.chosen); got != tc.want {
			t.Errorf("%v: %+v, want %+v", tc.chosen, got, tc.want)
		}
	}
}
