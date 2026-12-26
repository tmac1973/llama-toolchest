package api

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

func ownBasalt(version string) string { return basalt.ImageRepo + ":" + version }

// publish sets the tag list of GHCR, as if the last read of it was long
// ago.
func (r *basaltRig) publish(err error, tags ...string) {
	r.eng.Mu.Lock()
	r.tags, r.tagsErr = tags, err
	r.eng.Mu.Unlock()
	r.basaltTags.mu.Lock()
	r.basaltTags.at = time.Time{}
	r.basaltTags.mu.Unlock()
}

// onImage is basaltMainJSON with another image.
func onImage(image string) string {
	return strings.Replace(basaltMainJSON, `"basalt:1"`, fmt.Sprintf("%q", image), 1)
}

func (r *basaltRig) wantImages(t *testing.T, when, image, before string) {
	t.Helper()
	if inst := r.instance(t, "main"); inst.Image != image || inst.PrevImage != before {
		t.Errorf("%s: image %q, before %q; want %q, before %q", when, inst.Image, inst.PrevImage, image, before)
	}
}

func TestBasaltUpdateAndRollBack(t *testing.T) {
	r := newBasaltRig(t)
	r.publish(nil, "0.9.0", "0.11.0", "latest", "sha-1a2b3c", "0.10.0")
	v9, v11 := ownBasalt("0.9.0"), ownBasalt("0.11.0")
	r.run(t, "main", onImage(v9))
	r.call(t, "POST", "/main/rollback", "", http.StatusConflict, "no image to go back to")
	// The page does not wait for the list, so the button can come later.
	testutil.Eventually(t, func() bool {
		return strings.Contains(r.page(t, "GET", "", nil, http.StatusOK, "0.9.0").Body.String(), "Update to 0.11.0")
	}, "the row never offered the update")

	// Refused by the new version: nothing changes, and the page shows the
	// settings with the new version chosen.
	r.eng.Mu.Lock()
	r.refuse = "kv is now cache"
	r.eng.Mu.Unlock()
	r.call(t, "POST", "/main/update", "", http.StatusBadRequest, "kv is now cache")
	rec := r.save(t, "POST", "/main/update", nil, "kv is now cache", "Save changes")
	if trigger := rec.Header().Get("HX-Trigger"); trigger != "basaltSaveFailed" {
		t.Errorf("HX-Trigger = %q", trigger)
	}
	if got := submitted(t, rec.Body.String()).Get("image"); got != v11 {
		t.Errorf("the dialog has the image %s", got)
	}
	r.wantImages(t, "after a refused update", v9, "")
	if r.basaltStatus("main").State != process.StateRunning || r.starts("main") != 1 {
		t.Error("a refused update touched the running instance")
	}
	r.eng.Mu.Lock()
	r.refuse = ""
	r.eng.Mu.Unlock()

	steps := []struct{ action, image, before string }{
		{"update", v11, v9}, {"rollback", v9, v11}, {"rollback", v11, v9},
	}
	for i, step := range steps {
		r.call(t, "POST", "/main/"+step.action, "", http.StatusOK, "starts again")
		r.wait(t, "main", process.StateRunning)
		r.wantImages(t, step.action, step.image, step.before)
		if got := r.eng.Image(basalt.ContainerName("main")); got != step.image || r.starts("main") != i+2 {
			t.Errorf("%s: the container has %s after %d starts", step.action, got, r.starts("main"))
		}
	}
	r.call(t, "POST", "/main/update", "", http.StatusConflict, "newest image already")
	body := html.UnescapeString(r.page(t, "GET", "", nil, http.StatusOK, "Go back to the image 0.9.0? main restarts").Body.String())
	if strings.Contains(body, "Update to") {
		t.Error("the row offers an update of the newest version")
	}
	r.call(t, "POST", "/none/update", "", http.StatusNotFound, "not found")
}

// A stopped instance stays stopped, and the page does not ask first.
func TestBasaltUpdateWhileStopped(t *testing.T) {
	r := newBasaltRig(t)
	r.publish(nil, "0.10.0", "0.11.0")
	r.call(t, "POST", "", onImage(ownBasalt("0.10.0")), http.StatusCreated, "")
	r.save(t, "POST", "/main/update", nil, "Saved.")
	r.wantImages(t, "update", ownBasalt("0.11.0"), ownBasalt("0.10.0"))
	body := html.UnescapeString(r.page(t, "GET", "", nil, http.StatusOK, "Roll back").Body.String())
	if strings.Contains(body, "main restarts") {
		t.Error("the row of a stopped instance asks before a roll back")
	}
	r.save(t, "POST", "/main/rollback", nil, "Saved.")
	r.wantImages(t, "roll back", ownBasalt("0.10.0"), ownBasalt("0.11.0"))
	if r.basaltActive("main") || r.starts("main") != 0 {
		t.Error("a change of the image started a stopped instance")
	}

	// A failed pull changes nothing.
	r.eng.Mu.Lock()
	r.eng.PullErr = errors.New("no space left on device")
	clear(r.eng.Images)
	r.eng.Mu.Unlock()
	r.save(t, "POST", "/main/update", nil, "no space left on device")
	r.wantImages(t, "a failed pull", ownBasalt("0.10.0"), ownBasalt("0.11.0"))
}

