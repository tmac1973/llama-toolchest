package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/strata"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// starts is how many containers the instance has had.
func (r *strataRig) starts(id string) int { return r.eng.Called("create " + strata.ContainerName(id)) }

// holdSetup makes the next setup of an instance wait. The first channel is
// closed when it waits, and closing the second one lets it go on.
func (r *strataRig) holdSetup(id string) (waits <-chan struct{}, release chan<- struct{}) {
	w, g := make(chan struct{}), make(chan struct{})
	first := true
	r.eng.Mu.Lock()
	defer r.eng.Mu.Unlock()
	r.onSetup = func(which string) {
		if which == id && first {
			first = false
			close(w)
			<-g
		}
	}
	return w, g
}

// await waits for a channel to close, and not for ever.
func await(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing happened in 10 seconds")
	}
}

// inBackground sends a request and gives its answer later.
func (r *strataRig) inBackground(method, path, body string) <-chan *httptest.ResponseRecorder {
	out := make(chan *httptest.ResponseRecorder, 1)
	go func() { out <- radianceAPI(r.Server, method, "/api/strata"+path, body) }()
	return out
}

func (r *strataRig) wantAnswer(answer <-chan *httptest.ResponseRecorder, code int, text string) {
	r.t.Helper()
	if rec := <-answer; rec.Code != code || !strings.Contains(rec.Body.String(), text) {
		r.t.Errorf("answer %d %s; want %d with %q", rec.Code, rec.Body, code, text)
	}
}

// What only toolchest reads is stored at once: no scan, no setup and no
// restart. A new name of the instance or another key restarts it, and the rest
// goes through all of the save.
func TestStrataEdit(t *testing.T) {
	r := newStrataRig(t)
	r.add(strataMain)
	r.start("main")
	before := r.instance("main")
	setups, _ := r.counts()
	const smallPages = "NUMPY_MADVISE_HUGEPAGE=0"
	if slices.Contains(r.setupEnv, smallPages) {
		t.Error("no instance ran, and the setup ran without huge pages")
	}

	edit := strings.Replace(strings.Replace(strataMain, `"name":"qwen"`, `"name":"chat"`, 1), `"gpus"`, `"idle_stop_min":7,"auto_start":true,"gpus"`, 1)
	r.call("PUT", "/instances/main", edit, http.StatusOK, `"message":"Saved."`)
	if rec := r.chat("chat"); rec.Code != http.StatusOK {
		t.Errorf("the new name does not work: %d %s", rec.Code, rec.Body)
	}
	if _, ok := r.routeTarget("qwen"); ok {
		t.Error("the old name still works")
	}
	r.call("POST", "/instances/main/lock", "", http.StatusOK, `"locked":true`)
	if now, _ := r.counts(); r.starts("main") != 1 || now != setups {
		t.Errorf("%d starts, %d setups after changes for toolchest only", r.starts("main"), now)
	}
	// A client sends back what it got, without the key.
	got := r.instance("main")
	if got.IdleStopMin != 7 || !got.AutoStart || !got.Locked || got.APIKey != "remote-key" || got.Model.Prepared != before.Model.Prepared {
		t.Errorf("stored %+v", got)
	}

	r.call("PUT", "/instances/main", strings.Replace(edit, `"id":"main"`, `"id":"big"`, 1), http.StatusOK, "The instance starts again with the change.")
	r.wait("big", process.StateRunning)
	if now, _ := r.counts(); now != setups {
		t.Errorf("a new name of the instance ran %d setups", now-setups)
	}
	if _, err := os.Stat(strata.Folders.Dir(r.cfg.DataDir, "main")); !os.IsNotExist(err) {
		t.Errorf("the folder of the old name: %v", err)
	}

	// A new name and another context together.
	change := strings.Replace(strings.Replace(edit, `"id":"main"`, `"id":"small"`, 1), "65536", "8192", 1)
	r.call("PUT", "/instances/big", change, http.StatusOK, "The instance starts again with the change.")
	r.wait("small", process.StateRunning)
	small := r.instance("small")
	if now, _ := r.counts(); now != setups+1 || small.Model.Context != 8192 || !small.Locked || small.Model.Prepared != before.Model.Prepared {
		t.Errorf("%d setups, stored %+v", now-setups, small)
	}
	if !slices.Contains(r.setupEnv, smallPages) {
		t.Error("the setup next to a running instance used huge pages")
	}
	entries, _ := os.ReadDir(filepath.Join(r.cfg.DataDir, "strata"))
	var names []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != "+scan" {
			names = append(names, e.Name())
		}
	}
	if !slices.Equal(names, []string{"small"}) {
		t.Errorf("folders %v", names)
	}
	if got := r.prepared(); !slices.Equal(got, []string{small.Model.Prepared}) {
		t.Errorf("prepared folders %v", got)
	}
}

