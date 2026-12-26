package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// starts is how many times the engine started a container of an instance.
func (r *basaltRig) starts(id string) int {
	return r.eng.Called("create " + basalt.ContainerName(id))
}

func (r *basaltRig) instance(t *testing.T, id string) basalt.Instance {
	t.Helper()
	inst, err := r.basalt.Instance(id)
	if err != nil {
		t.Fatal(err)
	}
	return inst
}

// An edit restarts a running instance only when its server needs it.
func TestBasaltEdit(t *testing.T) {
	r := newBasaltRig(t)
	r.run(t, "main", basaltMainJSON)
	if n := r.starts("main"); n != 1 {
		t.Fatalf("%d starts", n)
	}

	// Idle stop, auto-start and an unchanged save need no restart. A
	// request without a key or an image keeps the stored one, and the lock
	// is not a setting.
	noKey := strings.Replace(basaltMainJSON, `"api_key":"remote-key",`, `"locked":true,"idle_stop_min":9,"auto_start":true,`, 1)
	r.call(t, "PUT", "/main", strings.Replace(noKey, `"image":"basalt:1",`, "", 1), http.StatusOK, `"message":"Saved."`)
	inst := r.instance(t, "main")
	if inst.APIKey != "remote-key" || inst.Image != "basalt:1" || inst.Locked || inst.IdleStopMin != 9 || !inst.AutoStart {
		t.Errorf("after the edit: %+v", inst)
	}
	if n := r.starts("main"); n != 1 {
		t.Errorf("%d starts after an edit that needs none", n)
	}

	// Another image: pulled, checked, and the old one kept for a way back.
	image2 := strings.Replace(noKey, `"basalt:1"`, `"basalt:2"`, 1)
	r.call(t, "PUT", "/main", image2, http.StatusOK, "starts again")
	r.wait(t, "main", process.StateRunning)
	if inst := r.instance(t, "main"); inst.Image != "basalt:2" || inst.PrevImage != "basalt:1" {
		t.Errorf("images = %q, before %q", inst.Image, inst.PrevImage)
	}
	if r.eng.Called("pull basalt:2") != 1 || r.starts("main") != 2 || r.eng.Image(basalt.ContainerName("main")) != "basalt:2" {
		t.Errorf("calls = %v", r.eng.Calls)
	}

	// A stopped instance stays stopped.
	r.call(t, "POST", "/main/stop", "", http.StatusOK, "")
	r.call(t, "PUT", "/main", basaltMainJSON, http.StatusOK, `"message":"Saved."`)
	if r.basaltActive("main") || r.starts("main") != 2 {
		t.Error("an edit started a stopped instance")
	}
}

// What Basalt refuses, what cannot be pulled and what is not valid is not
// stored, and a running instance goes on.
func TestBasaltRefusedSave(t *testing.T) {
	r := newBasaltRig(t)
	r.run(t, "main", basaltMainJSON)
	before := r.instance(t, "main")
	same := func(when string) {
		t.Helper()
		after := r.instance(t, "main")
		if !slices.Equal(after.Models, before.Models) || after.Image != before.Image || after.GPU != before.GPU || len(r.basalt.Instances()) != 1 {
			t.Errorf("%s changed the store: %+v", when, r.basalt.Instances())
		}
		if r.basaltStatus("main").State != process.StateRunning || r.starts("main") != 1 {
			t.Errorf("%s touched the running instance", when)
		}
	}
	changed := strings.Replace(basaltMainJSON, `131072`, `65536`, 1)

	r.eng.Mu.Lock()
	r.refuse = "--bogus is not an engine flag"
	r.eng.Mu.Unlock()
	r.call(t, "PUT", "/main", changed, http.StatusBadRequest, "Basalt refused the settings")
	same("a refused edit")
	r.call(t, "PUT", "/main", strings.Replace(changed, `"main"`, `"renamed"`, 1), http.StatusBadRequest, "--bogus is not an engine flag")
	same("a refused rename")
	r.call(t, "POST", "", strings.Replace(basaltOtherJSON, `"gpu":0`, `"gpu":1`, 1), http.StatusBadRequest, "Basalt refused the settings")
	same("a refused add")

	r.eng.Mu.Lock()
	r.refuse = ""
	r.eng.PullErr = errors.New("manifest unknown")
	checks := r.checks
	r.eng.Mu.Unlock()
	r.call(t, "PUT", "/main", strings.Replace(changed, `"basalt:1"`, `"basalt:none"`, 1), http.StatusBadRequest, "manifest unknown")
	same("a failed pull")

	r.call(t, "PUT", "/main", strings.Replace(changed, "q4.basalt", "gone.basalt", 1), http.StatusBadRequest, "gone.basalt is missing")
	r.call(t, "PUT", "/main", strings.Replace(changed, `"id":"main"`, `"id":".."`, 1), http.StatusBadRequest, "")
	r.call(t, "PUT", "/main", strings.Replace(changed, `"gpu":0`, `"gpu":2`, 1), http.StatusBadRequest, "not an NVIDIA Blackwell GPU")
	r.call(t, "PUT", "/main", "{", http.StatusBadRequest, "read the instance")
	r.call(t, "PUT", "/none", changed, http.StatusNotFound, "not found")
	r.call(t, "POST", "", basaltMainJSON, http.StatusConflict, "exists already")
	same("an edit that is not valid")
	if r.checks != checks {
		t.Errorf("Basalt checked %d configs that toolchest refuses itself", r.checks-checks)
	}
}

