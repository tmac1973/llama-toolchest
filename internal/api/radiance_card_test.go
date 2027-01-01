package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// radianceCardServer is radianceServer with fake model cards and repo
// files: pages maps "owner/repo/file" to its text.
func radianceCardServer(t *testing.T, pages map[string]string, files map[string][]modelsource.RepoFile) *Server {
	t.Helper()
	s, _, _ := radianceServer(t)
	s.hfRepoFake = &hfFake{files: files}
	s.radianceCardFake = func(ctx context.Context, u string) ([]byte, error) {
		p, _ := url.Parse(u)
		parts := strings.SplitN(strings.TrimPrefix(p.Path, "/"), "/", 5) // owner/repo/raw/main/file
		if len(parts) == 5 {
			if text, ok := pages[parts[0]+"/"+parts[1]+"/"+parts[4]]; ok {
				return []byte(text), nil
			}
		}
		return nil, errors.New("404 Not Found")
	}
	return s
}

func getRadianceCard(t *testing.T, s *Server, file string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/radiance/models/card?model_file="+url.QueryEscape(file), nil)
	w := httptest.NewRecorder()
	s.handleRadianceModelCard(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	return w.Body.String()
}

func TestRadianceModelCardYAMLBlock(t *testing.T) {
	card := "# M\n\n```yaml\nmodels:\n  m-chat:\n    model: /models/m.rad\n    tp: 2\n    max-model-len: 131072\n    kv-cache-dtype: i8\n" +
		"    override-chat-template: /home/me/t.jinja\n```\n"
	s := radianceCardServer(t, map[string]string{"o/r/README.md": card}, nil)
	page := getRadianceCard(t, s, "o--r/m.rad")
	for _, want := range []string{
		"Settings from the model card&#39;s YAML block", "TP 2", "context 128K",
		`data-name="m-chat"`, `data-tp="2"`, `data-context="128"`, `data-yaml="kv-cache-dtype: i8`,
		"override-chat-template: /home/me/t.jinja — a path on the card author&#39;s machine",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q in:\n%s", want, page)
		}
	}
	if strings.Contains(page, "estimate") || strings.Contains(page, "this machine has") {
		t.Errorf("tp 2 fits the 2 GPUs and is not an estimate:\n%s", page)
	}
}

// A card without settings: the repo's *.radiance.yaml is read, the one for
// the file first.
func TestRadianceModelCardRepoFile(t *testing.T) {
	files := map[string][]modelsource.RepoFile{"o/r": {
		{Path: "README.md"}, {Path: "recipes/x.yaml"}, {Path: "a-tp1.radiance.yaml"}, {Path: "b-tp2.radiance.yaml"},
	}}
	pages := map[string]string{
		"o/r/README.md":           "# M\n\nNo serve block here.\n",
		"o/r/a-tp1.radiance.yaml": "models:\n  a:\n    model: /models/a.rad\n    tp: 1\n",
		"o/r/b-tp2.radiance.yaml": "models:\n  b:\n    model: /models/b.rad\n    tp: 2\n    max-model-len: 65536\n",
		"o/r/recipes/x.yaml":      "models:\n  x:\n    tp: 4\n",
	}
	s := radianceCardServer(t, pages, files)
	page := getRadianceCard(t, s, "o--r/b.rad")
	if !strings.Contains(page, "Settings from the repo file b-tp2.radiance.yaml") || !strings.Contains(page, `data-tp="2"`) {
		t.Errorf("b's file not used:\n%s", page)
	}
}

// Nothing from the publisher: tp is estimated from the file size.
func TestRadianceModelCardEstimate(t *testing.T) {
	s := radianceCardServer(t, map[string]string{"o/r/README.md": "# M\n"}, nil)
	dir := filepath.Join(s.radModelsDir(), "o--r")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "big.rad"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(40 << 30); err != nil { // sparse: 40 GiB, more than 80 % of one 32 GB card
		t.Fatal(err)
	}
	f.Close()
	page := getRadianceCard(t, s, "o--r/big.rad")
	for _, want := range []string{"The model card has no serve settings.", "TP 2 (an estimate from the file size)", `data-name="big"`} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q in:\n%s", want, page)
		}
	}
}