// An instance that the user stopped stays stopped under a new name, also when
// the save makes new files. One that has to start again gets missing files
// back.
func TestStrataEditOfAStoppedInstance(t *testing.T) {
	r := newStrataRig(t)
	idle := strings.Replace(strataMain, `"gpus"`, `"idle_stop_min":5,"gpus"`, 1)
	r.add(idle)
	r.start("main")
	r.call("POST", "/instances/main/stop", "", http.StatusOK, "")
	change := strings.Replace(strings.Replace(idle, `"id":"main"`, `"id":"small"`, 1), "65536", "8192", 1)
	r.call("PUT", "/instances/main", change, http.StatusOK, `"message":"Saved."`)
	if rec := r.chat("qwen"); rec.Code != http.StatusServiceUnavailable || r.strataEngine.active("small") {
		t.Errorf("a request wakes an instance that the user stopped: %d %s", rec.Code, rec.Body)
	}

	r.start("small")
	prepared, err := strata.PreparedDir(r.cfg.ModelsPath(), r.instance("small").Model.Prepared)
	if err == nil {
		err = os.RemoveAll(prepared)
	}
	if err != nil {
		t.Fatal(err)
	}
	r.call("PUT", "/instances/small", strings.Replace(change, `"name":"qwen"`, `"name":"chat"`, 1), http.StatusOK, `"message":"Saved."`)
	if _, err := os.Stat(prepared); !os.IsNotExist(err) || r.starts("small") != 1 {
		t.Errorf("a new name for clients did more: %v, %d starts", err, r.starts("small"))
	}
	r.call("PUT", "/instances/small", strings.Replace(change, `"id":"small"`, `"id":"other"`, 1), http.StatusOK, "The instance starts again with the change.")
	r.wait("other", process.StateRunning)
	if _, err := os.Stat(prepared); err != nil {
		t.Error(err)
	}
}

// A refused save changes nothing, and a running instance goes on.
func TestStrataRefusedSave(t *testing.T) {
	r := newStrataRig(t)
	r.add(strataMain)
	r.start("main")
	before := r.instance("main")
	with := func(file string) string { return strings.Replace(strataMain, "q/qwen.gguf", file, 1) }
	for _, c := range []struct {
		body string
		code int
		text string
	}{
		{with("u/unknown.gguf"), http.StatusBadRequest, "Strata does not support the architecture mystery."},
		{with("t/no-table.gguf"), http.StatusBadRequest, "Strata needs files for Qwen3.6 UD-Q4 that are not there: table.gguf (3.0 GiB)"},
		{with("p/nemo.strata"), http.StatusBadRequest, "Strata needs files for NemoChonk Compact that are not there: tekken.json, tokenizer.json"},
		{with("q/gone.gguf"), http.StatusBadRequest, "q/gone.gguf is missing"},
		{with("../x.gguf"), http.StatusBadRequest, "is not a path inside the models folder"},
		{strings.Replace(strataMain, `"parallel":2`, `"parallel":99`, 1), http.StatusBadRequest, "requests at once must be 1 to 16"},
		{strings.Replace(strataMain, `"gpus"`, `"setup_args":"--data-dir /x","gpus"`, 1), http.StatusBadRequest, "llama-toolchest sets it"},
	} {
		r.call("PUT", "/instances/main", c.body, c.code, c.text)
	}
	r.eng.Mu.Lock()
	r.setupFails = "--kv must be one of int8, k8v4"
	r.eng.Mu.Unlock()
	r.call("PUT", "/instances/main", strings.Replace(strataMain, `"parallel":2`, `"kv":"int9"`, 1), http.StatusBadRequest, "--kv must be one of int8, k8v4")
	r.eng.Mu.Lock()
	r.setupFails, r.preparedBytes = "", 1<<60
	r.eng.Mu.Unlock()
	r.call("PUT", "/instances/main", with("g/glimmer.gguf"), http.StatusBadRequest, "Not enough disk space: the preparation of the model needs 1073741824.0 GiB and ")

	// The store does not save.
	r.eng.Mu.Lock()
	r.preparedBytes = 100
	r.eng.Mu.Unlock()
	config := filepath.Dir(strata.StorePath(r.cfg.DataDir))
	r.writeModel("g/glimmer.gguf", 1002) // not the answer for the file before
	if err := os.Chmod(config, 0o500); err != nil {
		t.Fatal(err)
	}
	rec := radianceAPI(r.Server, "PUT", "/api/strata/instances/main", with("g/glimmer.gguf"))
	if err := os.Chmod(config, 0o755); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 && rec.Code == http.StatusOK {
		t.Errorf("a save without a store: %d %s", rec.Code, rec.Body)
	}
	if os.Getuid() != 0 {
		r.wait("main", process.StateRunning)
		if err := strata.CheckFiles(before, r.cfg.DataDir, r.cfg.ModelsPath()); err != nil {
			t.Errorf("the instance's files after the failed save: %v", err)
		}
		if got := r.instance("main"); got.Model.Files[0].Path != "q/qwen.gguf" {
			t.Errorf("stored %+v", got)
		}
		if got := r.prepared(); !slices.Equal(got, []string{before.Model.Prepared}) {
			t.Errorf("prepared folders %v", got)
		}
	}
	// A missing file that Strata can do without is no reason to refuse.
	r.add(strataJSON("two", 1, "two", "o/no-draft.gguf", "", ""))
}

