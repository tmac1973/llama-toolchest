package api

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/strata"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
	"github.com/tmac1973/llama-toolchest/internal/testutil/gguftest"
)

// The library has what Strata says of the models of the registry and of those
// in its own folder.
func TestStrataLibrary(t *testing.T) {
	r := newStrataRig(t)
	r.eng.Mu.Lock()
	r.eng.Images = map[string]bool{"ghcr.io/other/image:1": true}
	r.eng.Mu.Unlock()
	r.call("GET", "/library", "", http.StatusOK, `"builds":[],"unknown":[]`)
	r.call("POST", "/library/scan", "", http.StatusConflict, "No Strata image is on this machine yet.")
	r.call("GET", "/library", "", http.StatusOK, `"error":"No Strata image is on this machine yet.`)

	r.eng.Mu.Lock()
	r.eng.Images[strataImage] = true
	r.eng.Mu.Unlock()
	at := r.cfg.ModelsPath()
	r.registry.Add(&models.Model{ID: "qwen", ModelID: "o/qwen", Filename: "qwen.gguf", FilePath: at + "/q/qwen.gguf", Arch: "qwen36"})
	r.registry.Add(&models.Model{ID: "unknown", ModelID: "o/unknown", Filename: "unknown.gguf", FilePath: at + "/u/unknown.gguf", Arch: "mystery"})
	r.writeModel("strata/nemo/nemo.strata", 100)
	body := r.call("POST", "/library/scan", "", http.StatusOK, `"image":"`+strataImage+`"`)
	for _, want := range []string{
		`"title":"Qwen3.6 UD-Q4","can_start":true,"files":[{"path":"q/qwen.gguf","size":1000,"role":"model"}]`,
		`{"path":"u/unknown.gguf","reason":"Strata does not support the architecture mystery."}`,
		`"title":"NemoChonk Compact","can_start":false`, `"name":"tekken.json"`, `"scanning":false`, `"scanned_at":"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
	}

	// Nothing changed: no container. A failure keeps the last answer.
	_, scans := r.counts()
	r.call("POST", "/library/scan", "", http.StatusOK, "")
	if _, now := r.counts(); now != scans {
		t.Errorf("%d scans of files that did not change", now-scans)
	}
	r.eng.SelfInfo.NetworkMode = "host"
	r.call("POST", "/library/scan", "", http.StatusConflict, "bridge network")
	r.call("GET", "/library", "", http.StatusOK, "Qwen3.6 UD-Q4")
}

// "Scan again" finds a GGUF file that the user copied into the models folder.
func TestStrataLibraryScanFindsCopiedFile(t *testing.T) {
	r := newStrataRig(t)
	r.writeModel("me--Copied/glimmer.gguf", 0)
	new(gguftest.Builder).String("general.architecture", "muse-glimmer").WriteFile(t, filepath.Join(r.cfg.ModelsPath(), "me--Copied", "glimmer.gguf"))
	r.call("POST", "/library/scan", "", http.StatusOK, `"path":"me--Copied/glimmer.gguf"`)
}

// A scan starts when a download ends and when an instance gets the first
// image. A second one during a scan makes it look again.
func TestStrataLibraryScansByItself(t *testing.T) {
	r := newStrataRig(t)
	r.registry.Add(&models.Model{ID: "qwen", ModelID: "o/qwen", Filename: "qwen.gguf", FilePath: r.cfg.ModelsPath() + "/q/qwen.gguf", Arch: "qwen36"})
	builds := func() int {
		out, _ := r.strataLibrary.json()
		return len(out.Builds)
	}
	r.add(strataJSON("main", 0, "glimmer", "g/glimmer.gguf", "", ""))
	testutil.Eventually(t, func() bool { return builds() == 1 }, "the library after the first image")

	begun, release := make(chan struct{}), make(chan struct{})
	first := true
	r.writeModel("strata/a/no-draft.gguf", 5)
	r.eng.OnCall = func(_ context.Context, call string) error {
		if first && strings.HasPrefix(call, "create llama-toolchest-scan") {
			first = false
			close(begun)
			<-release
		}
		return nil
	}
	done := r.scanStrataLibrary()
	await(t, begun)
	r.writeModel("strata/b/glimmer.gguf", 5)
	r.onDownloadComplete("hf", "d", "o/mmproj", "mmproj-x.gguf", 5)
	r.call("GET", "/library", "", http.StatusOK, `"scanning":true`)
	close(release)
	await(t, done)
	if got := builds(); got != 3 {
		t.Errorf("%d builds after a download during a scan", got)
	}

	r.cfg.StrataEnabled = false
	_, scans := r.counts()
	r.writeModel("strata/c/glimmer.gguf", 6)
	await(t, r.scanStrataLibrary())
	if _, now := r.counts(); now != scans {
		t.Error("a scan runs with Strata off")
	}
}

// strataTags is the tag list of GHCR.
func strataTags(_ context.Context, repo string) ([]string, error) {
	if repo != "niko1221/strata" {
		return nil, http.ErrNotSupported
	}
	return []string{"latest-cuda13", "0.2.44-cuda13", "0.3.0-cuda13", "0.4.0-rocm-gfx120x", strata.TestedVersion + "-cuda13"}, nil
}
