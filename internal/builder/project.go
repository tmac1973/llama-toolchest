package builder

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/forks"
)

// Project IDs. Each curated fork is a project too, with the fork's ID
// (internal/forks).
const (
	ProjectLlamaCpp   = "llama.cpp"
	ProjectSDCpp      = "stable-diffusion.cpp"
	ProjectAceStep    = "acestep.cpp"
	ProjectAudioCpp   = "audio.cpp"
	ProjectTrellis    = "trellis.cpp"
	ProjectSkinTokens = "skin-tokens.cpp"
)

// ForkKind is the Kind of a curated fork's project. Its builds run as
// fork instances, never as the router's build or a generation backend.
const ForkKind = "fork"

// BinarySpec names a program a build installs and where to find it in the
// cmake build directory.
type BinarySpec struct {
	Name       string
	Candidates []string // relative to the cmake build directory
}

// ExtraFiles are files from the checkout that a build keeps next to its
// programs: the shared checkout moves to another commit on the next
// build, so a build that needs them later must have its own copy. Src is
// a folder in the checkout, Glob picks its files, and Dst is the folder
// in the build's directory they go to.
type ExtraFiles struct {
	Src, Dst, Glob string
}

// Project describes a ggml-based source tree the builder can build: where
// it comes from, how a build profile maps to its cmake options, which
// programs a build must produce, and how its release tags look.
type Project struct {
	ID string
	// Kind is the generation backend kind ("sd", "trellis") the project's
	// builds run as; empty for llama.cpp. A plain string, so this package
	// does not import internal/generation.
	Kind string
	Repo string
	// CloneDir is the clone's directory under the data dir.
	CloneDir   string
	Submodules bool
	// IDPrefix starts the build IDs of this project ("" for llama.cpp, so
	// existing IDs keep their form).
	IDPrefix string
	// BaseCMakeArgs are passed to every build of the project.
	BaseCMakeArgs []string
	// Backends lists the profile backends the project can be built for;
	// nil means all of them.
	Backends []string
	Required BinarySpec
	Optional []BinarySpec
	// Extras are checkout files each build keeps a copy of.
	Extras []ExtraFiles
	// ReleaseNotesURL is where the UI links for a ref; "{ref}" is
	// replaced by the ref, and LatestNotesURL is used for "latest".
	ReleaseNotesURL string
	LatestNotesURL  string
	// mapFlags turns profile flags (GGML_*) into the project's own. nil
	// means the project reads the GGML_* flags directly.
	mapFlags func(map[string]string)
	// programsOnly builds only the Required and Optional programs instead
	// of every ninja target (see ninjaTargets).
	programsOnly bool
	// minVersion is the oldest vX.Y.Z tag the project may be built at;
	// empty for any. minVersionWhy says what older versions lack, for the
	// message that refuses one.
	minVersion, minVersionWhy string
	// pinnedRef is the only commit the project is built at, because
	// toolchest's patch belongs to it; empty for any.
	pinnedRef string
	// patch is the text of toolchest's own patch to the project, applied
	// to the checkout before the build (projectpatch.go); empty for none.
	patch string
	// libDirs are more folders to copy shared libraries from, relative to
	// the cmake build directory, for a project that leaves some where the
	// install does not look.
	libDirs []string
	// latestRef picks the ref "latest" builds; listRefs lists the release
	// tags offered in the ref picker, newest first.
	latestRef func(ctx context.Context, srcDir string) (string, error)
	listRefs  func(ctx context.Context, srcDir string) ([]string, error)
}

