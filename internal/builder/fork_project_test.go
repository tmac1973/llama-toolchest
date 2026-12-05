package builder

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/forks"
)

// Each curated fork is a project built like llama.cpp from its own repo.
func TestForkProjects(t *testing.T) {
	llama, _ := FindProject(ProjectLlamaCpp)
	for _, f := range forks.Curated() {
		p, ok := FindProject(f.ID)
		if !ok {
			t.Fatalf("no project for fork %s", f.ID)
		}
		if !p.IsFork() || p.Repo != f.Repo || p.IDPrefix != f.ID+"-" || p.CloneDir != f.ID {
			t.Errorf("%s project = %+v", f.ID, p)
		}
		if p.Required.Name != "llama-server" || !slices.Equal(p.BaseCMakeArgs, llama.BaseCMakeArgs) {
			t.Errorf("%s does not build llama-server like llama.cpp", f.ID)
		}
		for _, b := range []string{"rocm", "cuda"} {
			if p.SupportsBackend(b) != slices.Contains(f.Backends, b) {
				t.Errorf("%s SupportsBackend(%s) disagrees with the fork entry", f.ID, b)
			}
		}
		// A fork with release tags lists them (TestForkReleaseTags).
		if refs, err := p.listRefs(t.Context(), ""); !f.ReleaseTags && (err != nil || len(refs) != 0) {
			t.Errorf("%s refs = %v, %v; want none (latest only)", f.ID, refs, err)
		}
		// A fork takes llama.cpp's options, LLAMA_* included.
		if !slices.EqualFunc(ProjectOptions(f.ID, "rocm"), ProjectOptions(ProjectLlamaCpp, "rocm"),
			func(a, b BuildOption) bool { return a.Flag == b.Flag }) {
			t.Errorf("%s options differ from llama.cpp's", f.ID)
		}
	}
	amp, ok := FindProject("llamampere")
	if !ok || !amp.SupportsBackend("cuda") || amp.SupportsBackend("rocm") || amp.Repo != "https://github.com/JakeATX/llamAmpere" {
		t.Errorf("llamampere project = %+v (found %v)", amp, ok)
	}
	if got := amp.ninjaTargets(); !slices.Equal(got, []string{"llama-server", "llama-bench"}) {
		t.Errorf("llamampere ninja targets = %v", got)
	}
	if llama, _ := FindProject(""); llama.ninjaTargets() != nil {
		t.Errorf("llama.cpp ninja targets = %v, want all", llama.ninjaTargets())
	}
	avalon, ok := FindProject("avalon")
	if !ok || avalon.SupportsBackend("vulkan") {
		t.Errorf("avalon project = %v, vulkan %v", ok, avalon.SupportsBackend("vulkan"))
	}
	// A generation kind never finds a fork.
	if p, ok := ProjectForKind(ForkKind); ok {
		t.Errorf("ProjectForKind(fork) = %s", p.ID)
	}
}

func TestBuildIDRefShortensFullSHA(t *testing.T) {
	sha := "ad2c6e750c7e1fb59363bff7d5a58e4794603c13"
	if got := buildIDRef(sha, sha); got != "ad2c6e7" {
		t.Errorf("buildIDRef(full SHA) = %q", got)
	}
	if got := buildIDRef("origin/main", sha); got != "main-ad2c6e7" {
		t.Errorf("buildIDRef(origin/main) = %q", got)
	}
}

// llamAmpere releases on branches its main does not have, so "latest"
// is its newest vX.Y.Z tag; Avalon has no tags and keeps its branch.
func TestForkReleaseTags(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	amp, _ := FindProject("llamampere")
	avalon, _ := FindProject("avalon")
	if amp.LatestNotesURL != "https://github.com/JakeATX/llamAmpere/releases" {
		t.Errorf("llamampere notes URL = %q", amp.LatestNotesURL)
	}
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
	ctx := context.Background()
	if ref, err := amp.latestRef(ctx, dir); err != nil || ref != "origin/master" {
		t.Errorf("no tags: latest = %q, %v; want the default branch", ref, err)
	}
	for _, tag := range []string{"v0.8.0.4", "v0.8.0.10", "v0.8.0.5", "rc-v0.9"} {
		git("tag", tag)
	}
	if ref, err := amp.latestRef(ctx, dir); err != nil || ref != "v0.8.0.10" {
		t.Errorf("latest = %q, %v; want v0.8.0.10", ref, err)
	}
	if refs, _ := amp.listRefs(ctx, dir); !slices.Equal(refs, []string{"v0.8.0.10", "v0.8.0.5", "v0.8.0.4"}) {
		t.Errorf("refs = %v", refs)
	}
	if ref, _ := avalon.latestRef(ctx, dir); ref != "origin/master" {
		t.Errorf("avalon latest = %q, want its default branch", ref)
	}
}