// A file too big for the GPUs gets a warning, not a tp that cannot work.
func TestRadianceModelCardEstimateTooBig(t *testing.T) {
	s := radianceCardServer(t, map[string]string{"o/r/README.md": "# M\n"}, nil)
	dir := filepath.Join(s.radModelsDir(), "o--r")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "huge.rad"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(100 << 30); err != nil {
		t.Fatal(err)
	}
	f.Close()
	page := getRadianceCard(t, s, "o--r/huge.rad")
	if !strings.Contains(page, "By its file size the model needs about 4 GPUs, but this machine has 2.") {
		t.Errorf("no warning:\n%s", page)
	}
}

// A card's settings for the whole instance are on the button, and the line
// names them. What depends on the author's machine is listed as not used.
func TestRadianceModelCardInstanceSettings(t *testing.T) {
	const models = "models:\n  m:\n    model: /models/m.rad\n    tp: 1\n"
	card := "```yaml\nserver:\n  port: 9000\n  kernels: libr4d:spechub\nmemory:\n  gpu-headroom-mib: 512\n  host-mib: 65536\n" + models + "```\n"
	s := radianceCardServer(t, map[string]string{"o/r/README.md": card, "o/plain/README.md": "```yaml\n" + models + "```\n"}, nil)
	page := getRadianceCard(t, s, "o--r/m.rad")
	for _, want := range []string{
		"TP 1, instance settings (memory.gpu-headroom-mib, server.kernels).",
		"data-instance-yaml=\"memory:\n  gpu-headroom-mib: 512\nserver:\n  kernels: libr4d,spechub\n\"",
		`<small class="radiance-card-result" role="status"`,
		"memory.host-mib: 65536 — it depends on the card author&#39;s machine",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q in:\n%s", want, page)
		}
	}
	page = getRadianceCard(t, s, "o--plain/m.rad")
	if !strings.Contains(page, `data-instance-yaml=""`) || strings.Contains(page, "radiance-card-result") || strings.Contains(page, "instance settings (") {
		t.Errorf("a card without instance settings:\n%s", page)
	}
}

// A card's tp above the number of GPUs: the file's size says whether fewer
// GPUs can do. radianceServer has two GPUs of 32 GB.
func TestRadianceModelCardTooManyGPUs(t *testing.T) {
	card := "```yaml\nmodels:\n  m:\n    model: /models/m.rad\n    tp: 4\n```\n"
	for name, tc := range map[string]struct {
		gib  int64
		want string
	}{
		"fits":           {20, "The card uses TP 4, but this machine has 2 GPUs. By its file size the model fits on 1. You may have to lower the context."},
		"fits on both":   {40, "The card uses TP 4, but this machine has 2 GPUs. By its file size the model fits on 2. You may have to lower the context."},
		"does not fit":   {70, "The card uses TP 4, but this machine has 2 GPUs. By its file size the model needs about 3."},
		"size not known": {0, "The card uses TP 4, but this machine has 2 GPUs. The model may not fit on fewer GPUs."},
	} {
		s := radianceCardServer(t, map[string]string{"o/r/README.md": card}, nil)
		if tc.gib > 0 {
			file := filepath.Join(s.radModelsDir(), "o--r", "m.rad")
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(os.WriteFile(file, nil, 0o644), os.Truncate(file, tc.gib<<30)); err != nil {
				t.Fatal(err)
			}
		}
		page := strings.Join(strings.Fields(getRadianceCard(t, s, "o--r/m.rad")), " ")
		if !strings.Contains(page, tc.want) || strings.Contains(page, "(an estimate") {
			t.Errorf("%s: missing %q in:\n%s", name, tc.want, page)
		}
	}
}