// projects returns the projects the builder knows. A function rather than
// a package var so the llama.cpp repo follows llamaCppRepo, which tests
// point at a local fixture.
func projects() []Project {
	llama := Project{
		ID:            ProjectLlamaCpp,
		Repo:          llamaCppRepo,
		CloneDir:      "llama.cpp",
		BaseCMakeArgs: []string{"-DLLAMA_BUILD_TESTS=OFF", "-DLLAMA_BUILD_EXAMPLES=OFF", "-DLLAMA_BUILD_SERVER=ON"},
		Required: BinarySpec{"llama-server", []string{
			filepath.Join("bin", "llama-server"), filepath.Join("bin", "server"),
		}},
		Optional: []BinarySpec{
			{"llama-bench", []string{filepath.Join("bin", "llama-bench"), filepath.Join("bin", "bench")}},
			{"llama-perplexity", llamaPerplexityCandidates("")},
		},
		ReleaseNotesURL: "https://github.com/ggml-org/llama.cpp/releases/tag/{ref}",
		LatestNotesURL:  "https://github.com/ggml-org/llama.cpp/releases/latest",
		latestRef:       llamaLatestRef,
		listRefs:        llamaListRefs,
	}
	// The generation backends build for every GPU backend; there is no
	// CPU build. Metal (Apple Silicon) was tested on an M4 on 2026-11-21.
	gpuOnly := []string{"rocm", "cuda", "vulkan", "metal"}
	sd := Project{
		ID:         ProjectSDCpp,
		Kind:       "sd",
		Repo:       "https://github.com/leejet/stable-diffusion.cpp",
		CloneDir:   "stable-diffusion.cpp",
		Submodules: true,
		IDPrefix:   "sd-",
		// The flags that built sd-server on gfx1201 on 2026-10-24, minus
		// CMAKE_BUILD_WITH_INSTALL_RPATH: it drops the path to the ROCm
		// libraries that a pinned build gets (CMAKE_BUILD_RPATH, see
		// pinCMakeFlags). A build that is not pinned has no such path in
		// sd-server either way: ROCm's own clang links it and searches
		// /opt/rocm/lib by itself, so cmake leaves that directory out. The
		// system loader has to know it then, which both ROCm images see to.
		BaseCMakeArgs: []string{"-DSD_BUILD_EXAMPLES=ON", "-DCMAKE_POSITION_INDEPENDENT_CODE=ON"},
		Backends:      gpuOnly,
		Required:      BinarySpec{"sd-server", []string{filepath.Join("bin", "sd-server")}},
		Optional:      []BinarySpec{{"sd-cli", []string{filepath.Join("bin", "sd-cli")}}},
		// sd-server's recipe files: llama-toolchest reads a build's own
		// copy, so the custom set form and the start check match the
		// sd-server the build made.
		Extras: []ExtraFiles{{Src: filepath.Join("examples", "server", "recipes"), Dst: "recipes", Glob: "*.json"}},
		// sd.cpp tags each master build; there is no "latest" release page.
		ReleaseNotesURL: "https://github.com/leejet/stable-diffusion.cpp/releases/tag/{ref}",
		LatestNotesURL:  "https://github.com/leejet/stable-diffusion.cpp/releases",
		mapFlags:        sdMapFlags,
		latestRef:       sdLatestRef,
		listRefs:        sdListRefs,
	}
	ace := Project{
		ID:         ProjectAceStep,
		Kind:       "ace",
		Repo:       "https://github.com/ServeurpersoCom/acestep.cpp",
		CloneDir:   "acestep.cpp",
		Submodules: true,
		IDPrefix:   "ace-",
		Backends:   gpuOnly,
		mapFlags:   cudaArchsMapFlags,
		Required:   BinarySpec{"ace-server", []string{"ace-server", filepath.Join("bin", "ace-server")}},
		Optional: []BinarySpec{
			{"ace-lm", []string{"ace-lm", filepath.Join("bin", "ace-lm")}},
			{"ace-synth", []string{"ace-synth", filepath.Join("bin", "ace-synth")}},
		},
		// acestep.cpp has no release tags; builds follow its default branch.
		ReleaseNotesURL: "https://github.com/ServeurpersoCom/acestep.cpp/commits/{ref}",
		LatestNotesURL:  "https://github.com/ServeurpersoCom/acestep.cpp/commits",
		latestRef:       defaultBranchRef,
		listRefs:        func(context.Context, string) ([]string, error) { return nil, nil },
	}
	// audio.cpp: one engine for many audio models; toolchest runs its
	// sound-effect models through audiocpp_server. Its CMake reads the
	// GGML_* backend flags a profile sets as the defaults of its own
	// ENGINE_ENABLE_* switches, so no flag mapping is needed beyond the
	// CUDA architectures. The model manager (downloads from the server's
	// web UI) stays off: toolchest downloads the models, and with it off
	// the build does not fetch BoringSSL.
	audiocpp := Project{
		ID:            ProjectAudioCpp,
		Kind:          "audiocpp",
		Repo:          "https://github.com/0xShug0/audio.cpp",
		CloneDir:      "audio.cpp",
		Submodules:    true,
		IDPrefix:      "audiocpp-",
		BaseCMakeArgs: []string{"-DAUDIOCPP_BUILD_NATIVE_MODEL_MANAGER=OFF", "-DENGINE_BUILD_EXAMPLES=OFF"},
		Backends:      gpuOnly,
		mapFlags:      cudaArchsMapFlags,
		Required:      BinarySpec{"audiocpp_server", []string{filepath.Join("bin", "audiocpp_server")}},
		Optional:      []BinarySpec{{"audiocpp_cli", []string{filepath.Join("bin", "audiocpp_cli")}}},
		// The full tree has hundreds of targets (tests, tools, the GGUF
		// converter); the two programs alone build in about half the time
		// (4 instead of 8 minutes on a 5950X, v0.9.8).
		programsOnly:    true,
		ReleaseNotesURL: "https://github.com/0xShug0/audio.cpp/releases/tag/{ref}",
		LatestNotesURL:  "https://github.com/0xShug0/audio.cpp/releases/latest",
		// Release tags are vX.Y.Z; suffixed ones (v0.9.8-mr3-acemusic) are
		// side builds and are left out.
		latestRef: latestVersionTag,
		listRefs:  listVersionTags,
	}
	// trellis.cpp: a picture to a textured 3D model with TRELLIS.2. Its
	// CMake reads the profile's GGML_* backend flags itself and downloads
	// libwebp's source while it configures. Built and run on gfx1201 at
	// v0.9.1 on 2026-12-31, with HIP graphs off as here.
	trellis := Project{
		ID:            ProjectTrellis,
		Kind:          "trellis",
		Repo:          "https://github.com/pwilkin/trellis.cpp",
		CloneDir:      "trellis.cpp",
		Submodules:    true,
		IDPrefix:      "trellis-",
		BaseCMakeArgs: []string{"-DGGML_HIP_GRAPHS=OFF"},
		Backends:      gpuOnly,
		mapFlags:      trellisMapFlags,
		// Its programs go to the top of the build directory, not to bin/.
		Required: BinarySpec{"trellis-server", []string{"trellis-server", filepath.Join("bin", "trellis-server")}},
		Optional: []BinarySpec{{"trellis-cli", []string{"trellis-cli", filepath.Join("bin", "trellis-cli")}}},
		// The full tree adds dozens of tests and mesh tools.
		programsOnly:    true,
		ReleaseNotesURL: "https://github.com/pwilkin/trellis.cpp/releases/tag/{ref}",
		LatestNotesURL:  "https://github.com/pwilkin/trellis.cpp/releases",
		// v0.9.1 is only on the default branch so far (the newest tag is
		// v0.8.1), so "latest" builds that branch until a new enough
		// version is tagged.
		minVersion:    trellisMinVersion,
		minVersionWhy: "older versions ignore the face limit",
		latestRef:     latestTagFrom(trellisMinVersion),
		listRefs:      versionTagsFrom(trellisMinVersion),
	}
	// skin-tokens.cpp: a skeleton and skin weights for a 3D model. It has
	// no server, only a program that rigs one model per run. Built and run
	// on gfx1201 on 2027-01-01 with these flags. Its CMake file knows only
	// the CPU and Vulkan, and hands the other GGML_* backend flags on to
	// its ggml.
	skintokens := Project{
		ID:         ProjectSkinTokens,
		Kind:       "skintokens",
		Repo:       "https://github.com/localai-org/skin-tokens.cpp",
		CloneDir:   "skin-tokens.cpp",
		Submodules: true,
		IDPrefix:   "skintokens-",
		BaseCMakeArgs: []string{
			"-DSKINTOKENS_BUILD_TESTS=OFF", "-DSKINTOKENS_CPU_ALL_VARIANTS=OFF", "-DGGML_HIP_GRAPHS=OFF",
		},
		Backends:     gpuOnly,
		mapFlags:     skinTokensMapFlags,
		Required:     BinarySpec{"skintokens-cli", []string{filepath.Join("bin", "skintokens-cli")}},
		programsOnly: true,
		// libggml and libggml-base; the GPU and CPU backends are in bin/.
		libDirs:         []string{filepath.Join("ggml", "src")},
		ReleaseNotesURL: "https://github.com/localai-org/skin-tokens.cpp/commit/{ref}",
		LatestNotesURL:  "https://github.com/localai-org/skin-tokens.cpp/commits",
		// Upstream tags nothing, and the patch fits one commit only.
		pinnedRef: skinTokensCommit,
		patch:     skinTokensPatch,
		latestRef: func(context.Context, string) (string, error) { return skinTokensCommit, nil },
		listRefs:  func(context.Context, string) ([]string, error) { return nil, nil },
	}
	out := []Project{llama, sd, ace, audiocpp, trellis, skintokens}
	for _, f := range forks.Curated() {
		out = append(out, forkProject(llama, f))
	}
	return out
}

