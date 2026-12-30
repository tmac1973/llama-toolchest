package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/strata"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// strataOldImage is a version before the tested one.
var strataOldImage = strata.Image("0.2.43", strata.FlavorCUDA)

// withImage is an instance of strataJSON with an image.
func withImage(body, image string) string {
	return strings.Replace(body, `"gpus"`, `"image":"`+image+`","gpus"`, 1)
}

// have puts images on the machine.
func (r *strataRig) have(images ...string) {
	r.eng.Mu.Lock()
	defer r.eng.Mu.Unlock()
	for _, image := range images {
		r.eng.Images[image] = true
	}
}

// images are the images that are there, sorted.
func (r *strataRig) images() (out []string) {
	r.eng.Mu.Lock()
	defer r.eng.Mu.Unlock()
	for image, there := range r.eng.Images {
		if there {
			out = append(out, image)
		}
	}
	slices.Sort(out)
	return out
}

func (r *strataRig) wantImages(when, image, before string) {
	r.t.Helper()
	if inst := r.instance("main"); inst.Image != image || inst.PrevImage != before {
		r.t.Errorf("%s: image %q, before %q; want %q, before %q", when, inst.Image, inst.PrevImage, image, before)
	}
}

// rowOffers waits until the row has a text: the page does not wait for the
// list of the published versions.
func (r *strataRig) rowOffers(text string) string {
	r.t.Helper()
	testutil.Eventually(r.t, func() bool { return strings.Contains(r.pageText("/instances"), text) }, "the row never had %q", text)
	return r.pageText("/instances")
}

// The newest version, the tested one and the way back, with an instance that
// runs.
func TestStrataUpdateAndRollBack(t *testing.T) {
	r := newStrataRig(t)
	r.have(strataOldImage)
	r.add(withImage(strataMain, strataOldImage))
	r.call("POST", "/instances/main/rollback", "", http.StatusConflict, "no image to go back to")
	r.start("main")
	body := r.rowOffers(">Update to 0.3.0<")
	for _, text := range []string{
		"Update main to Strata 0.3.0? llama-toolchest was tested with 0.2.44, not with this version. Roll back, in the menu, returns to 0.2.43. Strata prepares the model first. Then the instance restarts",
		">Change to the tested version<", "Change main to Strata 0.2.44? Strata prepares the model first.",
	} {
		if !strings.Contains(body, text) {
			t.Errorf("the row does not have %q:\n%s", text, body)
		}
	}
	r.without(t, body, ">Roll back<")

	steps := []struct{ action, image, before string }{
		{"tested", strataImage, strataOldImage}, {"update", strataNewImage, strataImage},
		{"rollback", strataImage, strataNewImage}, {"rollback", strataNewImage, strataImage},
	}
	for i, step := range steps {
		r.call("POST", "/instances/main/"+step.action, "", http.StatusOK, "The instance starts again with the change.")
		r.wait("main", process.StateRunning)
		r.wantImages(step.action, step.image, step.before)
		if got := r.eng.Image(strata.ContainerName("main")); got != step.image || r.starts("main") != i+2 {
			t.Errorf("%s: the container has %s after %d starts", step.action, got, r.starts("main"))
		}
	}
	body = r.pageText("/instances", ">Roll back<", "Go back to 0.2.44? Strata prepares the model first.")
	r.without(t, body, "Update to", "Change to the tested version")
	r.call("POST", "/instances/main/update", "", http.StatusConflict, "newest image already")

	r.call("POST", "/instances/main/tested", "", http.StatusOK, "")
	r.call("POST", "/instances/main/tested", "", http.StatusConflict, "has the tested version already")
	r.call("POST", "/instances/none/tested", "", http.StatusNotFound, "not found")
}

// A stopped instance stays stopped. The page asks before an update only when
// the version is not the tested one.
func TestStrataUpdateWhileStopped(t *testing.T) {
	r := newStrataRig(t)
	r.have(strataOldImage)
	r.testStrata.tags = func(context.Context, string) ([]string, error) {
		return []string{"0.2.43-cuda13", strata.TestedVersion + "-cuda13"}, nil
	}
	r.add(withImage(strataMain, strataOldImage))
	r.without(t, r.rowOffers(">Update to 0.2.44<"), "Update main to", "Change to the tested version")
	r.save("POST", "/main/update", nil, "Saved.")
	r.wantImages("update", strataImage, strataOldImage)
	r.without(t, r.pageText("/instances", ">Roll back<"), `hx-confirm="Go back to`)
	r.save("POST", "/main/rollback", nil, "Saved.")
	r.wantImages("roll back", strataOldImage, strataImage)
	r.save("POST", "/main/tested", nil, "Saved.")
	r.wantImages("tested", strataImage, strataOldImage)
	if r.strataEngine.active("main") || r.starts("main") != 0 {
		t.Error("a change of the image started a stopped instance")
	}
	// toolchest does not know what is newer than another image.
	r.have("localhost/strata:mine")
	r.call("PUT", "/instances/main", withImage(strataMain, "localhost/strata:mine"), http.StatusOK, "Saved.")
	for _, action := range []string{"update", "tested"} {
		r.call("POST", "/instances/main/"+action, "", http.StatusConflict, "which toolchest cannot update")
	}
	r.without(t, r.pageText("/instances", "Go back to the version before the last change: 0.2.44.", ">localhost/strata:mine<"), "Update to", "Change to the tested version")
}

