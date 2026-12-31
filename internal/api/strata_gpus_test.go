package api

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// strataOn is the instance main on some GPUs, with one request at a time. A
// change of the context needs a new preparation.
func strataOn(gpus string, context int) string {
	body := strataJSON("main", 9, "qwen", "q/qwen.gguf", "", fmt.Sprintf(`,"context":%d`, context))
	return strings.Replace(body, `"gpus":[9]`, `"gpus":[`+gpus+`]`, 1)
}

// runConfig is the run config of an instance.
func (r *strataRig) runConfig(id string) string {
	r.t.Helper()
	text, err := os.ReadFile(filepath.Join(strata.Folders.Dir(r.cfg.DataDir, id), "install", "strata-model.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(text)), "")
}

// on wants the instance main to have all of the GPUs and no other one.
func (r *strataRig) on(gpus ...int) {
	r.t.Helper()
	var devices []string
	for gpu := range 2 {
		var want []string
		if slices.Contains(gpus, gpu) {
			want = []string{"main (Strata)"}
			devices = append(devices, fmt.Sprintf("nvidia.com/gpu=%d", gpu))
		}
		if got := r.gpuOccupants(gpu, "", "", "", false); !slices.Equal(got, want) {
			r.t.Errorf("GPU %d is held by %q, want %q", gpu, got, want)
		}
	}
	spec, _ := r.eng.Spec(strata.ContainerName("main"))
	if !slices.Equal(spec.CDIDevices, devices) {
		r.t.Errorf("the container has the devices %q, want %q", spec.CDIDevices, devices)
	}
}

func TestStrataOnTwoGPUs(t *testing.T) {
	r := newStrataRig(t)
	for body, want := range map[string]string{
		strataOn("", 65536):    "choose a GPU",
		strataOn("0,0", 65536): "GPU 0 is in the list twice",
		strataOn("0,7", 65536): "GPU 7 does not exist on this host",
		strataOn("0,3", 65536): "GPU 3: Strata does not support this GPU",
		strataOn("0,2", 65536): "One instance cannot use GPU 0 and GPU 2. GPU 0 needs an image for NVIDIA GPUs, and GPU 2 one for the Radeon RX 9000 series.",
		// An own image says nothing of its GPUs.
		strings.Replace(strataOn("2,1", 65536), `"gpus"`, `"image":"localhost/strata:mine","gpus"`, 1): "One instance cannot use GPU 2 and GPU 1.",
		strings.Replace(strataOn("0,1", 65536), `"context"`, `"parallel":2,"context"`, 1):              "answers one request at a time",
	} {
		r.call("POST", "/instances", body, http.StatusBadRequest, want)
	}
	if setups, _ := r.counts(); setups != 0 || len(r.strata.Instances()) != 0 {
		t.Errorf("%d setups, stored %+v", setups, r.strata.Instances())
	}

	r.add(strataOn("1,0", 65536))
	if got := r.instance("main").GPUs; !slices.Equal(got, []int{1, 0}) {
		t.Errorf("GPUs %v", got)
	}
	if got := r.runConfig("main"); !strings.Contains(got, `"gpu":[1,0],"gpu_order":"as_given"`) {
		t.Errorf("run config %s", got)
	}
	// One of its GPUs is not free. The other one stays free.
	r.add(strataJSON("two", 1, "glimmer", "g/glimmer.gguf", "", ""))
	r.start("two")
	r.call("POST", "/instances/main/start", "", http.StatusConflict, "GPU 1 holds two (Strata). A Strata instance uses each of its GPUs whole")
	if got := r.gpuOccupants(0, "", "", "", false); len(got) != 0 || r.starts("main") != 0 {
		t.Errorf("GPU 0 is held by %q after a refused start", got)
	}
	r.call("POST", "/instances/two/stop", "", http.StatusOK, "")

	r.start("main")
	r.on(0, 1)
	if allocs := r.gpuMapAllocations(0, nil); len(allocs) != 1 || len(allocs[0].GPULoadGB) != 2 {
		t.Errorf("GPU map %+v", allocs)
	}
	r.pageText("/instances", ">0, 1", "The Main card is GPU 0.", "19.6 GiB VRAM", "What its GPUs have in use now, all together.")
	r.call("POST", "/instances/two/start", "", http.StatusConflict, "GPU 1 holds main (Strata)")

	// To one GPU and back, while it runs.
	const again = "The instance starts again with the change."
	r.call("PUT", "/instances/main", strataOn("0", 65536), http.StatusOK, again)
	r.wait("main", process.StateRunning)
	r.on(0)
	if got := r.runConfig("main"); !strings.Contains(got, `"gpu":0,`) && !strings.Contains(got, `"gpu":0}`) || strings.Contains(got, "gpu_order") {
		t.Errorf("run config for one GPU: %s", got)
	}
	r.start("two")
	r.call("PUT", "/instances/main", strataOn("0,1", 65536), http.StatusConflict, "GPU 1 holds two (Strata)")
	if got := r.gpuOccupants(1, "", "", "", false); !slices.Equal(got, []string{"two (Strata)"}) || !r.strataEngine.active("main") || len(r.instance("main").GPUs) != 1 {
		t.Errorf("after a refused change, GPU 1 is held by %q and main is %+v", got, r.instance("main"))
	}
	r.call("POST", "/instances/two/stop", "", http.StatusOK, "")
	r.call("PUT", "/instances/main", strataOn("0,1", 65536), http.StatusOK, again)
	r.wait("main", process.StateRunning)
	r.on(0, 1)
	// Another Main card is another run config.
	r.call("PUT", "/instances/main", strataOn("1,0", 65536), http.StatusOK, again)
	r.wait("main", process.StateRunning)
	if got := r.runConfig("main"); !strings.Contains(got, `"gpu":[1,0]`) {
		t.Errorf("run config after another Main card: %s", got)
	}
	r.call("POST", "/instances/main/stop", "", http.StatusOK, "")
	if got := slices.Concat(r.gpuOccupants(0, "", "", "", false), r.gpuOccupants(1, "", "", "", false)); len(got) != 0 {
		t.Errorf("held after the stop: %q", got)
	}
}

// Strata itself decides whether it can split a model.
func TestStrataRefusesSeveralGPUs(t *testing.T) {
	r := newStrataRig(t)
	r.eng.Mu.Lock()
	r.oneGPU = true
	r.eng.Mu.Unlock()
	const refused = "Strata runs this model on one GPU only. Choose one GPU."
	r.call("POST", "/instances", strataOn("0,1", 65536), http.StatusBadRequest, refused)
	if got := r.prepared(); len(r.strata.Instances()) != 0 || len(got) != 0 {
		t.Errorf("a refused instance left %+v and %v", r.strata.Instances(), got)
	}
	r.add(strataOn("0", 65536))
	r.start("main")
	r.call("PUT", "/instances/main", strataOn("0,1", 65536), http.StatusBadRequest, refused)
	r.on(0)
	if r.starts("main") != 1 {
		t.Errorf("%d starts of an instance that did not change", r.starts("main"))
	}
}

func TestStrataFormSeveralGPUs(t *testing.T) {
	r := newStrataRig(t)
	r.library("q/qwen.gguf")
	mainCards := func(body string) string {
		_, rest, _ := strings.Cut(body, `<select name="main_gpu"`)
		list, _, _ := strings.Cut(rest, "</select>")
		_, list, _ = strings.Cut(list, "<option")
		return strings.TrimSpace(list)
	}
	// One GPU: the dialog has the choices of the Main card, but hides them.
	// The proposal comes first.
	body := r.pageText("/instances/form", `<div id="strata-several" hidden>`, `name="gpu" value="0" checked>`, `name="gpu" value="1">`)
	if got := mainCards(body); got != `value="2" hidden disabled>2</option><option value="1" hidden disabled>1</option><option value="0">0</option>` {
		t.Errorf("choices of the Main card: %s", got)
	}
	r.without(t, body, "readonly", "data-chosen")

	form := r.addForm("main", qwenKey, "qwen")
	delete(form, "gpu")
	r.page("POST", "/instances", form, http.StatusOK, "Choose a GPU")
	form["gpu"] = []string{"0", "2"}
	r.page("POST", "/instances", form, http.StatusOK, "One instance cannot use GPU 0 and GPU 2.")
	form["gpu"], form["parallel"] = []string{"0", "1"}, []string{"3"}
	r.page("POST", "/instances", form, http.StatusOK, "A model on several GPUs answers one request at a time")
	form.Set("parallel", "1")
	form.Set("main_gpu", "0")
	r.save("POST", "", form, "Saved.")
	if got := r.instance("main").GPUs; !slices.Equal(got, []int{1, 0}) {
		t.Errorf("0 is the Main card: %v", got)
	}

	// The dialog shows what is stored, and saves the same.
	body = r.pageText("/instances/form?id=main", `<div id="strata-several">`, `name="gpu" value="0" checked>`, `name="gpu" value="1" checked>`,
		`<select name="main_gpu" data-chosen="true"`, `<option value="0" selected>`, `placeholder="1" readonly>`)
	setups, _ := r.counts()
	r.save("PUT", "/main", submitted(t, body), "Saved.")
	if now, _ := r.counts(); now != setups || !slices.Equal(r.instance("main").GPUs, []int{1, 0}) {
		t.Errorf("a save without a change: %d setups, GPUs %v", now-setups, r.instance("main").GPUs)
	}
	// Without a Main card, or with one that is not chosen, it is the proposal.
	for _, main := range []string{"", "2"} {
		form = submitted(t, body)
		form.Set("main_gpu", main)
		r.save("PUT", "/main", form, "Saved.")
		if got := r.instance("main").GPUs; !slices.Equal(got, []int{0, 1}) {
			t.Errorf("Main card %q: %v", main, got)
		}
	}
	// One GPU has no Main card.
	form["gpu"] = []string{"0"}
	form.Set("main_gpu", "1")
	r.save("PUT", "/main", form, "Saved.")
	if got := r.instance("main").GPUs; !slices.Equal(got, []int{0}) {
		t.Errorf("one GPU: %v", got)
	}

	// The versions for the chosen GPUs. Without a GPU, they stay.
	r.pageText("/instances/form/image?gpu=0&gpu=1&image="+url.QueryEscape(strataNewImage), `<option value="`+strataNewImage+`" selected>`)
	r.pageText("/instances/form/image?image="+url.QueryEscape(strataAMDImage), `<option value="`+strataAMDImage+`" selected>`)

	// A GPU that is gone stays in the dialog of its instance.
	r.call("PUT", "/instances/main", strataOn("0,1", 32768), http.StatusOK, "Saved.")
	gpus := r.testGPUReadings()
	r.testGPUReadings = func() []monitor.GPUInfo { return gpus[:1] }
	body = r.pageText("/instances/form?id=main", "1 (not found)")
	if got := mainCards(body); got != `value="0">0</option><option value="1" selected>1</option>` {
		t.Errorf("choices without GPU 1: %s", got)
	}
	r.page("PUT", "/instances/main", submitted(t, body), http.StatusOK, "GPU 1 does not exist on this host")
}
