//go:build live

package radiance

// Live test against a real engine and GPU. Run it inside the
// llama-toolchest container (so Self finds it), with socket access set
// up by setup.sh:
//
//	go test -c -tags live -o radiance-live ./internal/radiance/
//	podman cp radiance-live llama-toolchest:/tmp/
//	podman exec -e RADIANCE_LIVE_IMAGE=stilldeadcode/radiance:2.4.1 \
//	  -e RADIANCE_LIVE_FILE=inkling-2-mini-iq4r-v4/inkling-2-mini-iq4r-v4.rad \
//	  -e RADIANCE_LIVE_GPU_UID=<16 hex digits> \
//	  llama-toolchest /tmp/radiance-live -test.v -test.run Live -test.timeout 30m

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

func liveEnv(t *testing.T, key string) string {
	v := os.Getenv(key)
	if v == "" {
		t.Skip(key + " not set")
	}
	return v
}

func TestLiveStartAdoptStop(t *testing.T) {
	image, file, uid := liveEnv(t, "RADIANCE_LIVE_IMAGE"), liveEnv(t, "RADIANCE_LIVE_FILE"), liveEnv(t, "RADIANCE_LIVE_GPU_UID")
	dataDir, modelsDir := "/data", "/data/models"
	ctx := context.Background()
	eng, err := containerapi.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewContainerPlacement(ctx, eng, dataDir, modelsDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("placement: engine %s %s, self %s, keep-groups %v, groups %v", p.Engine.Engine, p.Engine.Version, p.SelfName, p.KeepGroups, p.GroupAdd)
	inst := Instance{ID: "livetest", GPUs: []int{0}, Image: image, APIKey: "live-test-key",
		Models: []ModelEntry{{Name: "livetest-model", File: file, TP: 1, MaxModelLen: 8192, ExtraYAML: "kv-cache-dtype: i8\n"}}}
	gpus := []monitor.GPUInfo{{Index: 0, UniqueID: uid}}
	t.Cleanup(func() {
		eng.Remove(context.Background(), ContainerName(inst.ID), true)
		eng.Remove(context.Background(), checkContainerName(inst.ID), true)
		os.RemoveAll(ConfigDir(dataDir, inst.ID))
	})

	m := NewManager(eng)
	logs := m.Subscribe(inst.ID)
	go func() {
		for l := range logs {
			t.Log("| " + l)
		}
	}()
	if err := m.Check(ctx, inst, p); err != nil {
		t.Fatalf("check: %v", err)
	}
	bad := inst
	bad.ExtraYAML = "bogus-key: 1\n"
	if err := m.Check(ctx, bad, p); err == nil {
		t.Error("check accepted an unknown key")
	} else {
		t.Logf("bad config refused: %v", err)
	}

	start := time.Now()
	if err := m.Start(ctx, inst, p, gpus); err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if err := m.WaitRunning(wctx, inst.ID); err != nil {
		t.Fatalf("not running: %v", err)
	}
	t.Logf("running after %s: %+v", time.Since(start).Round(time.Second), m.Status(inst.ID))
	listModels(t, p.BaseURL(inst), inst.APIKey)

	// A new manager, as after a toolchest restart, takes it back.
	m2 := NewManager(eng)
	if err := m2.Adopt(ctx, []Instance{inst}, p, gpus); err != nil {
		t.Fatal(err)
	}
	if err := m2.WaitRunning(wctx, inst.ID); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if a, b := m.Status(inst.ID).ContainerID, m2.Status(inst.ID).ContainerID; a != b {
		t.Errorf("adopted %s, started %s", b, a)
	}
	if err := m2.Stop(inst.ID); err != nil {
		t.Fatal(err)
	}
	if st := m2.Status(inst.ID); st.State != process.StateStopped {
		t.Errorf("after stop: %+v", st)
	}
	if _, err := eng.Inspect(ctx, ContainerName(inst.ID)); !containerapi.IsNotFound(err) {
		t.Errorf("container still there: %v", err)
	}
}

func listModels(t *testing.T, base, key string) {
	req, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("/v1/models: %v", err)
	}
	defer resp.Body.Close()
	var out struct {
		Data []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"data"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	t.Logf("/v1/models: HTTP %d %+v", resp.StatusCode, out.Data)
	if resp.StatusCode != http.StatusOK || len(out.Data) != 1 || out.Data[0].ID != "livetest-model" {
		t.Errorf("unexpected /v1/models answer")
	}
}

// TestLiveNoGPU runs everything before the GPU against a real engine: the
// placement from toolchest's own container, the network, the mount plan,
// the image pull, --check with a good and a bad config, and creating
// (not starting) the server container from the real spec. It needs no
// AMD GPU, so it also runs on Docker hosts with other GPUs. Run it in a
// container that has the engine socket and a /data volume, named by
// LLAMA_TOOLCHEST_CONTAINER_NAME:
//
//	RADIANCE_LIVE_IMAGE=stilldeadcode/radiance:2.4.1 RADIANCE_LIVE_NOGPU=1 ./radiance-live -test.run LiveNoGPU -test.v
func TestLiveNoGPU(t *testing.T) {
	image := liveEnv(t, "RADIANCE_LIVE_IMAGE")
	liveEnv(t, "RADIANCE_LIVE_NOGPU")
	dataDir, modelsDir := "/data", "/data/models"
	ctx := context.Background()
	eng, err := containerapi.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewContainerPlacement(ctx, eng, dataDir, modelsDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("placement: engine %s %s (subpath %v), self %s, keep-groups %v, groups %v",
		p.Engine.Engine, p.Engine.Version, p.Engine.SupportsSubpath, p.SelfName, p.KeepGroups, p.GroupAdd)
	if err := os.MkdirAll(modelsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inst := Instance{ID: "livenogpu", GPUs: []int{0}, Image: image, APIKey: "live-test-key",
		Models: []ModelEntry{{Name: "livenogpu-model", File: "o--r/none.rad", TP: 1, MaxModelLen: 8192}}}
	t.Cleanup(func() {
		eng.Remove(context.Background(), ContainerName(inst.ID), true)
		eng.Remove(context.Background(), checkContainerName(inst.ID), true)
		os.RemoveAll(ConfigDir(dataDir, inst.ID))
	})

	m := NewManager(eng)
	if err := m.PrepareNetwork(ctx, p.SelfName); err != nil {
		t.Fatalf("network: %v", err)
	}
	self, _, err := eng.Self(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("self networks: %v", self.Networks)
	mounts, err := PlanMounts(p.Self, p.Engine, dataDir, modelsDir, inst.ID)
	if err != nil {
		t.Fatalf("mounts: %v", err)
	}
	for _, mt := range mounts {
		t.Logf("mount %s %s subpath %q -> %s ro=%v", mt.Type, mt.Source, mt.Subpath, mt.Target, mt.ReadOnly)
	}
	if err := m.Check(ctx, inst, p); err != nil {
		t.Fatalf("check: %v", err)
	}
	bad := inst
	bad.ExtraYAML = "bogus-key: 1\n"
	if err := m.Check(ctx, bad, p); err == nil {
		t.Error("check accepted an unknown key")
	} else {
		t.Logf("bad config refused: %v", err)
	}

	spec, config, err := BuildSpec(inst, p, []monitor.GPUInfo{{Index: 0, UniqueID: "00000000000000aa"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(dataDir, inst.ID, config); err != nil {
		t.Fatal(err)
	}
	cid, err := eng.Create(ctx, spec)
	if err != nil {
		t.Fatalf("create the server container: %v", err)
	}
	ci, err := eng.Inspect(ctx, cid)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("server container %s created: network %s %v, %d mounts", ci.Name, ci.NetworkMode, ci.Networks, len(ci.Mounts))
}