// A new instance has a random key and the image toolchest is made for
// unless the request names them.
func TestBasaltAddDefaults(t *testing.T) {
	r := newBasaltRig(t)
	r.call(t, "POST", "", `{"id":" two ","gpu":1,"models":[{"name":"other","file":"other.basalt"}]}`, http.StatusCreated, `"id":"two"`)
	inst := r.instance(t, "two")
	if len(inst.APIKey) < 20 || inst.Image != basalt.DefaultImage || inst.Locked || inst.Port != 0 {
		t.Errorf("added %+v", inst)
	}
	if r.eng.Called("pull "+basalt.DefaultImage) != 1 {
		t.Errorf("calls = %v", r.eng.Calls)
	}
}

func TestBasaltRename(t *testing.T) {
	r := newBasaltRig(t)
	r.run(t, "main", strings.Replace(basaltMainJSON, `"gpu":0,`, `"gpu":0,"idle_stop_min":5,`, 1))
	dir := func(id string) string { return basalt.Dir(r.cfg.DataDir, id) }
	if err := os.WriteFile(filepath.Join(dir("main"), "kept"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	renamed := strings.Replace(basaltMainJSON, `"id":"main","gpu":0,`, `"id":"big","gpu":0,"idle_stop_min":5,`, 1)

	// A folder that is there already is never written over.
	if err := os.MkdirAll(dir("big"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.call(t, "PUT", "/main", renamed, http.StatusConflict, "exists already")
	if r.basaltStatus("main").State != process.StateRunning {
		t.Error("a refused rename stopped the instance")
	}
	if err := os.Remove(dir("big")); err != nil {
		t.Fatal(err)
	}

	// Running: stopped, renamed with its folder, and started again.
	r.call(t, "PUT", "/main", renamed, http.StatusOK, "starts again")
	r.wait(t, "big", process.StateRunning)
	if _, err := os.Stat(filepath.Join(dir("big"), "kept")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(dir("main")); !os.IsNotExist(err) {
		t.Errorf("the old folder: %v", err)
	}
	if n := r.eng.Containers(); n != 1 {
		t.Errorf("%d containers after the rename", n)
	}
	if rec := r.chat("qwen4"); rec.Code != http.StatusOK {
		t.Errorf("chat after the rename: %d %s", rec.Code, rec.Body)
	}
	r.call(t, "GET", "/main/logs", "", http.StatusNotFound, "")

	// Stopped by the user: it stays stopped under its new name too, and no
	// request wakes it.
	r.call(t, "POST", "/big/stop", "", http.StatusOK, "")
	r.call(t, "PUT", "/big", strings.Replace(renamed, `"big"`, `"main"`, 1), http.StatusOK, `"message":"Saved."`)
	if r.basaltActive("main") || !r.wholeUse.stoppedByUser("basalt:main") || r.wholeUse.stoppedByUser("basalt:big") {
		t.Error("the user's stop did not go with the new name")
	}
	if rec := r.chat("qwen4"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a request woke the renamed instance: %d %s", rec.Code, rec.Body)
	}
}

// A running instance moves to another GPU only when that one is free, and
// a save says when the instance did not start again.
func TestBasaltMoveToAnotherGPU(t *testing.T) {
	r := newBasaltRig(t)
	r.run(t, "main", basaltMainJSON)
	r.run(t, "two", strings.Replace(basaltOtherJSON, `"gpu":0`, `"gpu":1`, 1))
	moved := strings.Replace(basaltMainJSON, `"gpu":0`, `"gpu":1`, 1)
	r.call(t, "PUT", "/main", moved, http.StatusConflict, "GPU 1 holds two (Basalt)")
	r.call(t, "POST", "/two/stop", "", http.StatusOK, "")
	r.call(t, "PUT", "/main", moved, http.StatusOK, "starts again")
	r.wait(t, "main", process.StateRunning)
	if spec, _ := r.eng.Spec(basalt.ContainerName("main")); !slices.Equal(spec.CDIDevices, []string{"nvidia.com/gpu=1"}) {
		t.Errorf("devices after the move: %v", spec.CDIDevices)
	}

	// The change is stored when the start after it fails, and the answer
	// says that nothing runs now.
	r.eng.OnCall = func(_ context.Context, call string) error {
		if strings.HasPrefix(call, "network ") {
			return errors.New("the engine is busy")
		}
		return nil
	}
	r.call(t, "PUT", "/main", strings.Replace(moved, "131072", "65536", 1), http.StatusOK, "Saved, but the instance did not start again: ")
	if inst := r.instance(t, "main"); inst.Models[0].MaxContext != 65536 {
		t.Errorf("stored %+v", inst.Models)
	}
	if r.basaltActive("main") {
		t.Error("the instance runs after a failed start")
	}
}

// A second look after the pull sees what changed during it.
func TestBasaltSaveLooksAgainAfterThePull(t *testing.T) {
	r := newBasaltRig(t)
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	r.eng.OnCall = func(_ context.Context, call string) error {
		if strings.HasPrefix(call, "pull ") {
			return r.basalt.Delete("main")
		}
		return nil
	}
	r.call(t, "PUT", "/main", strings.Replace(basaltMainJSON, `"basalt:1"`, `"basalt:2"`, 1), http.StatusNotFound, "not found")
	if got := r.basalt.Instances(); len(got) != 0 {
		t.Errorf("a deleted instance is back: %+v", got)
	}
	r.eng.OnCall = nil
	if _, ok := r.eng.Spec("llama-toolchest-check-basalt-main"); ok {
		t.Error("a config check is left")
	}
}

func TestBasaltChangedModels(t *testing.T) {
	a, b := basalt.ModelEntry{Name: "a", File: "a.basalt"}, basalt.ModelEntry{Name: "b", File: "b.basalt"}
	b2 := b
	b2.MaxContext = 8192
	old := basalt.Instance{Image: "i:1", Models: []basalt.ModelEntry{a, b}}
	for _, tc := range []struct {
		name string
		now  basalt.Instance
		want []string
	}{
		{"nothing", old, nil},
		{"another order", basalt.Instance{Image: "i:1", Models: []basalt.ModelEntry{b, a}}, nil},
		{"one changed", basalt.Instance{Image: "i:1", Models: []basalt.ModelEntry{a, b2}}, []string{"b"}},
		{"one removed", basalt.Instance{Image: "i:1", Models: []basalt.ModelEntry{b}}, []string{"a"}},
		{"the image", basalt.Instance{Image: "i:2", Models: old.Models}, []string{"a", "b"}},
		{"a setting for all", basalt.Instance{Image: "i:1", ExtraJSON: "{}", Models: old.Models}, []string{"a", "b"}},
	} {
		if got := basaltChangedModels(old, tc.now); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