// Without the list of versions, the row still offers the tested one.
func TestStrataVersionsNotRead(t *testing.T) {
	r := newStrataRig(t)
	r.have(strataOldImage)
	r.testStrata.tags = func(context.Context, string) ([]string, error) { return nil, errors.New("HTTP 503") }
	r.add(withImage(strataMain, strataOldImage))
	r.without(t, r.pageText("/instances", ">Change to the tested version<"), "Update to")
	r.call("POST", "/instances/main/update", "", http.StatusBadGateway, "could not be read: HTTP 503")
}

// A new version that does not accept the model changes nothing: the old
// container goes on, and the page shows the reason and the settings.
func TestStrataUpdateRefused(t *testing.T) {
	r := newStrataRig(t)
	r.add(strataMain)
	r.start("main")
	before := r.instance("main")
	unchanged := func(when string) {
		t.Helper()
		if err := strata.CheckFiles(before, r.cfg.DataDir, r.cfg.ModelsPath()); err != nil {
			t.Errorf("%s: the files of the instance: %v", when, err)
		}
		if got := r.prepared(); !slices.Equal(got, []string{before.Model.Prepared}) {
			t.Errorf("%s: prepared folders %v", when, got)
		}
		r.wantImages(when, strataImage, "")
		if r.strataEngine.status("main").State != process.StateRunning || r.starts("main") != 1 {
			t.Errorf("%s: the running instance was touched", when)
		}
	}

	r.eng.Mu.Lock()
	r.setupFails = "this model needs a newer engine"
	r.eng.Mu.Unlock()
	r.call("POST", "/instances/main/update", "", http.StatusBadRequest, "this model needs a newer engine")
	unchanged("refused by the setup")
	rec := r.save("POST", "/main/update", nil, "this model needs a newer engine", "Save changes", "Show output")
	if trigger := rec.Header().Get("HX-Trigger"); trigger != "strataSaveFailed" {
		t.Errorf("HX-Trigger = %q", trigger)
	}
	if got := submitted(t, rec.Body.String()).Get("image"); got != strataNewImage {
		t.Errorf("the dialog has the image %s", got)
	}

	// The version needs other prepared files, and the disk is full.
	r.eng.Mu.Lock()
	r.setupFails, r.needs[strataNewImage], r.preparedBytes = "", "packs/tokenizer.json", 1<<60
	r.eng.Mu.Unlock()
	r.writeModel("q/qwen.gguf", 1000) // not the answer for the file before
	before = r.instance("main")
	r.call("POST", "/instances/main/update", "", http.StatusBadRequest, "Not enough disk space")
	unchanged("without disk space")

	r.eng.Mu.Lock()
	r.eng.PullErr = errors.New("no space left on device")
	delete(r.eng.Images, strataNewImage)
	r.eng.Mu.Unlock()
	r.call("POST", "/instances/main/update", "", http.StatusBadRequest, "no space left on device")
	unchanged("without the image")
}

// The progress says when a version makes other prepared files, and the library
// is scanned again with the new version.
func TestStrataUpdateProgress(t *testing.T) {
	r := newStrataRig(t)
	r.eng.Mu.Lock()
	r.needs[strataNewImage] = "packs/tokenizer.json"
	delete(r.eng.Images, strataNewImage)
	r.eng.Mu.Unlock()
	r.library("q/qwen.gguf")
	r.add(strataMain)
	var notes []string
	job := &managedSave[strata.Instance]{Asked: r.strataEngine.withImage(r.instance("main"), strataNewImage), OriginalID: "main", ImageOnly: true}
	r.eng.Mu.Lock()
	r.onSetup = func(string) {
		job.update(func() {
			if len(notes) == 0 || notes[len(notes)-1] != job.Note {
				notes = append(notes, job.Note)
			}
		})
	}
	r.eng.Mu.Unlock()
	r.strataEngine.runSave(job, r.instance("main"))
	want := []string{"", "Strata makes new prepared files now, about 100 B. The old ones go at the end, when no instance uses them."}
	if job.Err != nil || !slices.Equal(notes, want) {
		t.Errorf("notes %q, %v", notes, job.Err)
	}
	await(t, r.scanStrataLibrary())
	if lib, _ := r.strataLibrary.json(); lib.Image != strataNewImage || len(lib.Builds) != 1 {
		t.Errorf("the library is from %s, with %d builds", lib.Image, len(lib.Builds))
	}
	// The page shows the note.
	job.update(func() { job.Phase, job.Err = managedSavePrepare, nil })
	token := r.strataEngine.saves.add(job)
	r.page("GET", "/instances/save/"+token, nil, http.StatusOK, "Strata prepares the model.", "about 100 B.")
}

