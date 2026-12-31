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
//
// TestLiveServer also needs a free GPU:
//
//	LIVE_GPU=1 LIVE_BUILDS="qwen4-35b-a3b/UD-Q4_K_XL,glimmer/" LIVE_PORT=18097
//
// LIVE_GPU is toolchest's number of the card, or of several, such as 0,1, with
// the Main card last. LIVE_BUILDS are parts of the names that TestLiveLibrary
// prints. It prepares each build, starts it, asks it a question and stops it.
// It writes prepared files below the models folder, about 24 GB for the first
// build here, and deletes those it made.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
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

// liveServer is one build in TestLiveServer.
type liveServer struct {
	eng   *containerapi.Client
	place managed.Place
	gpus  []monitor.GPUInfo
	port  int
}

func TestLiveServer(t *testing.T) {
	image, modelsDir, builds := os.Getenv("LIVE_STRATA_IMAGE"), os.Getenv("LIVE_MODELS_DIR"), os.Getenv("LIVE_BUILDS")
	numbers := os.Getenv("LIVE_GPU")
	if image == "" || modelsDir == "" || builds == "" || numbers == "" {
		t.Skip("LIVE_STRATA_IMAGE, LIVE_MODELS_DIR, LIVE_BUILDS or LIVE_GPU not set")
	}
	l := liveServer{port: 18097}
	if p, err := strconv.Atoi(os.Getenv("LIVE_PORT")); err == nil {
		l.port = p
	}
	ctx := context.Background()
	eng, err := containerapi.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	l.eng = eng
	pl, err := radiance.NewHostPlacement(ctx, l.eng, t.TempDir(), modelsDir)
	if err != nil {
		t.Fatal(err)
	}
	l.place = managed.NewPlace(pl)
	t.Logf("%s %s, rootless %v", l.place.Engine.Engine, l.place.Engine.Version, l.place.Rootless)
	for _, number := range strings.Split(numbers, ",") {
		index, err := strconv.Atoi(number)
		gpu, ok := liveGPU(index)
		if err != nil || !ok {
			t.Fatalf("no GPU %q", number)
		}
		t.Logf("GPU %d %s %s, %d of %d MiB used", gpu.Index, gpu.Name, gpu.Arch, gpu.VRAMUsedMiB, gpu.VRAMTotalMiB)
		if gpu.VRAMUsedMiB > 1024 {
			t.Fatal("the GPU is not free")
		}
		l.gpus = append(l.gpus, gpu)
	}
	if _, err := l.eng.EnsureInternalNetwork(ctx, NetworkOf(l.place), true); err != nil {
		t.Fatal(err)
	}
	reg := models.NewRegistry(t.TempDir(), modelsDir)
	reg.ScanModels()
	lib, err := NewScanner().Library(ctx, l.eng, l.place, image, reg)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range strings.Split(builds, ",") {
		i := slices.IndexFunc(lib.Builds, func(b Build) bool { return b.CanStart && strings.Contains(short(b), want) })
		if i < 0 {
			t.Errorf("no build %q that can start", want)
			continue
		}
		t.Run(lib.Builds[i].Title, func(t *testing.T) { l.run(t, image, lib.Builds[i]) })
	}
}

func liveGPU(index int) (monitor.GPUInfo, bool) {
	m := monitor.New(time.Hour)
	m.Start()
	defer m.Stop()
	for _, g := range m.Current().GPU {
		if g.Index == index {
			return g, true
		}
	}
	return monitor.GPUInfo{}, false
}

