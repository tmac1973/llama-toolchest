package builder

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"
)

// audio.cpp builds for the GPU backends only, keeps its model manager
// off, and runs only its two programs through ninja.
func TestAudioCppProject(t *testing.T) {
	p, ok := FindProject(ProjectAudioCpp)
	if !ok {
		t.Fatal("audio.cpp project missing")
	}
	for b, want := range map[string]bool{"rocm": true, "cuda": true, "vulkan": true, "metal": true, "cpu": false} {
		if got := p.SupportsBackend(b); got != want {
			t.Errorf("SupportsBackend(%s) = %v, want %v", b, got, want)
		}
	}
	if !slices.Contains(p.BaseCMakeArgs, "-DAUDIOCPP_BUILD_NATIVE_MODEL_MANAGER=OFF") {
		t.Errorf("base args %v leave the model manager to its default", p.BaseCMakeArgs)
	}
	if got := p.ninjaTargets(); !slices.Equal(got, []string{"audiocpp_server", "audiocpp_cli"}) {
		t.Errorf("ninja targets = %v", got)
	}
	if !p.Submodules {
		t.Error("audio.cpp needs its submodules (ggml)")
	}
	if got := p.NotesURL("v0.9.8"); got != "https://github.com/0xShug0/audio.cpp/releases/tag/v0.9.8" {
		t.Errorf("notes URL = %q", got)
	}
}

// The profile's GGML_* backend flags are passed through as they are
// (audio.cpp reads them as its ENGINE_ENABLE_* defaults); CUDA builds get
// toolchest's architecture list, as acestep.cpp does.
func TestAudioCppMapFlags(t *testing.T) {
	p, _ := FindProject(ProjectAudioCpp)
	rocm, _ := FindProfile("rocm")
	flags := copyFlags(rocm.CMakeFlags)
	p.MapFlags(flags)
	if flags["GGML_HIP"] != "ON" || flags["CMAKE_CUDA_ARCHITECTURES"] != "" {
		t.Errorf("rocm flags = %v", flags)
	}
	cuda := map[string]string{"GGML_CUDA": "ON"}
	p.MapFlags(cuda)
	if cuda["GGML_CUDA"] != "ON" || cuda["CMAKE_CUDA_ARCHITECTURES"] != aceSafeCUDAArchs {
		t.Errorf("cuda flags = %v", cuda)
	}
}

// "latest" is the newest plain vX.Y.Z tag; side tags such as
// v0.9.8-mr3-acemusic are not offered.
func TestAudioCppRefs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	p, _ := FindProject(ProjectAudioCpp)
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "one")
	for _, tag := range []string{"v0.9.7", "v0.9.8", "v0.9.8-mr3-acemusic", "v0.9.10"} {
		git("tag", tag)
	}
	ctx := context.Background()
	if ref, err := p.latestRef(ctx, dir); err != nil || ref != "v0.9.10" {
		t.Errorf("latest = %q, %v; want v0.9.10", ref, err)
	}
	if refs, _ := p.listRefs(ctx, dir); !slices.Equal(refs, []string{"v0.9.10", "v0.9.8", "v0.9.7"}) {
		t.Errorf("refs = %v", refs)
	}
}