// An instance that moved to a GPU of another kind cannot go back to its image.
func TestStrataNoRollBackToAnotherKindOfGPU(t *testing.T) {
	r := newStrataRig(t)
	r.testStrata.tags = func(context.Context, string) ([]string, error) { return nil, nil }
	r.add(strataMain)
	r.call("PUT", "/instances/main", withImage(strings.Replace(strataMain, `"gpus":[0]`, `"gpus":[2]`, 1), strataAMDImage), http.StatusOK, "Saved.")
	r.wantImages("after the move", strataAMDImage, strataImage)
	r.without(t, r.pageText("/instances", ">0.2.44<"), ">Roll back<", "before the last change")
	r.call("POST", "/instances/main/rollback", "", http.StatusBadRequest, "for NVIDIA GPUs")
}

// Only the images of Strata that no instance needs go, and only when the user
// says so.
func TestStrataRemoveOldImages(t *testing.T) {
	r := newStrataRig(t)
	mine, tools, latest := "localhost/strata:mine", "ghcr.io/niko1221/strata-tools:0.2.43-cuda13", strata.ImageRepo+":latest-cuda13"
	r.have(strataOldImage, mine, tools, latest, strata.Image("0.2.9", strata.FlavorCUDA))
	r.eng.Mu.Lock()
	r.eng.ImageSize = 1 << 30
	r.eng.ImageIDs = map[string]string{latest: "sha256:new", mine: "sha256:mine"}
	r.eng.Mu.Unlock()
	status := func() (v strataImageJSON) {
		t.Helper()
		if err := json.Unmarshal([]byte(r.call("GET", "/image", "", http.StatusOK, `"old":`)), &v); err != nil {
			t.Fatal(err)
		}
		slices.Sort(v.Old.Images)
		return v
	}

	r.add(withImage(strataMain, strataOldImage))
	r.call("POST", "/instances/main/tested", "", http.StatusOK, "")
	r.add(withImage(strataJSON("two", 1, "two", "q/qwen.gguf", "", ""), mine))
	old := []string{strata.Image("0.2.9", strata.FlavorCUDA), strataNewImage, strataAMDImage, latest}
	slices.Sort(old)
	if v := status(); !slices.Equal(v.Old.Images, old) || v.Old.Bytes != 4<<30 {
		t.Errorf("old images %+v, want %v", v.Old, old)
	}
	body := r.pageText("/instances", ">Remove old images (4.0 GiB)<", "No Strata instance needs these images, also not for Roll back.", "This frees up to 4.0 GiB.")
	if strings.Count(body, ">Remove old images") != 2 {
		t.Error("not each row has the button")
	}

	// A save can need one of them.
	waits, release := r.holdSetup("two")
	save := r.inBackground("POST", "/instances/two/rollback", "")
	r.wantAnswer(save, http.StatusConflict, "no image to go back to")
	save = r.inBackground("PUT", "/instances/two", withImage(strataJSON("two", 1, "two", "q/qwen.gguf", "", ""), strataNewImage))
	await(t, waits)
	r.call("DELETE", "/image/old", "", http.StatusConflict, "A Strata instance is being saved now")
	close(release)
	r.wantAnswer(save, http.StatusOK, "Saved.")
	if n := r.eng.Called("rmi "); n != 0 {
		t.Errorf("%d images removed", n)
	}

	// One stays, because a container that toolchest does not know uses it.
	r.eng.OnCall = func(_ context.Context, call string) error {
		if call == "rmi "+strataAMDImage {
			return errors.New("the container my-strata uses it")
		}
		return nil
	}
	r.call("DELETE", "/image/old", "", http.StatusBadGateway, strataAMDImage+" could not be removed: the container my-strata uses it")
	r.eng.OnCall = nil
	keep := []string{strataOldImage, strataImage, strataNewImage, mine, tools, strataAMDImage}
	slices.Sort(keep)
	if got := r.images(); !slices.Equal(got, keep) {
		t.Errorf("images %v\nwant %v", got, keep)
	}
	r.pageText("/instances", "Remove 0.2.44-rocm-gfx120x? No Strata instance needs this image")
	if rec := r.page("DELETE", "/image/old", nil, http.StatusOK, "main", "two"); rec.Header().Get("HX-Trigger") != "strataInstancesChanged" {
		t.Errorf("HX-Trigger = %q", rec.Header().Get("HX-Trigger"))
	}
	r.without(t, r.pageText("/instances"), "Remove old images")
	r.call("DELETE", "/image/old", "", http.StatusOK, `{"images":[],"size_bytes":0}`)
	if v := status(); len(v.Old.Images) != 0 || v.Installed != strataNewImage {
		t.Errorf("after the removal %+v", v)
	}
	r.cfg.StrataEnabled = false
	r.call("DELETE", "/image/old", "", http.StatusConflict, "off")
}
