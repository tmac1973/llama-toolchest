package builder

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// trellis.cpp builds for the GPU backends only, turns HIP graphs off, and
// runs only its two programs through ninja. They land at the top of the
// build directory.
func TestTrellisProject(t *testing.T) {
	p, ok := FindProject(ProjectTrellis)
	if !ok {
		t.Fatal("trellis.cpp project missing")
	}
	if p.Kind != "trellis" || p.IDPrefix != "trellis-" {
		t.Errorf("kind = %q, ID prefix = %q", p.Kind, p.IDPrefix)
	}
	for b, want := range map[string]bool{"rocm": true, "cuda": true, "vulkan": true, "metal": true, "cpu": false} {
		if got := p.SupportsBackend(b); got != want {
			t.Errorf("SupportsBackend(%s) = %v, want %v", b, got, want)
		}
	}
	if !slices.Contains(p.BaseCMakeArgs, "-DGGML_HIP_GRAPHS=OFF") {
		t.Errorf("base args %v leave HIP graphs to their default", p.BaseCMakeArgs)
	}
	if got := p.ninjaTargets(); !slices.Equal(got, []string{"trellis-server", "trellis-cli"}) {
		t.Errorf("ninja targets = %v", got)
	}
	if !p.Submodules {
		t.Error("trellis.cpp needs its submodules (ggml)")
	}
	if got := p.NotesURL("v0.9.1"); got != "https://github.com/pwilkin/trellis.cpp/releases/tag/v0.9.1" {
		t.Errorf("notes URL = %q", got)
	}

	dir := t.TempDir()
	want := filepath.Join(dir, "trellis-server")
	if err := os.WriteFile(want, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findBuilt(dir, p.Required); got != want {
		t.Errorf("findBuilt = %q, want the top-level trellis-server", got)
	}
}

// trellis.cpp reads the GGML_* backend flags itself. ROCm builds lose
// LTO, CUDA builds get toolchest's architecture list, and the
// llama.cpp-only OpenSSL switch is dropped everywhere.
func TestTrellisMapFlags(t *testing.T) {
	p, _ := FindProject(ProjectTrellis)
	for _, tc := range []struct {
		backend   string
		lto, cuda string
	}{
		{"GGML_HIP", "", ""},
		{"GGML_CUDA", "ON", aceSafeCUDAArchs},
		{"GGML_VULKAN", "ON", ""},
		{"GGML_METAL", "ON", ""},
	} {
		flags := map[string]string{tc.backend: "ON", "GGML_LTO": "ON", "LLAMA_OPENSSL": "ON"}
		p.MapFlags(flags)
		if flags[tc.backend] != "ON" {
			t.Errorf("%s dropped", tc.backend)
		}
		if got := flags["GGML_LTO"]; got != tc.lto {
			t.Errorf("%s: GGML_LTO = %q, want %q", tc.backend, got, tc.lto)
		}
		if got := flags["CMAKE_CUDA_ARCHITECTURES"]; got != tc.cuda {
			t.Errorf("%s: CMAKE_CUDA_ARCHITECTURES = %q, want %q", tc.backend, got, tc.cuda)
		}
		if _, ok := flags["LLAMA_OPENSSL"]; ok {
			t.Errorf("%s: LLAMA_OPENSSL kept", tc.backend)
		}
	}
	native := map[string]string{"GGML_CUDA": "ON", "GGML_NATIVE": "ON"}
	p.MapFlags(native)
	if native["CMAKE_CUDA_ARCHITECTURES"] != "native" {
		t.Errorf("native CUDA flags = %v", native)
	}

	// The form does not offer an option the build would drop.
	hasLTO := func(profile string) bool {
		return slices.ContainsFunc(ProjectOptions(ProjectTrellis, profile), func(o BuildOption) bool { return o.Flag == "GGML_LTO" })
	}
	if hasLTO("rocm") || !hasLTO("cuda") {
		t.Errorf("LTO offered: rocm %v, cuda %v; want only cuda", hasLTO("rocm"), hasLTO("cuda"))
	}
}

// Versions before v0.9.1 are not offered, and "latest" is the default
// branch until a new enough version is tagged.
func TestTrellisRefs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	p, _ := FindProject(ProjectTrellis)
	root := t.TempDir()
	upstream, clone := filepath.Join(root, "upstream"), filepath.Join(root, "clone")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(root, "init", "-q", "-b", "main", upstream)
	git(upstream, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "one")
	git(upstream, "tag", "v0.8.0")
	git(upstream, "tag", "v0.8.1")
	git(root, "clone", "-q", upstream, clone)

	check := func(wantLatest string, wantRefs ...string) {
		t.Helper()
		ctx := context.Background()
		if ref, err := p.latestRef(ctx, clone); err != nil || ref != wantLatest {
			t.Errorf("latest = %q, %v; want %s", ref, err, wantLatest)
		}
		if refs, err := p.listRefs(ctx, clone); err != nil || !slices.Equal(refs, wantRefs) {
			t.Errorf("refs = %v, %v; want %v", refs, err, wantRefs)
		}
	}
	check("origin/main")
	git(clone, "tag", "v0.9.1")
	git(clone, "tag", "v0.10.0")
	git(clone, "tag", "v0.10.1-test")
	check("v0.10.0", "v0.10.0", "v0.9.1")
}

// A version tag older than v0.9.1 is refused before anything is cloned
// and leaves no build record. Branches and commits carry no version, and
// other projects have no oldest version.
func TestTrellisOldestVersion(t *testing.T) {
	p, _ := FindProject(ProjectTrellis)
	for ref, ok := range map[string]bool{
		"v0.8.1": false, "v0.9.0": false, "v0.9": false, "v0": false,
		"tags/v0.8.1": false, "refs/tags/v0.8.1": false, "refs/tags/v0.9.1": true,
		"v0.9.1": true, "v0.9.2": true, "v0.10.0": true, "v1.0.0": true,
		"": true, "latest": true, "main": true, "6b9d57f": true,
	} {
		if err := p.checkRef(ref); (err == nil) != ok {
			t.Errorf("checkRef(%q) = %v, want accepted = %v", ref, err, ok)
		}
	}
	audio, _ := FindProject(ProjectAudioCpp)
	if err := audio.checkRef("v0.0.1"); err != nil {
		t.Errorf("audio.cpp refuses v0.0.1: %v", err)
	}

	b := NewBuilder(t.TempDir())
	_, err := b.BuildProject(context.Background(), ProjectTrellis, "cuda", "v0.8.1", "", false, nil, "", "")
	if err == nil || !strings.Contains(err.Error(), "v0.9.1 or newer") {
		t.Errorf("v0.8.1: %v, want a version refusal", err)
	}
	if got := b.ListAll(); len(got) != 0 {
		t.Errorf("a refused build left records: %+v", got)
	}
}
