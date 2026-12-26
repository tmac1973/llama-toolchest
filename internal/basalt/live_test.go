//go:build live

package basalt

// A live check with the real Basalt, run by hand on a machine with a
// Blackwell GPU:
//
//	go test -c -tags live -o basalt.live ./internal/basalt
//	LIVE_MODELS=/data/models LIVE_FILE=Qwen4-35B-A3B-NVFP4.basalt LIVE_DATA=/data/live \
//	  ./basalt.live -test.run Live -test.v
//
// LIVE_FILE is relative to $LIVE_MODELS/basalt. LIVE_DATA is an empty
// folder that the test may write to. LIVE_GPU is a CDI name, by default
// "nvidia.com/gpu=0"; "none" runs the config check only.
//
// It works out the install as toolchest does. To test a container
// install, run it in a container that has the engine's socket, and both
// folders on a mount.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func TestLiveBasalt(t *testing.T) {
	modelsDir, file, dataDir := os.Getenv("LIVE_MODELS"), os.Getenv("LIVE_FILE"), os.Getenv("LIVE_DATA")
	if modelsDir == "" || file == "" || dataDir == "" {
		t.Skip("LIVE_MODELS, LIVE_FILE and LIVE_DATA not set")
	}
	device := os.Getenv("LIVE_GPU")
	if device == "" {
		device = "nvidia.com/gpu=0"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	eng, err := containerapi.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	self, inContainer, err := eng.Self(ctx)
	if err != nil {
		t.Fatal(err)
	}
	place := radiance.NewHostPlacement
	if inContainer {
		place = radiance.NewContainerPlacement
	}
	pl, err := place(ctx, eng, dataDir, modelsDir)
	if err != nil {
		t.Fatal(err)
	}
	p := NewPlace(pl)
	t.Logf("%s install, %s %s, rootless %v; container user %s, folder owner %d", p.Mode, p.Engine.Engine, p.Engine.Version, p.Rootless, p.User, p.OwnerUID)

	inst := Instance{
		ID: "live", Image: DefaultImage, Port: 18095, APIKey: "live-test-key",
		Models: []ModelEntry{{Name: "live", File: file, MaxContext: 32768, KV: "int8", Vision: VisionDynamic}},
	}
	step := time.Now()
	lap := func(what string) {
		t.Logf("%s: %s", what, time.Since(step).Round(10*time.Millisecond))
		step = time.Now()
	}
	if err := Check(ctx, eng, inst, p, func(l string) { t.Log(l) }); err != nil {
		t.Fatalf("a good config: %v", err)
	}
	lap("check of a good config")
	bad := inst
	bad.Models = []ModelEntry{{Name: "bad", File: file, ExtraJSON: `{"bogus-key": 1}`}}
	if err := Check(ctx, eng, bad, p, nil); err == nil || !strings.Contains(err.Error(), "model bad: --bogus-key is not an engine flag") {
		t.Errorf("a wrong setting: %v", err)
	}
	if _, err := eng.Inspect(ctx, checkContainerName(inst.ID)); !containerapi.IsNotFound(err) {
		t.Errorf("the check's container is still there: %v", err)
	}
	if _, err := os.Stat(checkDir(dataDir, inst.ID)); !os.IsNotExist(err) {
		t.Errorf("the check's folder is still there: %v", err)
	}
	if device == "none" {
		return
	}

	if inContainer {
		if err := eng.EnsureNetwork(ctx, p.Network); err != nil {
			t.Fatal(err)
		}
		if err := eng.ConnectNetwork(ctx, p.Network, self.Name); err != nil {
			t.Fatal(err)
		}
	}
	dir := Dir(dataDir, inst.ID)
	if err := Prepare(dir, inst, p.OwnerUID, p.OwnerGID); err != nil {
		t.Fatal(err)
	}
	spec, err := Spec(inst, p, device)
	if err != nil {
		t.Fatal(err)
	}
	r := containerrun.New("Basalt", eng, 200)
	step = time.Now()
	if err := r.Start(containerrun.Config{
		Spec: spec, HealthURL: BaseURL(inst, inContainer) + "/health", HealthReady: Ready,
		HealthInterval: 200 * time.Millisecond, HealthTimeout: time.Minute, StopTimeout: StopTimeout,
	}); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	if err := r.WaitRunning(ctx); err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(r.RecentLogs(), "\n"))
	}
	lap("ready, no model loaded")

	chat := func(key, model string) (int, string) {
		body, _ := json.Marshal(map[string]any{"model": model, "max_tokens": 200, "reasoning_effort": "none",
			"messages": []map[string]string{{"role": "user", "content": "What is 17*3? Answer with the number only."}}})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, BaseURL(inst, inContainer)+"/v1/chat/completions", bytes.NewReader(body))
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
	if code, out := chat("wrong", "live"); code != http.StatusUnauthorized {
		t.Errorf("a wrong key: %d %s", code, out)
	}
	if code, out := chat(inst.APIKey, "live"); code != http.StatusOK || !strings.Contains(out, "51") {
		t.Errorf("chat: %d %s\n%s", code, out, strings.Join(r.RecentLogs(), "\n"))
	}
	lap("first answer, with the load")

	// Only a host install sees the container's processes.
	if !inContainer {
		libs := cudaLibraries()
		t.Logf("libcuda in use: %v", libs)
		if len(libs) == 0 || strings.Contains(strings.Join(libs, " "), "compat") {
			t.Errorf("Basalt does not use the host's libcuda: %v", libs)
		}
	}
	step = time.Now()
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	lap("stop")
	if _, err := eng.Inspect(ctx, spec.Name); !containerapi.IsNotFound(err) {
		t.Errorf("container still there after the stop: %v", err)
	}
	// Toolchest must be able to delete what Basalt wrote.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		t.Logf("in the folder: %s", e.Name())
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Errorf("delete the instance's folder: %v", err)
	}
}

// cudaLibraries lists the libcuda files that Basalt's processes mapped.
func cudaLibraries() []string {
	seen := map[string]bool{}
	var out []string
	maps, _ := filepath.Glob("/proc/[0-9]*/maps")
	for _, m := range maps {
		cmd, _ := os.ReadFile(filepath.Join(filepath.Dir(m), "cmdline"))
		if !bytes.Contains(cmd, []byte("basalt")) {
			continue
		}
		data, _ := os.ReadFile(m)
		for _, lib := range regexp.MustCompile(`/\S*libcuda\.so\S*`).FindAllString(string(data), -1) {
			if !seen[lib] {
				seen[lib] = true
				out = append(out, lib)
			}
		}
	}
	return out
}
