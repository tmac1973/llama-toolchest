//go:build live

package strata

// A live check against a real engine, run by hand on a test machine:
//
//	LIVE_STRATA_IMAGE=ghcr.io/niko1221/strata:0.2.44-rocm-gfx120x \
//	LIVE_MODELS_DIR=/path/to/models \
//	  go test -tags live -run Live -v ./internal/strata
//
// The image must be there already. The scan needs no GPU and has no network.
// It only reads the models folder. The registry and the results of the test
// are in a temporary folder.

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func TestLiveLibrary(t *testing.T) {
	image, modelsDir := os.Getenv("LIVE_STRATA_IMAGE"), os.Getenv("LIVE_MODELS_DIR")
	if image == "" || modelsDir == "" {
		t.Skip("LIVE_STRATA_IMAGE or LIVE_MODELS_DIR not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	eng, err := containerapi.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ver, err := eng.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	info, err := eng.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	place := managed.NewPlace(radiance.Placement{Mode: radiance.PlaceHost, Engine: ver, Rootless: info.Rootless,
		DataDir: t.TempDir(), ModelsDir: modelsDir, LabelDisable: os.Getenv("LIVE_LABEL_DISABLE") != ""})
	reg := models.NewRegistry(t.TempDir(), modelsDir)
	t.Logf("%s %s, rootless %v; %d models in the registry", ver.Engine, ver.Version, info.Rootless, reg.ScanModels())

	s := NewScanner()
	start := time.Now()
	lib, err := s.Library(ctx, eng, place, image, reg)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first scan: %s", time.Since(start).Round(time.Millisecond))
	for _, b := range lib.Builds {
		t.Logf("%s, prepared %d MB: %s", b.Title, b.PreparedBytes>>20, short(b))
	}
	for _, u := range lib.Unknown {
		t.Logf("unknown %s: %s", u.Path, u.Reason)
	}
	start = time.Now()
	again, err := s.Library(ctx, eng, place, image, reg)
	if err != nil || !reflect.DeepEqual(again, lib) {
		t.Errorf("the second scan has another result: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("the second scan took %s, so it did not use the first one", took)
	}
	if len(lib.Builds) == 0 {
		t.Error("Strata knows no model of this library")
	}
	if text, err := json.Marshal(lib); err == nil && os.Getenv("LIVE_JSON") != "" {
		t.Logf("%s", text)
	}
}
