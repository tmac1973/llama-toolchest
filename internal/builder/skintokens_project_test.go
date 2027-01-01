package builder

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// skin-tokens.cpp builds for the GPU backends only and runs its one
// program through ninja.
func TestSkinTokensProject(t *testing.T) {
	p, ok := FindProject(ProjectSkinTokens)
	if !ok {
		t.Fatal("skin-tokens.cpp project missing")
	}
	if byKind, ok := ProjectForKind("skintokens"); !ok || byKind.ID != ProjectSkinTokens {
		t.Errorf("ProjectForKind(skintokens) = %s, %v", byKind.ID, ok)
	}
	if p.IDPrefix != "skintokens-" {
		t.Errorf("ID prefix = %q", p.IDPrefix)
	}
	for b, want := range map[string]bool{"rocm": true, "cuda": true, "vulkan": true, "metal": true, "cpu": false} {
		if got := p.SupportsBackend(b); got != want {
			t.Errorf("SupportsBackend(%s) = %v, want %v", b, got, want)
		}
	}
	if got := p.ninjaTargets(); !slices.Equal(got, []string{"skintokens-cli"}) {
		t.Errorf("ninja targets = %v", got)
	}
	for _, arg := range []string{"-DSKINTOKENS_BUILD_TESTS=OFF", "-DSKINTOKENS_CPU_ALL_VARIANTS=OFF", "-DGGML_HIP_GRAPHS=OFF"} {
		if !slices.Contains(p.BaseCMakeArgs, arg) {
			t.Errorf("base args %v lack %s", p.BaseCMakeArgs, arg)
		}
	}
	if !p.Submodules {
		t.Error("skin-tokens.cpp needs its submodule (ggml)")
	}
	if got := p.NotesURL(skinTokensCommit); got != "https://github.com/localai-org/skin-tokens.cpp/commit/"+skinTokensCommit {
		t.Errorf("notes URL = %q", got)
	}
}

// The engine's Vulkan switch is on by default, so every build sets it:
// on for Vulkan, off for the others. ROCm builds lose LTO, CUDA builds get
// toolchest's architecture list, and the llama.cpp-only OpenSSL switch is
// dropped everywhere.
func TestSkinTokensMapFlags(t *testing.T) {
	p, _ := FindProject(ProjectSkinTokens)
	for _, tc := range []struct {
		backend           string
		vulkan, lto, cuda string
	}{
		{"GGML_HIP", "OFF", "", ""},
		{"GGML_CUDA", "OFF", "ON", aceSafeCUDAArchs},
		{"GGML_VULKAN", "ON", "ON", ""},
		{"GGML_METAL", "OFF", "ON", ""},
	} {
		flags := map[string]string{tc.backend: "ON", "GGML_LTO": "ON", "LLAMA_OPENSSL": "ON"}
		p.MapFlags(flags)
		if flags[tc.backend] != "ON" {
			t.Errorf("%s dropped", tc.backend)
		}
		for flag, want := range map[string]string{
			"SKINTOKENS_ENABLE_VULKAN": tc.vulkan, "GGML_LTO": tc.lto,
			"CMAKE_CUDA_ARCHITECTURES": tc.cuda, "LLAMA_OPENSSL": "",
		} {
			if got := flags[flag]; got != want {
				t.Errorf("%s: %s = %q, want %q", tc.backend, flag, got, want)
			}
		}
	}

	// The form does not offer an option the build would drop or the
	// engine's CMake file overwrites.
	for _, tc := range []struct {
		profile     string
		lto, native bool
	}{{"rocm", false, false}, {"cuda", true, true}, {"vulkan", true, false}, {"metal", true, false}} {
		opts := ProjectOptions(ProjectSkinTokens, tc.profile)
		for flag, want := range map[string]bool{"GGML_LTO": tc.lto, "GGML_NATIVE": tc.native} {
			if got := slices.ContainsFunc(opts, func(o BuildOption) bool { return o.Flag == flag }); got != want {
				t.Errorf("%s offers %s = %v, want %v", tc.profile, flag, got, want)
			}
		}
	}
}