// Files come with their role and their size from the disk and from Strata,
// whatever the request says.
func TestStrataFillsInTheModel(t *testing.T) {
	r := newStrataRig(t)
	body := `{"id":"main","gpus":[0],"model":{"name":"qwen","prepared":"../../x","files":[{"path":"q/qwen.gguf","size":5},{"path":"q/mmproj-F16.gguf"}]}}`
	r.add(body)
	inst := r.instance("main")
	want := []strata.File{{Path: "q/qwen.gguf", Size: 1000, Role: strata.RoleModel}, {Path: "q/mmproj-F16.gguf", Size: 1000, Role: strata.RoleImage}}
	if !slices.Equal(inst.Model.Files, want) || inst.Model.Vision != strata.VisionGPU || inst.APIKey == "" {
		t.Errorf("stored %+v", inst)
	}
	if got := r.prepared(); !slices.Equal(got, []string{inst.Model.Prepared}) {
		t.Errorf("prepared folders %v, and the instance has %q", got, inst.Model.Prepared)
	}
	// The same request again says less than the store has, and changes nothing.
	r.start("main")
	r.call("PUT", "/instances/main", body, http.StatusOK, `"message":"Saved."`)
	if setups, _ := r.counts(); setups != 1 || r.starts("main") != 1 {
		t.Errorf("%d setups and %d starts", setups, r.starts("main"))
	}
}

// Instances of the same model share its prepared files, which go with the last
// one. Two that are added together make them once.
func TestStrataSharedPreparedFiles(t *testing.T) {
	r := newStrataRig(t)
	other := filepath.Join(strata.ModelsDir(r.cfg.ModelsPath()), strata.PreparedDirName, "other-model-0123456789ab")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	waits, release := r.holdSetup("main")
	first := r.inBackground("POST", "/instances", strataMain)
	await(t, waits)
	second := r.inBackground("POST", "/instances", strataJSON("two", 1, "two", "q/qwen.gguf", "", ""))
	// The second one waits for the files of the first.
	testutil.Eventually(t, func() bool { return r.savesOf("two") }, "the second save")
	r.call("POST", "/instances", strataMain, http.StatusConflict, "Another change of the Strata instance main is still in progress.")
	close(release)
	r.wantAnswer(first, http.StatusCreated, "Saved.")
	r.wantAnswer(second, http.StatusCreated, "Saved.")
	shared := r.instance("main").Model.Prepared
	if got := r.instance("two").Model.Prepared; got != shared || len(r.prepared()) != 2 {
		t.Errorf("main has %s and two has %s, of %v", shared, got, r.prepared())
	}

	r.call("DELETE", "/instances/main", "", http.StatusOK, `{"freed_bytes":0}`)
	if !slices.Contains(r.prepared(), shared) {
		t.Fatal("the delete of one instance removed the files of the other")
	}
	// A save that moves the last one to another model leaves the old files.
	r.call("PUT", "/instances/two", strataJSON("two", 1, "two", "g/glimmer.gguf", "", ""), http.StatusOK, "")
	now := r.instance("two").Model.Prepared
	if got := r.prepared(); now == shared || slices.Contains(got, shared) || !slices.Contains(got, now) {
		t.Errorf("prepared folders %v, and the instance has %s", got, now)
	}
	r.call("DELETE", "/instances/two", "", http.StatusOK, `{"freed_bytes":500}`)
	if got := r.prepared(); !slices.Equal(got, []string{"other-model-0123456789ab"}) {
		t.Errorf("prepared folders %v; the one that no instance names must stay", got)
	}
}