// forkProject is a curated fork's project: built like llama.cpp, from the
// fork's repo. It builds "latest", the fork's default branch, or for a
// fork with ReleaseTags its newest release or one of its releases.
func forkProject(llama Project, f forks.Fork) Project {
	p := Project{
		ID:              f.ID,
		Kind:            ForkKind,
		Repo:            f.Repo,
		CloneDir:        f.ID,
		IDPrefix:        f.ID + "-",
		BaseCMakeArgs:   slices.Clone(llama.BaseCMakeArgs),
		Backends:        slices.Clone(f.Backends),
		Required:        llama.Required,
		Optional:        []BinarySpec{llama.Optional[0]}, // llama-bench; nothing runs perplexity on a fork
		ReleaseNotesURL: f.Repo + "/commit/{ref}",
		LatestNotesURL:  f.Repo + "/commits",
		mapFlags:        cudaArchsMapFlags,
		latestRef:       defaultBranchRef,
		listRefs:        func(context.Context, string) ([]string, error) { return nil, nil },
	}
	p.programsOnly = true
	if f.ReleaseTags {
		p.latestRef = latestVersionTag
		p.listRefs = listVersionTags
		p.LatestNotesURL = f.Repo + "/releases"
	}
	if f.ID == "avalon" {
		// The shared MTP heads take a vocabulary list from the source
		// tree. The checkout moves on the next build, so each build
		// keeps its own copy. An older commit has no lists; that build
		// still succeeds.
		p.Extras = []ExtraFiles{{
			Src:  filepath.Join("data", "draft-vocab"),
			Dst:  "draft-vocab",
			Glob: "*.bin",
		}}
	}
	return p
}