// Only the pinned commit is accepted, and the refusal comes before
// anything is cloned or recorded.
func TestSkinTokensPinnedCommit(t *testing.T) {
	p, _ := FindProject(ProjectSkinTokens)
	for ref, ok := range map[string]bool{
		"": true, "latest": true, "43aac7b": true, "43aac7b0": true, skinTokensCommit: true,
		"43aac7": false, "main": false, "v0.1.0": false, "origin/main": false,
		"37b2828": false, skinTokensCommit + "0": false,
		"37b2828a1c5f4d3e2b1a0f9e8d7c6b5a49382716": false,
	} {
		if err := p.checkRef(ref); (err == nil) != ok {
			t.Errorf("checkRef(%q) = %v, want accepted = %v", ref, err, ok)
		}
	}
	if ref, err := p.latestRef(context.Background(), ""); err != nil || ref != skinTokensCommit {
		t.Errorf("latest = %q, %v", ref, err)
	}
	if refs, err := p.listRefs(context.Background(), ""); err != nil || len(refs) != 0 {
		t.Errorf("refs = %v, %v; want none", refs, err)
	}

	b := NewBuilder(t.TempDir())
	_, err := b.BuildProject(context.Background(), ProjectSkinTokens, "cuda", "main", "", false, nil, "", "")
	if want := "skin-tokens.cpp is built at commit 43aac7b only, because toolchest adds its own patch to it"; err == nil || err.Error() != want {
		t.Errorf("main: %v, want %q", err, want)
	}
	if got := b.ListAll(); len(got) != 0 {
		t.Errorf("a refused build left records: %+v", got)
	}
}

// The patch toolchest ships is whole: git can read it, and it changes the
// three files it should.
func TestSkinTokensPatchIsWhole(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	cmd := exec.Command("git", "apply", "--numstat", "-")
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader(skinTokensPatch)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git apply --numstat: %v\n%s", err, out)
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		files = append(files, line[strings.LastIndex(line, "\t")+1:])
	}
	if want := []string{"CMakeLists.txt", "src/backend.cpp", "src/cli.cpp"}; !slices.Equal(files, want) {
		t.Errorf("the patch changes %v, want %v", files, want)
	}
}

// skinTokensCMake is a fake cmake that keeps what it found in the patched
// file, one line per build.
func skinTokensCMake(seen string) string {
	return "#!/bin/sh\ncat ../f >> '" + seen + "'\n"
}

// skinTokensNinja is a fake ninja that lays out a skin-tokens.cpp build:
// the program and the backends in bin/, the engine's library at the top,
// and ggml's own libraries in ggml/src/.
const skinTokensNinja = `#!/bin/sh
mkdir -p bin ggml/src
printf 'cli' > bin/skintokens-cli
printf 'lib' > bin/libggml-cuda.so
printf 'lib' > libskintokens.so.0.1.0
printf 'lib' > ggml/src/libggml-base.so.0.16.0
ln -s libggml-base.so.0.16.0 ggml/src/libggml-base.so.0
ln -s libggml-base.so.0 ggml/src/libggml-base.so
printf 'text' > ggml/src/cmake_install.cmake
`

// skinTokensFixture makes a local repository the skin-tokens.cpp project:
// one file, "f", with the line "upstream", and a patch that changes the
// line to "patched". Fake cmake and ninja are first on PATH. It returns
// the data directory and the fake programs' folder.
func skinTokensFixture(t *testing.T, cmake string) (dataDir, bin string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dataDir = t.TempDir()
	src := filepath.Join(dataDir, "skin-tokens.cpp")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", src, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(src, "f"), []byte("upstream\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "f")
	git("commit", "-q", "-m", "one")

	origCommit, origPatch := skinTokensCommit, skinTokensPatch
	t.Cleanup(func() { skinTokensCommit, skinTokensPatch = origCommit, origPatch })
	skinTokensCommit = git("rev-parse", "HEAD")
	skinTokensPatch = "--- a/f\n+++ b/f\n@@ -1 +1 @@\n-upstream\n+patched\n"

	bin = t.TempDir()
	for name, body := range map[string]string{"cmake": cmake, "ninja": skinTokensNinja} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dataDir, bin
}