// toolchest updates only its own image, but it goes back to any.
func TestBasaltUpdateOfOtherImages(t *testing.T) {
	r := newBasaltRig(t)
	r.publish(nil, "0.10.0", "0.11.0")
	r.call(t, "POST", "", basaltMainJSON, http.StatusCreated, "")
	if _, err := r.basaltVersions(time.Second); err != nil {
		t.Fatal(err)
	}
	for _, image := range []string{"basalt:1", "basalt:0.10.0", ownBasalt("test")} {
		r.call(t, "PUT", "/main", onImage(image), http.StatusOK, "Saved.")
		if body := r.page(t, "GET", "", nil, http.StatusOK).Body.String(); strings.Contains(body, "Update to") {
			t.Errorf("the row offers an update of %s", image)
		}
		r.call(t, "POST", "/main/update", "", http.StatusConflict, "which toolchest cannot update")
	}
	r.call(t, "PUT", "/main", basaltMainJSON, http.StatusOK, "Saved.")
	r.call(t, "PUT", "/main", onImage(ownBasalt("0.10.0")), http.StatusOK, "Saved.")
	r.page(t, "GET", "", nil, http.StatusOK, "Update to 0.11.0", "Go back to the image before the last change: basalt:1.")

	// No list: no button, and an update says why.
	r.publish(errors.New("HTTP 503"))
	if _, err := r.basaltVersions(time.Second); err == nil {
		t.Error("a failed read gave no error")
	}
	if body := r.page(t, "GET", "", nil, http.StatusOK).Body.String(); strings.Contains(body, "Update to") {
		t.Error("the row offers an update without a list")
	}
	r.call(t, "POST", "/main/update", "", http.StatusBadGateway, "could not be read: HTTP 503")
	r.call(t, "POST", "/main/rollback", "", http.StatusOK, `"image":"basalt:1"`)
}

// An edit that is saved while the update gets its image is not undone.
func TestBasaltUpdateKeepsEditDuringPull(t *testing.T) {
	r := newBasaltRig(t)
	r.publish(nil, "0.11.0")
	r.call(t, "POST", "", onImage(ownBasalt("0.10.0")), http.StatusCreated, "")
	r.eng.OnCall = func(_ context.Context, call string) error {
		if call == "pull "+ownBasalt("0.11.0") {
			inst := r.instance(t, "main")
			inst.IdleStopMin = 7
			_, err := r.basalt.Update(inst)
			return err
		}
		return nil
	}
	r.call(t, "POST", "/main/update", "", http.StatusOK, `"idle_stop_min":7`)
	r.wantImages(t, "update", ownBasalt("0.11.0"), ownBasalt("0.10.0"))
}

func TestBasaltVersionsCache(t *testing.T) {
	r := newBasaltRig(t)
	reads := func() int {
		r.eng.Mu.Lock()
		defer r.eng.Mu.Unlock()
		return r.tagReads
	}
	age := func(d time.Duration) {
		r.basaltTags.mu.Lock()
		defer r.basaltTags.mu.Unlock()
		r.basaltTags.at = r.basaltTags.at.Add(-d)
	}
	want := func(when string, n int, versions ...string) {
		t.Helper()
		got, _ := r.basaltVersions(time.Second)
		if !slices.Equal(got, versions) || reads() != n {
			t.Errorf("%s: %v after %d reads, want %v after %d", when, got, reads(), versions, n)
		}
	}
	r.publish(nil, "0.9.0", "0.11.0")
	want("first", 1, "0.11.0", "0.9.0")
	age(basaltTagsTTL - time.Minute)
	want("before it is old", 1, "0.11.0", "0.9.0")
	r.eng.Mu.Lock()
	r.tagsErr = errors.New("offline")
	r.eng.Mu.Unlock()
	age(time.Minute)
	want("old", 2)
	want("just after a failed read", 2)
	age(basaltTagsRetry)
	r.eng.Mu.Lock()
	r.tagsErr = nil
	r.eng.Mu.Unlock()
	want("after the retry time", 3, "0.11.0", "0.9.0")

	// A registry that does not answer holds up nothing, and is asked once.
	answer := make(chan struct{})
	asked := make(chan struct{}, 10)
	r.testBasalt.tags = func(context.Context, string) ([]string, error) {
		asked <- struct{}{}
		<-answer
		return []string{"0.12.0"}, nil
	}
	age(basaltTagsTTL)
	for range 3 {
		if got, err := r.basaltVersions(0); err != nil || len(got) != 2 {
			t.Errorf("during a read: %v, %v", got, err)
		}
	}
	close(answer)
	testutil.Eventually(t, func() bool {
		got, _ := r.basaltVersions(0)
		return slices.Equal(got, []string{"0.12.0"})
	}, "the read never ended")
	if len(asked) != 1 {
		t.Errorf("asked %d times", len(asked))
	}
}

func TestBasaltFormImages(t *testing.T) {
	r := newBasaltRig(t)
	def := basalt.ImageVersion(basalt.DefaultImage)
	r.publish(nil, "0.9.0", def, "99.0.0", "latest")
	list := r.page(t, "GET", "/form", nil, http.StatusOK,
		`<option value="`+basalt.DefaultImage+`" selected>`+def+` (default)</option>`, ">99.0.0</option>", ">0.9.0</option>").Body.String()
	if strings.Index(list, "99.0.0") > strings.Index(list, "0.9.0<") || strings.Contains(list, "latest") {
		t.Errorf("the versions are not sorted, or have a tag that is none:\n%s", list)
	}

	// Without the list, the default and the instance's own are there.
	r.publish(errors.New("HTTP 503"))
	r.call(t, "POST", "", onImage(ownBasalt("0.10.0")), http.StatusCreated, "")
	r.page(t, "GET", "/form?id=main", nil, http.StatusOK, ">"+def+" (default)</option>",
		`<option value="`+ownBasalt("0.10.0")+`" selected>`, "could not be read (HTTP 503)")
	r.page(t, "POST", "", map[string][]string{"id": {"x"}, "gpu": {"0"}, "image": {"other"}}, http.StatusOK, "Type the name of the other image")
}