// latestVersionTag is "latest" for a project that releases under vX.Y.Z
// tags: the newest tag, or the default branch while there is none.
func latestVersionTag(ctx context.Context, srcDir string) (string, error) {
	tags, err := listTags(ctx, srcDir, "v")
	if err != nil {
		return "", err
	}
	if len(tags) > 0 {
		return tags[0], nil
	}
	return defaultBranchRef(ctx, srcDir)
}

// listVersionTags lists a project's vX.Y.Z release tags, newest first.
func listVersionTags(ctx context.Context, srcDir string) ([]string, error) {
	return listTags(ctx, srcDir, "v")
}

// trellisMinVersion is the first trellis.cpp version whose server takes
// "faces", the limit on the size of the mesh it returns.
const trellisMinVersion = "v0.9.1"

// versionTagsFrom is listVersionTags for a project that must not be built
// at a version older than min (a vX.Y.Z tag).
func versionTagsFrom(min string) func(context.Context, string) ([]string, error) {
	return func(ctx context.Context, srcDir string) ([]string, error) {
		tags, err := listVersionTags(ctx, srcDir)
		return slices.DeleteFunc(tags, func(t string) bool { return versionTagLess(t, min) }), err
	}
}

// latestTagFrom is latestVersionTag for a project that must not be built
// at a version older than min: the default branch stands in while only
// older versions are tagged.
func latestTagFrom(min string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, srcDir string) (string, error) {
		tags, err := versionTagsFrom(min)(ctx, srcDir)
		if err != nil {
			return "", err
		}
		if len(tags) > 0 {
			return tags[0], nil
		}
		return defaultBranchRef(ctx, srcDir)
	}
}