func (l liveServer) run(t *testing.T, image string, b Build) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	inst := Instance{ID: "live", Image: image, Port: l.port, APIKey: "live-test-key",
		Model: Model{Name: "live", Family: b.Family, Build: b.Build, Custom: b.Custom, Files: b.Files, Context: 32768, Vision: VisionGPU}}
	for _, gpu := range l.gpus {
		inst.GPUs = append(inst.GPUs, gpu.Index)
	}
	step := time.Now()
	lap := func(what string) {
		t.Logf("%s: %s", what, time.Since(step).Round(100*time.Millisecond))
		step = time.Now()
	}
	root, dir := preparedRoot(l.place.ModelsDir), Folders.Dir(l.place.DataDir, inst.ID)
	had := names(t, root)
	var output []string
	opts := PrepareOptions{GPUs: l.gpus, OnLine: func(line string) { output = append(output, line) }}
	prepare := func(inst Instance) string {
		t.Helper()
		output = nil
		name, err := Prepare(ctx, l.eng, inst, l.place, opts)
		if err != nil {
			t.Fatalf("prepare: %v\n%s", err, strings.Join(output, "\n"))
		}
		return name
	}
	inst.Model.Prepared = prepare(inst)
	if !slices.Contains(had, inst.Model.Prepared) {
		defer func() {
			freed, err := RemovePrepared(l.place.ModelsDir, inst.Model.Prepared, nil)
			t.Logf("deleted %s, %d MB: %v", inst.Model.Prepared, freed>>20, err)
		}()
	}
	draft, err := DraftState(dir + prepareSuffix)
	if err != nil {
		t.Fatal(err)
	}
	lap(fmt.Sprintf("prepare of %s, draft model %v", inst.Model.Prepared, draft))
	if err := errors.Join(Commit(l.place.DataDir, inst.ID), DropOld(l.place.DataDir, inst.ID)); err != nil {
		t.Fatal(err)
	}

	// Another instance uses the same files and changes nothing. Only the
	// names, sizes and times: the files are large.
	list := func() map[string]string {
		out := map[string]string{}
		filepath.WalkDir(filepath.Join(root, inst.Model.Prepared), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				t.Error(err)
				return nil
			}
			info, err := d.Info()
			if err == nil {
				out[p] = fmt.Sprint(info.Size(), info.ModTime())
			}
			return err
		})
		return out
	}
	before := list()
	other := inst
	other.ID, other.Model.NoDraft = "live2", true
	if name := prepare(other); name != inst.Model.Prepared || !maps.Equal(before, list()) {
		t.Errorf("the second prepare used %s, or changed the files", name)
	}
	if on, err := DraftState(Folders.Dir(l.place.DataDir, other.ID) + prepareSuffix); err != nil || on {
		t.Errorf("draft model off: %v, %v", on, err)
	}
	lap("second prepare, draft model off")

	spec, err := Spec(inst, l.place, l.gpus)
	if err != nil {
		t.Fatal(err)
	}
	r := containerrun.New("Strata", l.eng, 400)
	base := BaseURL(inst, false)
	cfg := containerrun.Config{
		Spec: spec, HealthURL: base + "/health", HealthReady: Ready,
		HealthInterval: 500 * time.Millisecond, HealthTimeout: StartTimeout, StopTimeout: StopTimeout,
	}
	if Direct(l.place) {
		cfg.Started = func(ctx context.Context, id string) (string, error) {
			info, err := l.eng.Inspect(ctx, id)
			base = DirectURL(info.Addresses[NetworkOf(l.place)])
			return base + "/health", err
		}
	}
	if err := r.Start(cfg); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	if err := r.WaitRunning(ctx); err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(r.RecentLogs(), "\n"))
	}
	lap("ready")
	for _, gpu := range l.gpus {
		g, _ := liveGPU(gpu.Index)
		t.Logf("%d MiB used on GPU %d", g.VRAMUsedMiB, gpu.Index)
	}
	chat := func(key string) (int, string) {
		body, _ := json.Marshal(map[string]any{"model": "any-name", "max_tokens": 1000,
			"messages": []map[string]string{{"role": "user", "content": "What is 17*3? Answer with the number only."}}})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out)
	}
	if code, out := chat("wrong"); code != http.StatusUnauthorized {
		t.Errorf("a wrong key: %d %s", code, out)
	}
	if code, out := chat(inst.APIKey); code != http.StatusOK || !strings.Contains(out, "51") {
		t.Errorf("chat: %d %s\n%s", code, out, strings.Join(r.RecentLogs(), "\n"))
	}
	lap("answer")
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	lap("stop")
	if _, err := l.eng.Inspect(ctx, spec.Name); !containerapi.IsNotFound(err) {
		t.Errorf("container still there after the stop: %v", err)
	}
	for _, gpu := range l.gpus {
		if g, _ := liveGPU(gpu.Index); g.VRAMUsedMiB > gpu.VRAMUsedMiB+200 {
			t.Errorf("%d MiB used on GPU %d after the stop, %d before", g.VRAMUsedMiB, gpu.Index, gpu.VRAMUsedMiB)
		}
	}
	if !maps.Equal(before, list()) {
		t.Error("the server changed the prepared files")
	}
	for _, id := range []string{inst.ID, other.ID} {
		if err := errors.Join(Folders.RemoveDir(l.place.DataDir, id), Discard(l.place.DataDir, l.place.ModelsDir, id)); err != nil {
			t.Errorf("delete the instance's folder: %v", err)
		}
	}
}