// savesOf reports whether the instance has a save in progress.
func (r *strataRig) savesOf(id string) bool {
	r.strataFiles.mu.Lock()
	defer r.strataFiles.mu.Unlock()
	return r.strataFiles.saving[id]
}

// An update to an image that needs other prepared files makes them in a new
// folder, while another instance runs with the old ones.
func TestStrataUpdateWithOtherFiles(t *testing.T) {
	r := newStrataRig(t)
	r.eng.Mu.Lock()
	r.needs[strataNewImage] = "packs/tokenizer.json"
	r.eng.Mu.Unlock()
	r.testStrata.tags = strataTags
	r.add(strataMain)
	r.add(strataJSON("two", 1, "two", "q/qwen.gguf", "", ""))
	r.start("main")
	r.start("two")
	old := r.instance("main").Model.Prepared
	r.call("POST", "/instances/main/update", "", http.StatusOK, "The instance starts again with the change.")
	r.wait("main", process.StateRunning)
	inst := r.instance("main")
	if inst.Image != strataNewImage || inst.PrevImage != strataImage || inst.Model.Prepared != old+"+2" {
		t.Errorf("after the update %+v", inst)
	}
	if r.starts("two") != 1 || r.strataEngine.status("two").State != process.StateRunning {
		t.Errorf("two has %d starts and is %+v", r.starts("two"), r.strataEngine.status("two"))
	}
	if got := r.prepared(); !slices.Equal(got, []string{old, old + "+2"}) {
		t.Errorf("prepared folders %v", got)
	}
	r.call("POST", "/instances/main/update", "", http.StatusConflict, "has the newest image already")

	// Nobody uses the old folder after two moves too. Files for the new image
	// are good enough for the old one, so a roll back keeps them.
	r.call("POST", "/instances/two/update", "", http.StatusOK, "")
	if got := r.prepared(); !slices.Equal(got, []string{old + "+2"}) {
		t.Errorf("prepared folders %v", got)
	}
	r.call("POST", "/instances/main/rollback", "", http.StatusOK, "")
	if got := r.instance("main"); got.Image != strataImage || got.Model.Prepared != old+"+2" {
		t.Errorf("after the roll back %+v", got)
	}
}

// A delete does not wait for the save of another instance, and keeps the
// files that the save uses. When the save then fails, they go.
func TestStrataDeleteDuringASave(t *testing.T) {
	r := newStrataRig(t)
	r.add(strataMain)
	shared := r.instance("main").Model.Prepared
	two := strataJSON("two", 1, "two", "q/qwen.gguf", "", "")
	waits, release := r.holdSetup("two")
	save := r.inBackground("POST", "/instances", two)
	await(t, waits)
	r.call("DELETE", "/instances/main", "", http.StatusOK, `{"freed_bytes":0}`)
	close(release)
	r.wantAnswer(save, http.StatusCreated, "Saved.")
	if got := r.prepared(); !slices.Equal(got, []string{shared}) || r.instance("two").Model.Prepared != shared {
		t.Errorf("prepared folders %v", got)
	}

	// The instance itself goes while its save runs.
	waits, release = r.holdSetup("two")
	save = r.inBackground("PUT", "/instances/two", strings.Replace(two, `"files"`, `"context":4096,"files"`, 1))
	await(t, waits)
	r.call("DELETE", "/instances/two", "", http.StatusOK, `{"freed_bytes":0}`)
	close(release)
	r.wantAnswer(save, http.StatusNotFound, "")
	if got := r.prepared(); len(got) != 0 {
		t.Errorf("prepared folders that nothing uses: %v", got)
	}
	if entries, _ := filepath.Glob(filepath.Join(r.cfg.DataDir, "strata", "two*")); len(entries) != 0 {
		t.Errorf("left of the instance: %v", entries)
	}
}