// versionTagLess compares two vX.Y.Z tags.
func versionTagLess(a, b string) bool {
	return versionLess(strings.TrimPrefix(a, "v"), strings.TrimPrefix(b, "v"))
}

// checkRef refuses a ref the project must not be built at. The ref picker
// does not offer one, but the API takes any ref.
//
// A project with a pinnedRef takes that commit, in full or shortened to 7
// or more characters, "latest" or no ref. Any other project refuses a
// version tag older than its minVersion. A branch or a commit passes: only
// a tag says which version it is. git also takes a tag's longer names,
// tags/v0.8.1 and refs/tags/v0.8.1.
func (p Project) checkRef(ref string) error {
	if p.pinnedRef != "" {
		if ref == "" || ref == "latest" || len(ref) >= 7 && strings.HasPrefix(p.pinnedRef, ref) {
			return nil
		}
		return fmt.Errorf("%s is built at commit %s only, because toolchest adds its own patch to it", p.ID, p.pinnedRef[:7])
	}
	ref = strings.TrimPrefix(strings.TrimPrefix(ref, "refs/"), "tags/")
	if p.minVersion == "" || !IsVersionTag(ref) || !versionTagLess(ref, p.minVersion) {
		return nil
	}
	return fmt.Errorf("%s builds need %s or newer: %s", p.ID, p.minVersion, p.minVersionWhy)
}

// ninjaTargets lists the ninja targets a build runs; nil builds them all.
// A fork builds only the programs the toolchest installs from it: forks
// add their own tools and benchmarks, and one that does not compile
// (llamAmpere's bench-aif25v3 builds a CUDA header with the C++
// compiler) must not fail the build of llama-server. audio.cpp,
// trellis.cpp and skin-tokens.cpp build only their programs too, to save
// time. llama.cpp keeps building everything, because its target names
// change across versions.
func (p Project) ninjaTargets() []string {
	if !p.programsOnly {
		return nil
	}
	targets := []string{p.Required.Name}
	for _, o := range p.Optional {
		targets = append(targets, o.Name)
	}
	return targets
}

// IsFork reports whether the project is a curated fork.
func (p Project) IsFork() bool { return p.Kind == ForkKind }

// Projects returns every project the builder knows, llama.cpp first.
func Projects() []Project { return projects() }

// ProjectForKind returns the project that builds a generation backend
// kind. Video, upscaler and video upscaler sets ("video", "upscale",
// "vupscale") run
// stable-diffusion.cpp's sd-server, so they use its project.
func ProjectForKind(kind string) (Project, bool) {
	if kind == "video" || kind == "upscale" || kind == "vupscale" {
		kind = "sd"
	}
	for _, p := range projects() {
		if p.Kind != "" && p.Kind != ForkKind && p.Kind == kind {
			return p, true
		}
	}
	return Project{}, false
}

// FindProject returns the project with the given ID. "" means llama.cpp,
// which is what builds recorded before projects existed were.
func FindProject(id string) (Project, bool) {
	if id == "" {
		id = ProjectLlamaCpp
	}
	for _, p := range projects() {
		if p.ID == id {
			return p, true
		}
	}
	return Project{}, false
}

// SupportsBackend reports whether the project can be built for a profile
// backend.
func (p Project) SupportsBackend(backend string) bool {
	return p.Backends == nil || slices.Contains(p.Backends, backend)
}