// A card that mentions radiance-ktq gives a note, with settings or without,
// for a file on the disk whose header does not name a format of the set.
func TestRadianceModelCardPluginNote(t *testing.T) {
	const (
		note    = "The model card mentions the radiance-ktq plugin set. If the model does not start, choose that set under <em>Plugins</em>."
		mention = "# M\n\nNeeds the official [Radiance-KTQ](https://example.com) plugins.\n"
		block   = "```yaml\nmodels:\n  m:\n    model: /models/m.rad\n    tp: 1\n```\n"
		config  = "models:\n  m:\n    model: /models/m.rad\n    tp: 1\n"
	)
	files := map[string][]modelsource.RepoFile{"o/r": {{Path: "m.radiance.yaml"}}}
	for name, tc := range map[string]struct {
		card, config string
		arch, quant  string // of the file, no file without an arch
		want         bool
		settings     string // in the page
	}{
		"settings in the card":  {mention + block, "", "qwen4", "iq8r", true, "Settings from the model card"},
		"settings in a config":  {mention, config, "qwen4", "iq8r", true, "Settings from the repo file m.radiance.yaml"},
		"no settings":           {mention, "", "qwen4", "iq8r", true, "The model card has no serve settings."},
		"a file in the format":  {mention + block, "", "qwen4", "ktq", false, "Settings from the model card"},
		"not on the disk":       {mention + block, "", "", "", false, "Settings from the model card"},
		"no mention":            {"# M\n" + block, "", "qwen4", "iq8r", false, "Settings from the model card"},
		"no mention, no answer": {"# M\n", "", "", "", false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			pages := map[string]string{"o/r/README.md": tc.card}
			if tc.config != "" {
				pages["o/r/m.radiance.yaml"] = tc.config
			}
			s := radianceCardServer(t, pages, files)
			if tc.arch != "" {
				radiancetest.WriteRadFile(t, s.cfg.ModelsPath(), "o--r/m.rad", tc.arch, tc.quant)
			}
			page := getRadianceCard(t, s, "o--r/m.rad")
			if got := strings.Contains(page, note); got != tc.want {
				t.Errorf("the note shows: %v, want %v:\n%s", got, tc.want, page)
			}
			if !strings.Contains(page, tc.settings) || (tc.settings == "" && strings.TrimSpace(page) != "") {
				t.Errorf("lacks %q:\n%s", tc.settings, page)
			}
		})
	}
}

// Without settings and a tp, the note stands alone: here the GPUs are not
// known, so there is no estimate.
func TestRadianceModelCardPluginNoteAlone(t *testing.T) {
	s := radianceCardServer(t, map[string]string{"o/r/README.md": "Made for radiance-ktq."}, nil)
	s.testGPUReadings = func() []monitor.GPUInfo { return nil }
	radiancetest.WriteRadFile(t, s.cfg.ModelsPath(), "o--r/m.rad", "qwen4", "iq8r")
	page := getRadianceCard(t, s, "o--r/m.rad")
	if !strings.Contains(page, "mentions the radiance-ktq plugin set") || strings.Contains(page, "TP 0") || strings.Contains(page, "no serve settings") {
		t.Errorf("page:\n%s", page)
	}
}

const (
	publicImageText = "The card runs the model with the image <code style=\"display:inline;overflow-wrap:anywhere;\">ghcr.io/x/radiance-lab:1</code>, not with the stock one."
	localImageText  = "The model card runs this model with <code style=\"display:inline;overflow-wrap:anywhere;\">localhost/radiance-lab:1</code>, an image that its author built. It cannot be downloaded. " +
		`<a href="https://huggingface.co/o/r" target="_blank" rel="noopener" title="Opens the model card on Hugging Face.">The card</a> may say how to build it.`
)