// Others start and stop while a save prepares a model, and the instance itself
// runs until the end. What changed since is not lost, and the name that a
// second instance took is refused.
func TestStrataSaveIsInTheBackground(t *testing.T) {
	r := newStrataRig(t)
	r.add(strataMain)
	r.start("main")
	r.add(strataJSON("two", 1, "two", "g/glimmer.gguf", "", ""))
	waits, release := r.holdSetup("main")
	save := r.inBackground("PUT", "/instances/main", strings.Replace(strataMain, "65536", "4096", 1))
	await(t, waits)
	r.start("two")
	r.call("POST", "/instances/main/lock", "", http.StatusOK, "")
	if rec := r.chat("qwen"); rec.Code != http.StatusOK || r.starts("main") != 1 {
		t.Errorf("during the save: %d %s", rec.Code, rec.Body)
	}
	close(release)
	r.wantAnswer(save, http.StatusOK, "The instance starts again with the change.")
	r.wait("main", process.StateRunning)
	if got := r.instance("main"); !got.Locked || got.Model.Context != 4096 {
		t.Errorf("stored %+v", got)
	}

	waits, release = r.holdSetup("three")
	save = r.inBackground("POST", "/instances", strataJSON("three", 1, "taken", "o/no-draft.gguf", "", ""))
	await(t, waits)
	r.call("PUT", "/instances/two", strataJSON("two", 1, "taken", "g/glimmer.gguf", "", ""), http.StatusOK, "")
	close(release)
	r.wantAnswer(save, http.StatusConflict, "a model of the Strata instance two")
	if got := r.prepared(); len(got) != 2 {
		t.Errorf("prepared folders %v; those of the refused save must go", got)
	}
}

// The save goes on without its client, and its container has no network.
func TestStrataSaveOutlivesItsClient(t *testing.T) {
	r := newStrataRig(t)
	r.eng.Mu.Lock()
	delete(r.eng.Images, strataImage)
	r.eng.Mu.Unlock()
	waits, release := r.holdSetup("main")
	ctx, leave := context.WithCancel(t.Context())
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		req := httptest.NewRequestWithContext(ctx, "POST", "/api/strata/instances", strings.NewReader(strataMain))
		r.buildRouter().ServeHTTP(httptest.NewRecorder(), req)
	}()
	await(t, waits)
	leave()
	close(release)
	await(t, answered)
	if inst := r.instance("main"); inst.Model.Prepared == "" || r.eng.Called("pull "+strataImage) != 1 {
		t.Errorf("stored %+v after %v", inst, r.eng.Calls)
	}
}

// The lines of the setup and its phase are the progress of a save.
func TestStrataSaveProgress(t *testing.T) {
	r := newStrataRig(t)
	job := &managedSave[strata.Instance]{Asked: strata.Instance{ID: "main", GPUs: []int{0}, Model: strata.Model{Name: "qwen", Files: []strata.File{{Path: "q/qwen.gguf"}}}}}
	phase := ""
	r.eng.Mu.Lock()
	r.onSetup = func(string) { job.update(func() { phase = job.Phase }) }
	r.eng.Mu.Unlock()
	r.strataEngine.runSave(job, strata.Instance{})
	if job.Err != nil || phase != managedSavePrepare || job.Phase != managedSaveDone || job.Line != "All set." {
		t.Errorf("phase %q in the setup, then %q with the line %q, %v", phase, job.Phase, job.Line, job.Err)
	}
	r.eng.OnCall = func(_ context.Context, call string) error {
		if strings.HasPrefix(call, "create ") {
			return errors.New("the engine is gone")
		}
		return nil
	}
	r.call("PUT", "/instances/main", strings.Replace(strataMain, "65536", "1", 1), http.StatusBadRequest, "the engine is gone")
	r.eng.OnCall = nil
}