// NotesURL returns the release-notes link for a ref.
func (p Project) NotesURL(ref string) string {
	if ref == "" || ref == "latest" {
		return p.LatestNotesURL
	}
	return strings.ReplaceAll(p.ReleaseNotesURL, "{ref}", ref)
}

// ProjectID returns the build's project, treating builds from before
// projects existed as llama.cpp.
func (r BuildResult) ProjectID() string {
	if r.Project == "" {
		return ProjectLlamaCpp
	}
	return r.Project
}

// buildIDRef is the ref's part of a build ID. A branch build (a ref like
// "origin/master", which is what "latest" means for a project without
// tags) gets the commit's short SHA, so each new commit on the branch gets
// its own ID instead of a rebuild prompt. Slashes are not valid in an ID.
// A full commit SHA (forks once built pinned commits) is cut to its short
// form.
func buildIDRef(ref, sha string) string {
	if fullSHARE.MatchString(ref) {
		return ref[:7]
	}
	if branch, ok := strings.CutPrefix(ref, "origin/"); ok {
		if len(sha) > 7 {
			sha = sha[:7]
		}
		ref = branch + "-" + sha
	}
	return strings.ReplaceAll(ref, "/", "-")
}

// sdMapFlags adds stable-diffusion.cpp's own backend switches for the
// GGML_* ones a profile sets. The GGML_* flags stay too: sd.cpp passes
// them on to its bundled ggml.
func sdMapFlags(flags map[string]string) {
	for ggml, sd := range map[string]string{
		"GGML_HIP":    "SD_HIPBLAS",
		"GGML_CUDA":   "SD_CUDA",
		"GGML_VULKAN": "SD_VULKAN",
		"GGML_METAL":  "SD_METAL",
	} {
		if flags[ggml] == "ON" {
			flags[sd] = "ON"
		}
	}
	// llama.cpp's own option; sd.cpp has no such switch.
	delete(flags, "LLAMA_OPENSSL")
	if flags["GGML_HIP"] == "ON" {
		delete(flags, noROCmLTOFlag)
	}
}

// trellisMapFlags sets the CUDA architectures, which trellis.cpp would
// otherwise fix to 86 and 120, and drops the options it cannot use.
func trellisMapFlags(flags map[string]string) {
	cudaArchsMapFlags(flags)
	// llama.cpp's own option; trellis.cpp has no such switch.
	delete(flags, "LLAMA_OPENSSL")
	if flags["GGML_HIP"] == "ON" {
		delete(flags, noROCmLTOFlag)
	}
}

// skinTokensMapFlags sets skin-tokens.cpp's own Vulkan switch, which is on
// by default and overwrites GGML_VULKAN, so a ROCm or CUDA build would get
// both backends. It also sets the CUDA architectures and drops the options
// the project cannot use.
func skinTokensMapFlags(flags map[string]string) {
	cudaArchsMapFlags(flags)
	flags["SKINTOKENS_ENABLE_VULKAN"] = "OFF"
	if flags["GGML_VULKAN"] == "ON" {
		flags["SKINTOKENS_ENABLE_VULKAN"] = "ON"
	}
	// llama.cpp's own option; skin-tokens.cpp has no such switch.
	delete(flags, "LLAMA_OPENSSL")
	if flags["GGML_HIP"] == "ON" {
		delete(flags, noROCmLTOFlag)
	}
}

// noROCmLTOFlag is the profile option ROCm builds of stable-diffusion.cpp,
// trellis.cpp and skin-tokens.cpp leave out. ggml is compiled with the system GCC, and
// with LTO its objects are GCC LTO objects. Since about master-1122
// (2026-11-24) sd.cpp links sd-cli and sd-server with ROCm's clang++ and
// lld, which cannot read them, so every ggml symbol was undefined at the
// link ("undefined symbol: ggml_abort"). ROCm's clang++ links
// trellis-server too, so it gets the same treatment, and so does
// skin-tokens.cpp; a build with LTO was not tried with either. An explicit -DGGML_LTO=ON in the extra cmake flags
// still applies.
const noROCmLTOFlag = "GGML_LTO"

