package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/enginenotes"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// aceMusicServer is instanceServer with a complete ACE Music set.
func aceMusicServer(t *testing.T) *Server {
	t.Helper()
	s := instanceServer(t)
	e, _ := generation.LookupCatalog("acemusic-v1-flash")
	set := generation.ModelSet{ID: e.ID, Name: e.Name, Kind: e.Kind, CatalogID: e.ID, Complete: true}
	for _, c := range e.Components {
		c.Path = filepath.Join("/models/gen-models/ACE-Music--ACE-Music-V1-Flash", filepath.FromSlash(c.File))
		set.Components = append(set.Components, c)
	}
	if err := s.gen.AddModelSet(set); err != nil {
		t.Fatal(err)
	}
	return s
}

// An ACE Music instance needs no build: it gets the image and a first
// reservation, on a machine with AMD or NVIDIA GPUs; elsewhere it is
// refused.
func TestAceMusicCreateInstance(t *testing.T) {
	s := aceMusicServer(t)
	rec := httptest.NewRecorder()
	// A build sent with the form is ignored.
	s.handleGenCreateInstance(rec, instanceReq("POST", "/", "", "", url.Values{
		"model_set": {"acemusic-v1-flash"}, "gpu": {"0"}, "build": {"sd-master-1-abc-vulkan"}}))
	vendor := s.monitor.GPUVendor()
	if vendor != "rocm" && vendor != "nvidia" {
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "AMD and NVIDIA GPUs only") {
			t.Errorf("machine without AMD or NVIDIA GPUs: %d %s", rec.Code, rec.Body.String())
		}
		return
	}
	image := generation.AceMusicImageFor(vendor)
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	inst, err := s.gen.Instance("acemusic-v1-flash")
	if err != nil {
		t.Fatal(err)
	}
	if inst.BuildID != "" || inst.Image != image || inst.ReservedMiB != generation.AceMusicReservationMiB {
		t.Errorf("instance = %+v", inst)
	}
	// The row names the image.
	if !strings.Contains(rec.Body.String(), imageShortName(image)) {
		t.Errorf("the row does not name the image:\n%s", rec.Body.String())
	}
	// No container engine answers in tests.
	s.engine = nil
	if err := s.launchAceMusic(inst, mustSet(t, s, inst.ModelSetID)); err == nil || !strings.Contains(err.Error(), "no container engine answered") {
		t.Errorf("start = %v", err)
	}
}

func TestCheckImageVendor(t *testing.T) {
	for _, v := range []string{"rocm", "nvidia"} {
		if err := checkImageVendor(v); err != nil {
			t.Errorf("%s refused: %v", v, err)
		}
	}
	for _, v := range []string{"metal", ""} {
		if err := checkImageVendor(v); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
	if got := imageShortName(generation.AceMusicImageROCm); got != "acemusic-rocm:v0.1.2" {
		t.Errorf("imageShortName = %q", got)
	}
}

// The custom set form cannot make an ACE Music set.
func TestAceMusicCustomSetRefused(t *testing.T) {
	s := aceMusicServer(t)
	rec := httptest.NewRecorder()
	s.handleGenCreateSet(rec, htmxReq("POST", "/", url.Values{"name": {"My music"}, "kind": {"acemusic"}}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "only from the catalog") {
		t.Errorf("custom ACE Music set: %d %s", rec.Code, rec.Body.String())
	}
}

// Kind names and engine notes; /v1/models is TestAceMusicV1Model.
func TestAceMusicKindLabels(t *testing.T) {
	if genKindLabel(generation.KindAceMusic) != "music" {
		t.Error("kind label")
	}
	if genNotesSource(generation.KindAceMusic) != enginenotes.SourceAceMusic || !enginenotes.IsGeneration(enginenotes.SourceAceMusic) {
		t.Error("engine notes source")
	}
}

func mustSet(t *testing.T, s *Server, id string) generation.ModelSet {
	t.Helper()
	set, err := s.gen.ModelSet(id)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// Deleting an ACE Music instance removes its data folder and the empty
// instance folder above it (seen left behind on asmodean, 2026-12-17).
func TestAceMusicDeleteRemovesFolders(t *testing.T) {
	s := aceMusicServer(t)
	addInstance(t, s, generation.Instance{ID: "am", ModelSetID: "acemusic-v1-flash", Image: generation.AceMusicImageROCm, Port: 8090, ReservedMiB: 10240})
	data := generation.AceMusicDataDir(s.cfg.DataDir, "am")
	if err := os.MkdirAll(filepath.Join(data, "out", "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleGenDeleteInstance(rec, instanceReq("DELETE", "/", "am", "", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(generation.InstanceDir(s.cfg.DataDir, "am")); !os.IsNotExist(err) {
		t.Errorf("instance folder still there: %v", err)
	}
}

// The Models page shows the ACE Music credit next to the set.
func TestAceMusicSetRowCredit(t *testing.T) {
	s := aceMusicServer(t)
	for _, set := range s.gen.ModelSets() {
		if set.ID != "acemusic-v1-flash" {
			continue
		}
		row := s.genSetRowFor(set)
		if row.Attribution == nil || row.Attribution.URL != generation.AceMusicAttributionURL {
			t.Fatalf("attribution = %+v", row.Attribution)
		}
		var buf strings.Builder
		if err := testTemplates(t).ExecuteTemplate(&buf, "gen_model_sets", genModelsData{Sets: []genSetRow{row}}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), `href="https://acemusic.ai"`) {
			t.Errorf("the set row has no ACE Music link:\n%s", buf.String())
		}
		return
	}
	t.Fatal("set not listed")
}
