package radconvert

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

func TestProbeImageAndCache(t *testing.T) {
	resetProbeCache()
	dataDir := t.TempDir()
	cacheDir := filepath.Join(dataDir, "radiance", "convert", "image-cache")

	eng := radiancetest.NewFakeEngine(dataDir)
	eng.Images["stilldeadcode/radiance:2.4.1"] = true
	eng.ImageIDs = map[string]string{"stilldeadcode/radiance:2.4.1": "sha256:1234567890abcdef1234567890abcdef"}

	helpRaw, err := os.ReadFile("rad-convert-help.txt")
	if err != nil {
		t.Fatal(err)
	}
	sampleRecipe, err := os.ReadFile(filepath.Join("testdata", "gemma4-31b-dense-bf16-w4a8g-df2.recipe"))
	if err != nil {
		t.Fatal(err)
	}

	probeLogs := []string{probeHelpStart}
	probeLogs = append(probeLogs, strings.Split(strings.TrimSpace(string(helpRaw)), "\n")...)
	probeLogs = append(probeLogs,
		probeHelpEnd,
		probeArchsStart,
		"gemma4.so",
		"qwen35_bf16.so",
		"inkling2.so",
		probeArchsEnd,
		probePluginsStart,
		"  25 gemma4           0.1.0    architecture  gemma4 @ (unquantised)",
		"  30 hyv3             0.2.0    architecture  hyv3 @ (unquantised), hyv3 @ fp8, hyv3 @ gguf_ftype_15",
		"  31 hyv4flash        0.2.0    architecture  hyv4flash @ (unquantised)",
		"  51 nemotron35_embed 0.5.0    architecture  mistral3 @ (unquantised)",
		"  75 libquant         0.2.0    quantizers    rtn gptq cast awq autoround",
		probePluginsEnd,
		probeRecipeStart+"/opt/radiance/share/radiance/recipes/gemma4-31b-dense-bf16-w4a8g-df2.recipe===",
	)
	probeLogs = append(probeLogs, strings.Split(strings.TrimSpace(string(sampleRecipe)), "\n")...)
	probeLogs = append(probeLogs, probeRecipeEnd)

	probeRuns := 0
	eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[LabelProbe] == "1" {
			probeRuns++
			if spec.NetworkMode != "none" {
				t.Errorf("probe NetworkMode = %q, want none", spec.NetworkMode)
			}
			if len(spec.Devices) != 0 {
				t.Errorf("probe attached devices %v, want none", spec.Devices)
			}
			return true, 0, probeLogs
		}
		return false, 0, nil
	}

	info, err := ProbeImage(context.Background(), eng, radiance.Placement{}, cacheDir, "stilldeadcode/radiance:2.4.1", nil)
	if err != nil {
		t.Fatalf("ProbeImage: %v", err)
	}
	if probeRuns != 1 {
		t.Fatalf("probeRuns = %d, want 1", probeRuns)
	}
	if !info.SupportsReuse || !info.SupportsCalib {
		t.Errorf("SupportsReuse=%v SupportsCalib=%v, want both true", info.SupportsReuse, info.SupportsCalib)
	}
	if len(info.ArchPlugins) != 4 || info.ArchPlugins[2].Plugin != "hyv4flash" {
		t.Errorf("ArchPlugins = %+v", info.ArchPlugins)
	}
	if len(info.Quantizers) != 5 {
		t.Errorf("Quantizers = %v", info.Quantizers)
	}
	// Architectures merges .so names + rad-info --plugins model types (e.g. mistral3).
	joinedArch := strings.Join(info.Architectures, ",")
	for _, want := range []string{"gemma4", "hyv4flash", "mistral3", "qwen35_bf16"} {
		if !strings.Contains(joinedArch, want) {
			t.Errorf("Architectures = %v, missing %q", info.Architectures, want)
		}
	}
	if len(info.Recipes) != 1 || !info.Recipes[0].NeedsCalib {
		t.Errorf("Recipes = %+v", info.Recipes)
	}
	if eng.Containers() != 0 {
		t.Errorf("probe container was not removed: %d left", eng.Containers())
	}

	// Second call hits memory cache without spawning a container.
	if _, err := ProbeImage(context.Background(), eng, radiance.Placement{}, cacheDir, "stilldeadcode/radiance:2.4.1", nil); err != nil {
		t.Fatalf("second ProbeImage: %v", err)
	}
	if probeRuns != 1 {
		t.Errorf("second call spawned container: probeRuns = %d", probeRuns)
	}

	// Clearing memory cache still hits disk cache.
	resetProbeCache()
	cached, err := ProbeImage(context.Background(), eng, radiance.Placement{}, cacheDir, "stilldeadcode/radiance:2.4.1", nil)
	if err != nil {
		t.Fatalf("disk-cached ProbeImage: %v", err)
	}
	if probeRuns != 1 || len(cached.Recipes) != 1 {
		t.Errorf("disk cache missed: probeRuns=%d recipes=%d", probeRuns, len(cached.Recipes))
	}
}

func TestProbeImageFailureCleansUp(t *testing.T) {
	resetProbeCache()
	dataDir := t.TempDir()
	eng := radiancetest.NewFakeEngine(dataDir)
	eng.Images["broken:1"] = true
	eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[LabelProbe] == "1" {
			return true, 2, []string{"line 1", "fatal: missing binary"}
		}
		return false, 0, nil
	}
	_, err := ProbeImage(context.Background(), eng, radiance.Placement{}, "", "broken:1", nil)
	if err == nil || !strings.Contains(err.Error(), "exit code 2") || !strings.Contains(err.Error(), "missing binary") {
		t.Fatalf("err = %v; want exit code 2 and log tail", err)
	}
	if eng.Containers() != 0 {
		t.Errorf("failed probe container leaked: %d left", eng.Containers())
	}
}