// The image that a card names shows wherever the settings come from, and
// without any. A local one has no button.
func TestRadianceModelCardImage(t *testing.T) {
	const (
		public = "# M\n\nRuns with `ghcr.io/x/radiance-lab:1`.\n"
		local  = "# M\n\nRuns with `localhost/radiance-lab:1`.\n"
		config = "models:\n  m:\n    model: /models/m.rad\n    tp: 1\n    place-shadow-slots: 4\n"
		block  = "```yaml\n" + config + "```\n"
		own    = "This image's own settings: place-shadow-slots."
		button = `onclick="radianceUseImage(this)">Use this image</button>`
		result = `class="radiance-card-result"`
	)
	files := map[string][]modelsource.RepoFile{"o/r": {{Path: "m.radiance.yaml"}}}
	forkData := "data-image=\"ghcr.io/x/radiance-lab:1\" data-fork-yaml=\"place-shadow-slots: 4\n\" data-fork-instance-yaml=\"\" data-fork-keys=\"place-shadow-slots\""
	for name, tc := range map[string]struct {
		card, config string
		want, not    []string
	}{
		"settings in the card":   {public + block, "", []string{publicImageText, button, own, forkData, result, `data-yaml=""`, "Use these takes it when the instance uses the image from the card"}, nil},
		"settings in a config":   {public, config, []string{publicImageText, button, own, forkData, "Settings from the repo file m.radiance.yaml"}, nil},
		"no settings":            {public, "", []string{publicImageText, button, result}, []string{"Use these", "own settings", "no serve settings"}},
		"local, with settings":   {local + block, "", []string{localImageText, own, `data-image="localhost/radiance-lab:1"`}, []string{button, "third party"}},
		"local, no settings":     {local, "", []string{localImageText}, []string{button, "Use these"}},
		"no image":               {"# M\n" + block, "", []string{"place-shadow-slots: 4 — not a key in Radiance"}, []string{button, "own settings", "data-image", "data-fork", "Use these takes"}},
		"only the stock image":   {block + "```sh\ndocker run stilldeadcode/radiance:2.14.0\n```\n", "", []string{"TP 1"}, []string{button, "stock one", "data-image"}},
		"no own settings at all": {public + "```yaml\nmodels:\n  m: {model: m.rad, tp: 1}\n```\n", "", []string{publicImageText, `data-fork-keys=""`}, []string{"own settings"}},
	} {
		t.Run(name, func(t *testing.T) {
			pages := map[string]string{"o/r/README.md": tc.card}
			if tc.config != "" {
				pages["o/r/m.radiance.yaml"] = tc.config
			}
			wantTexts(t, getRadianceCard(t, radianceCardServer(t, pages, files), "o--r/m.rad"), tc.want, tc.not)
		})
	}
}