// Each build of the project compiles the patched source, also on a
// checkout an earlier build has patched already. Every way to name the
// commit gives the same build ID, and the record keeps upstream's commit.
func TestSkinTokensBuildAppliesThePatch(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen")
	dataDir, _ := skinTokensFixture(t, skinTokensCMake(seen))
	b := NewBuilder(dataDir)
	wantID := "skintokens-" + skinTokensCommit[:7] + "-cuda"
	want := ""
	for _, ref := range []string{"", "latest", skinTokensCommit[:7], skinTokensCommit[:8], skinTokensCommit} {
		var res *BuildResult
		// The claim on the checkout ends just after the build's last log
		// line, so the next start may have to wait for it.
		testutil.Eventually(t, func() bool {
			var err error
			res, err = b.BuildProject(context.Background(), ProjectSkinTokens, "cuda", ref, "", true, nil, "", "")
			var busy *CheckoutBusyError
			if err != nil && !errors.As(err, &busy) {
				t.Fatalf("ref %q: %v", ref, err)
			}
			return err == nil
		}, "ref %q: the checkout stayed claimed", ref)
		if res.ID != wantID {
			t.Errorf("ref %q: build ID = %q, want %q", ref, res.ID, wantID)
		}
		got := covWaitForBuild(t, b, res.ID)
		if got.Status != BuildStatusSuccess || got.GitSHA != skinTokensCommit || got.GitRef != skinTokensCommit {
			t.Errorf("ref %q: build = %+v; log: %v", ref, got, covBuildLog(b, res.ID))
		}
		if !slices.Contains(covBuildLog(b, res.ID), "==> Applying toolchest's patch") {
			t.Errorf("ref %q: the log does not say that the patch was applied: %v", ref, covBuildLog(b, res.ID))
		}
		want += "patched\n"
		if data, _ := os.ReadFile(seen); string(data) != want {
			t.Errorf("ref %q: cmake saw %q, want %q", ref, data, want)
		}
	}
	if got := b.ListAll(); len(got) != 1 {
		t.Errorf("%d build records, want 1", len(got))
	}

	// ggml's libraries come from ggml/src, and their symlinks stay
	// symlinks.
	outDir := filepath.Join(dataDir, "builds", wantID)
	wantFiles := []string{
		"libggml-base.so", "libggml-base.so.0", "libggml-base.so.0.16.0",
		"libggml-cuda.so", "libskintokens.so.0.1.0", "skintokens-cli",
	}
	if got := listDir(t, outDir); !slices.Equal(got, wantFiles) {
		t.Errorf("installed %v, want %v", got, wantFiles)
	}
	for link, target := range map[string]string{"libggml-base.so": "libggml-base.so.0", "libggml-base.so.0": "libggml-base.so.0.16.0"} {
		if got, err := os.Readlink(filepath.Join(outDir, link)); err != nil || got != target {
			t.Errorf("%s: link = %q, %v; want a symlink to %s", link, got, err, target)
		}
	}
}

// A patch that does not fit stops the build before cmake, leaves no
// record, and does not block the next build.
func TestSkinTokensPatchThatDoesNotFit(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen")
	dataDir, _ := skinTokensFixture(t, skinTokensCMake(seen))
	fits := skinTokensPatch
	skinTokensPatch = strings.Replace(fits, "-upstream", "-something else", 1)
	b := NewBuilder(dataDir)
	_, err := b.BuildProject(context.Background(), ProjectSkinTokens, "cuda", "", "", false, nil, "", "")
	if err == nil || !strings.Contains(err.Error(), "toolchest's patch for skin-tokens.cpp does not apply") {
		t.Errorf("err = %v, want one that names the patch", err)
	}
	if _, err := os.Stat(seen); !os.IsNotExist(err) {
		t.Errorf("cmake ran on a source without the patch: %v", err)
	}
	if got := b.ListAll(); len(got) != 0 {
		t.Errorf("records = %+v, want none", got)
	}

	skinTokensPatch = fits
	res, err := b.BuildProject(context.Background(), ProjectSkinTokens, "cuda", "", "", false, nil, "", "")
	if err != nil {
		t.Fatalf("the next build: %v", err)
	}
	covWaitForBuild(t, b, res.ID)
}