// aceSafeCUDAArchs is acestep.cpp's own CUDA architecture list without
// sm_121a. Forks get the same list (see cudaArchsMapFlags). Upstream picks sm_121a whenever CUDA is 12.8 or newer, but
// nvcc only accepts it from CUDA 12.9, so the CUDA 12.8 container image
// failed at cmake with "Unsupported gpu architecture 'compute_121a'".
const aceSafeCUDAArchs = "75-virtual;80-virtual;86-real;89-real;120a-real"

// cudaArchsMapFlags sets the CUDA architectures at the top level of the
// cmake project. acestep.cpp does not follow GGML_NATIVE for them, and
// forks add CUDA tools outside ggml (llamAmpere's tools/aif25v3 and
// others), which cmake refuses with "CUDA_ARCHITECTURES is empty": ggml
// sets the list only inside its own directory. The list is the GPUs
// present when native CPU optimizations are on, as llama.cpp and sd.cpp
// do, otherwise aceSafeCUDAArchs. A value from the build's extra cmake
// flags is applied afterwards and wins.
func cudaArchsMapFlags(flags map[string]string) {
	if flags["GGML_CUDA"] != "ON" {
		return
	}
	if _, set := flags["CMAKE_CUDA_ARCHITECTURES"]; set {
		return
	}
	if flags["GGML_NATIVE"] == "ON" {
		flags["CMAKE_CUDA_ARCHITECTURES"] = "native"
	} else {
		flags["CMAKE_CUDA_ARCHITECTURES"] = aceSafeCUDAArchs
	}
}

// llamaLatestRef is the newest bN nightly tag, the meaning "latest" has
// always had here. Upstream added semver release tags (v0.x.y) in Aug 2026
// alongside the nightlies; those are offered in the ref picker but never
// chosen implicitly. Should upstream ever stop cutting b-tags, the newest
// v-tag is the fallback, then HEAD.
func llamaLatestRef(ctx context.Context, srcDir string) (string, error) {
	for _, family := range []string{"b", "v"} {
		tags, err := listTags(ctx, srcDir, family)
		if err != nil {
			return "", err
		}
		if len(tags) > 0 {
			return tags[0], nil
		}
	}
	return "HEAD", nil
}

// llamaListRefs lists v* release tags first (few, stable), then the b*
// nightlies, each family newest first. The two families are listed
// separately: mixing them in one -v:refname sort would interleave v0.x.y
// between b-numbers meaninglessly.
func llamaListRefs(ctx context.Context, srcDir string) ([]string, error) {
	var refs []string
	for _, family := range []string{"v", "b"} {
		tags, err := listTags(ctx, srcDir, family)
		if err != nil {
			return nil, err
		}
		refs = append(refs, tags...)
	}
	return refs, nil
}

// sdTagRE matches stable-diffusion.cpp's numbered build tags, e.g.
// "master-1000-95ff762". Older tags carry only a hash ("master-ff4fdbb")
// and cannot be ordered, so they are left out.
var sdTagRE = regexp.MustCompile(`^master-([0-9]+)-[0-9a-f]+$`)

// fullSHARE matches a full commit SHA given as a ref.
var fullSHARE = regexp.MustCompile(`^[0-9a-f]{40}$`)

func sdListRefs(ctx context.Context, srcDir string) ([]string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", srcDir, "tag", "-l", "master-*").Output()
	if err != nil {
		return nil, err
	}
	return sortSDTags(strings.Split(string(out), "\n")), nil
}

// sortSDTags keeps the numbered sd.cpp tags and orders them newest first.
func sortSDTags(lines []string) []string {
	type tag struct {
		name string
		n    int
	}
	var tags []tag
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if m := sdTagRE.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[1])
			tags = append(tags, tag{l, n})
		}
	}
	slices.SortStableFunc(tags, func(a, b tag) int { return b.n - a.n })
	names := make([]string, len(tags))
	for i, t := range tags {
		names[i] = t.name
	}
	return names
}

func sdLatestRef(ctx context.Context, srcDir string) (string, error) {
	tags, err := sdListRefs(ctx, srcDir)
	if err != nil {
		return "", err
	}
	if len(tags) > 0 {
		return tags[0], nil
	}
	return defaultBranchRef(ctx, srcDir)
}