// The image of a model that was converted here is on this machine, so a
// local build can be chosen.
func TestRadianceModelCardImageOfConversion(t *testing.T) {
	s := radianceCardServer(t, nil, nil)
	file := filepath.Join(s.radModelsDir(), "local--m", "README.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("- **Radiance image:** `localhost/radiance-lab:1`\n\n```yaml\nmodels:\n  m: {model: m.rad, tp: 1}\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantTexts(t, getRadianceCard(t, s, "local--m/m.rad"), []string{`data-image="localhost/radiance-lab:1"`, "Use this image"}, []string{"cannot be downloaded"})
}

// Before a download, the image that the card of a repo names.
func TestRadianceModelImage(t *testing.T) {
	s := radianceCardServer(t, map[string]string{
		"o/public/README.md": "`ghcr.io/x/radiance-lab:1`", "o/r/README.md": "`localhost/radiance-lab:1`", "o/none/README.md": "# M\n",
	}, map[string][]modelsource.RepoFile{"o/r": {{Path: "a.rad", Size: 5}}, "o/empty": {{Path: "README.md"}}})
	for repo, tc := range map[string]struct{ json, page string }{
		"o/public": {`{"image":"ghcr.io/x/radiance-lab:1","local":false}`, "The model card runs this model with the image <code style=\"display:inline;overflow-wrap:anywhere;\">ghcr.io/x/radiance-lab:1</code>, not with the stock one. You can choose it in the dialog of an instance."},
		"o/r":      {`{"image":"localhost/radiance-lab:1","local":true}`, localImageText},
		"o/none":   {`{"image":"","local":false}`, ""},
		"o/gated":  {`{"image":"","local":false}`, ""}, // the card cannot be read
	} {
		path := "/api/radiance/models/image?repo=" + url.QueryEscape(repo)
		if w := radianceAPI(s, "GET", path, ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != tc.json {
			t.Errorf("%s: %d %s, want %s", repo, w.Code, w.Body, tc.json)
		}
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		s.buildRouter().ServeHTTP(w, req)
		if page := strings.TrimSpace(w.Body.String()); w.Code != http.StatusOK || !strings.Contains(page, tc.page) || (tc.page == "") != (page == "") {
			t.Errorf("%s: page %d %q, want %q", repo, w.Code, page, tc.page)
		}
	}
	if w := radianceAPI(s, "GET", "/api/radiance/models/image?repo=../r", ""); w.Code != http.StatusBadRequest {
		t.Errorf("a name that is no repo: %d", w.Code)
	}

	// The file list asks for it, but not for a repo without a download.
	for repo, want := range map[string]bool{"o/r": true, "o/empty": false} {
		req := httptest.NewRequest("GET", "/api/radiance/models/repo?repo="+url.QueryEscape(repo), nil)
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		s.handleRadianceRepoFiles(w, req)
		ask := `<div hx-get="/api/radiance/models/image?repo=` + url.QueryEscape(repo) + `" hx-trigger="load" hx-swap="outerHTML"></div>`
		if strings.Contains(w.Body.String(), ask) != want {
			t.Errorf("%s: asks for the image, want %v:\n%s", repo, want, w.Body)
		}
	}
}

// Names with a digest in the dialog, the row and the progress of a save.
func TestRadianceImageNames(t *testing.T) {
	const digest = "sha256:d6271c8935f69d95fac8a3d15a3087d7880fc9c75740492ee23438087c17be4e"
	for image, want := range map[string][3]string{
		"stilldeadcode/radiance:2.4.1":               {"stilldeadcode/radiance", "2.4.1", "about 1 GB"},
		"docker.io/stilldeadcode/radiance@" + digest: {"stilldeadcode/radiance", digest, "about 1 GB"},
		"stilldeadcode/radiance":                     {"stilldeadcode/radiance", "latest", "about 1 GB"},
		"registry.lan:5000/radiance":                 {"registry.lan:5000/radiance", "latest", ""},
		"quay.io/x/radiance@" + digest:               {"quay.io/x/radiance", digest, ""},
	} {
		if repo, tag := radianceSplitImage(image); repo != want[0] || tag != want[1] {
			t.Errorf("%s: %q %q, want %q", image, repo, tag, want)
		}
		if size := (&radianceSaveJob{Image: image}).view("t").ImageSize; size != want[2] {
			t.Errorf("%s: the pull is %q, want %q", image, size, want[2])
		}
	}
	if label, _ := radianceImageInfo("stilldeadcode/radiance@"+digest, nil); label != "sha256:d6271c8935f6" {
		t.Errorf("label %q", label)
	}
}

// A file outside an Owner--repo folder, or a repo with nothing to read and
// a file that is not on disk, shows nothing.
func TestRadianceModelCardNothing(t *testing.T) {
	s := radianceCardServer(t, map[string]string{"o/r/README.md": "# M\n"}, nil)
	for _, file := range []string{"loose.rad", "../x--y/a.rad", "o--r/missing.rad", "other"} {
		if page := getRadianceCard(t, s, file); strings.TrimSpace(page) != "" {
			t.Errorf("%s: %q", file, page)
		}
	}
}

func TestRadianceEstimateTP(t *testing.T) {
	const gib = int64(1) << 30
	cases := []struct {
		size int64
		vram []int
		want int
	}{
		{0, []int{32624}, 0},
		{10 * gib, nil, 0},
		{10 * gib, []int{32624, 32624}, 1},
		{40 * gib, []int{32624, 32624}, 2},
		{40 * gib, []int{32624, 16384}, 4}, // the smallest card counts, and more than the GPUs there are
	}
	for _, c := range cases {
		if got := radianceEstimateTP(c.size, c.vram); got != c.want {
			t.Errorf("size %d GiB, vram %v: %d, want %d", c.size/gib, c.vram, got, c.want)
		}
	}
}

func TestRadianceRepoOf(t *testing.T) {
	for file, want := range map[string]string{
		"Owner--repo/a.rad": "Owner/repo", "Owner--repo/sub/a.rad": "Owner/repo", "a.rad": "",
		"/abs--x/a.rad": "", "../x--y/a.rad": "", "noowner/a.rad": "",
	} {
		if got := radianceRepoOf(file); got != want {
			t.Errorf("%s: %q, want %q", file, got, want)
		}
	}
}