// gate is a shell fragment that says it waits (gate.waiting), then waits
// until the file gate exists.
func gate(path string) string {
	return "touch '" + path + ".waiting'\nwhile [ ! -e '" + path + "' ]; do sleep 0.01; done\n"
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// The builds of a project with a patch share one checkout, so a second
// one is refused while the first compiles, and while it is still at its
// fetch and has no record yet. It works again after the first has ended,
// in both ways. Another project's build is not held up.
func TestSkinTokensBuildsOneAtATime(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	start := func(b *Builder, profile string) (*BuildResult, error) {
		return b.BuildProject(context.Background(), ProjectSkinTokens, profile, "", "", false, nil, "", "")
	}
	refused := func(b *Builder, when string) {
		t.Helper()
		before := len(b.ListAll())
		_, err := start(b, "metal")
		var busy *CheckoutBusyError
		if !errors.As(err, &busy) || err.Error() != "skin-tokens.cpp is being built; wait for that build to end" {
			t.Errorf("a second build %s: %v, want a refusal", when, err)
		}
		if got := len(b.ListAll()); got != before {
			t.Errorf("a refused build %s left a record", when)
		}
	}
	worksAgain := func(b *Builder, when string) {
		t.Helper()
		var res *BuildResult
		testutil.Eventually(t, func() bool {
			var err error
			res, err = start(b, "metal")
			return err == nil
		}, "no build possible %s", when)
		covWaitForBuild(t, b, res.ID)
	}

	t.Run("while the first compiles", func(t *testing.T) {
		open := filepath.Join(t.TempDir(), "open")
		dataDir, _ := skinTokensFixture(t, "#!/bin/sh\n"+gate(open))
		b := NewBuilder(dataDir)
		first, err := start(b, "cuda")
		if err != nil {
			t.Fatal(err)
		}
		testutil.Eventually(t, func() bool { return exists(open + ".waiting") }, "cmake did not start")
		refused(b, "while the first compiles")
		for _, p := range projects() {
			if p.ID != ProjectSkinTokens {
				if release, err := b.claimCheckout(p); err != nil {
					t.Errorf("%s is held up: %v", p.ID, err)
				} else {
					release()
				}
			}
		}
		if err := os.WriteFile(open, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		covWaitForBuild(t, b, first.ID)
		worksAgain(b, "after the first ended")
	})

	t.Run("while the first fetches", func(t *testing.T) {
		open := filepath.Join(t.TempDir(), "open")
		dataDir, bin := skinTokensFixture(t, "#!/bin/sh\n")
		// The first fetch waits and then fails; later ones work.
		fake := "#!/bin/sh\nif [ \"$1\" = fetch ] && [ ! -e '" + open + "' ]; then\n" + gate(open) + "exit 1\nfi\nexec '" + realGit + "' \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(fake), 0o755); err != nil {
			t.Fatal(err)
		}
		b := NewBuilder(dataDir)
		failed := make(chan error, 1)
		go func() {
			_, err := start(b, "cuda")
			failed <- err
		}()
		testutil.Eventually(t, func() bool { return exists(open + ".waiting") }, "the fetch did not start")
		refused(b, "while the first fetches")
		if err := os.WriteFile(open, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := <-failed; err == nil || !strings.Contains(err.Error(), "repo setup") {
			t.Errorf("the first build: %v, want its fetch to fail", err)
		}
		worksAgain(b, "after the first failed at its fetch")
	})
}