// defaultBranchRef is the tip of the remote's default branch, for projects
// without release tags.
func defaultBranchRef(ctx context.Context, srcDir string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", srcDir, "rev-parse", "--abbrev-ref", "origin/HEAD").Output()
	if err == nil {
		if ref := strings.TrimSpace(string(out)); ref != "" && ref != "origin/HEAD" {
			return ref, nil
		}
	}
	return "origin/master", nil
}

// llamaOnlyOptions are profile options that do nothing for the generation
// projects, although their bundled ggml may define them. Checked against
// sd.cpp master-1006 and acestep.cpp de858d8 on 2026-10-25, and against
// trellis.cpp v0.9.1 on 2026-12-31:
//   - GGML_CUDA_FA_ALL_QUANTS: kernels for quantized LLM KV caches, which
//     none of them has.
//   - GGML_HIP_RCCL, GGML_CUDA_NO_PEER_COPY: for one model split across
//     several GPUs; a generation instance runs on one GPU.
//   - GGML_HIP_ROCWMMA_FATTN: not defined by any of these projects' ggml.
var llamaOnlyOptions = []string{
	"GGML_CUDA_FA_ALL_QUANTS",
	"GGML_HIP_RCCL",
	"GGML_CUDA_NO_PEER_COPY",
	"GGML_HIP_ROCWMMA_FATTN",
}

// ProjectOptions returns the toggleable build options for a project and
// profile: for llama.cpp the profile's options; for the other projects the
// ones their bundled ggml uses (no LLAMA_* options and none of
// llamaOnlyOptions), plus each project's extras.
func ProjectOptions(project, profile string) []BuildOption {
	opts := ProfileOptions(profile)
	// A curated fork is llama.cpp underneath and takes all its options.
	if p, ok := FindProject(project); ok && (p.ID == ProjectLlamaCpp || p.IsFork()) {
		return opts
	}
	opts = slices.DeleteFunc(opts, func(o BuildOption) bool {
		return strings.HasPrefix(o.Flag, "LLAMA_") || slices.Contains(llamaOnlyOptions, o.Flag)
	})
	if profile == "rocm" && (project == ProjectSDCpp || project == ProjectTrellis || project == ProjectSkinTokens) {
		opts = slices.DeleteFunc(opts, func(o BuildOption) bool { return o.Flag == noROCmLTOFlag })
	}
	// skin-tokens.cpp's CMake file always turns GGML_NATIVE off. Only a
	// CUDA build still uses the option, for its GPU architectures
	// (cudaArchsMapFlags).
	if project == ProjectSkinTokens && profile != "cuda" {
		opts = slices.DeleteFunc(opts, func(o BuildOption) bool { return o.Flag == "GGML_NATIVE" })
	}
	// CUDA graphs keep the profile's default (on) for stable-diffusion.cpp
	// too, although its own build leaves them off (its ggml labels them
	// "llama.cpp only"): built without them, sd-server crashes in the Wan
	// VAE decode on RTX A4000s with an illegal memory access in CONCAT.
	if project == ProjectSDCpp {
		_, err := exec.LookPath("pnpm")
		opts = append(opts, BuildOption{
			Flag:        sdFrontendFlag,
			Label:       "Built-in web UI (needs pnpm)",
			Description: "Builds the sd-server web page for images in a browser. Needs pnpm. Without it, sd-server still serves the API.",
			Default:     err == nil,
			OffValue:    "OFF",
		})
	}
	return opts
}

// sdFrontendFlag is stable-diffusion.cpp's switch for building sd-server's
// web UI with pnpm. It defaults to ON upstream and is skipped silently
// when pnpm is missing, so the build turns it OFF explicitly then.
const sdFrontendFlag = "SD_SERVER_BUILD_FRONTEND"

// MapFlags applies the project's own cmake switches for the profile flags
// in place, exactly as a build does. Exposed for the flag preview.
func (p Project) MapFlags(flags map[string]string) {
	if p.mapFlags != nil {
		p.mapFlags(flags)
	}
}
