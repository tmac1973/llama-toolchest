package builder

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/broadcast"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/patchsets"
	"github.com/tmac1973/llama-toolchest/internal/readonly"
	"github.com/tmac1973/llama-toolchest/internal/redact"
)

// llamaCppRepo is the upstream clone source. A var, not a const, so
// tests can point ensureRepo at a local fixture remote instead of the
// network.
var llamaCppRepo = "https://github.com/ggml-org/llama.cpp"

const (
	// refsFetchTimeout bounds the ref-refresh fetch so a slow or
	// unreachable remote can't hang the UI request. It is generous
	// because repoComplete guarantees the fetch it bounds is
	// incremental — a user who hasn't built in months still has months
	// of upstream commits to pull.
	refsFetchTimeout = 2 * time.Minute

	// tempPackMaxAge is how long an abandoned temp pack must sit
	// untouched before pruneTempPacks will remove it — comfortably
	// longer than any fetch we start, so a concurrent build's
	// in-progress fetch is never robbed of the pack it is writing.
	tempPackMaxAge = time.Hour

	// Build statuses.
	BuildStatusBuilding = "building"
	BuildStatusSuccess  = "success"
	BuildStatusFailed   = "failed"
)

// BuildResult records the outcome of a build.
type BuildResult struct {
	ID         string            `json:"id"`
	Tag        string            `json:"tag,omitempty"`
	Profile    string            `json:"profile"`
	GitSHA     string            `json:"git_sha"`
	GitRef     string            `json:"git_ref"`
	Status     string            `json:"status"` // BuildStatusBuilding, BuildStatusSuccess, BuildStatusFailed
	BinaryPath string            `json:"binary_path"`
	CMakeFlags map[string]string `json:"cmake_flags,omitempty"`
	StartedAt  time.Time         `json:"started_at"`
	FinishedAt time.Time         `json:"finished_at,omitempty"`
	Error      string            `json:"error,omitempty"`
	// BuiltAgainst is the GPU toolchain this build was compiled against,
	// as "<backend> <version>" — e.g. "rocm 10.0.0", read from the ROCm
	// release version file rather than from hipconfig, whose number is
	// HIP's own and reads as 7.x even on ROCm 10 (see buildenv.go).
	//
	// A llama-server linked against one ROCm line does not run under
	// another, and the build directory outlives the container image, so
	// this is what lets the Builds page say which builds need rebuilding.
	// Empty on builds from before the field existed, and on backends with
	// no version to read; empty means unknown and is never reported as a
	// mismatch.
	BuiltAgainst string `json:"built_against,omitempty"`
	// CommitCount is `git rev-list --count HEAD` of the built checkout.
	// llama.cpp's bN nightly tags ARE the master commit count, so this
	// number ranks builds of ANY ref — semver release tags (v0.x.y,
	// introduced upstream Aug 2026), branches, bare SHAs — on the same
	// scale as b-tags. Zero on builds from before the field existed;
	// those fall back to parsing the b-number out of GitRef.
	CommitCount int `json:"commit_count,omitempty"`
	// Archs lists the model architectures (GGUF general.architecture
	// names) this build's llama.cpp can load, read from its source. Empty
	// when not known: a build from before the field existed whose commit
	// is gone, or a source layout ParseArchNames does not recognize.
	Archs []string `json:"archs,omitempty"`
	// NoTensorSplitArchs lists the architectures this build refuses to
	// load with --split-mode tensor (llm_arch_supports_sm_tensor), by
	// their GGUF names. Empty when not known, as for Archs.
	NoTensorSplitArchs []string `json:"no_tensor_split_archs,omitempty"`
	// Project is the source tree built (see Project); empty on builds
	// from before projects existed, which were all llama.cpp.
	Project string `json:"project,omitempty"`
	// PatchSet is the curated patch set (internal/patchsets) applied to
	// the source, PatchRelease its release tag and PatchBase the upstream
	// commit the patches applied to. GitSHA is then the patched HEAD, and
	// CommitCount the base's count, so the build ranks and gets launch
	// options as upstream at its base. All empty on an unpatched build.
	PatchSet     string `json:"patch_set,omitempty"`
	PatchRelease string `json:"patch_release,omitempty"`
	PatchBase    string `json:"patch_base,omitempty"`
	// HasWebUI is true when the build's server program carries its own
	// web page (sd-server built with its frontend, ace-server always).
	HasWebUI bool `json:"has_web_ui,omitempty"`
}

const buildLogHistorySize = 2000

// Builder orchestrates llama.cpp builds.
type Builder struct {
	dataDir string

	// OnChange is called, in its own goroutine, after a build finishes
	// (well or not) or is deleted. May be nil. Set it before the first
	// build starts.
	OnChange func()

	mu     sync.Mutex
	builds []BuildResult
	logChs map[string]chan string
	runs   map[string]*buildRun // build ID → the build while it runs
	// patched holds the IDs of the projects with a patch of their own
	// while one of their builds prepares or runs (claimCheckout).
	patched map[string]bool

	// Log history and broadcasting per build
	logMu       sync.Mutex
	logBcasts   map[string]*broadcast.Broadcaster[string] // build ID → log stream
	lastBuildID string                                    // most recent build ID

	// starts holds the fetch and checkout lines of build starts by start
	// token, from before the build has an ID (start_log.go).
	starts startLogs

	refsMu        sync.Mutex
	cachedRefs    map[string][]string // project ID → release tags
	cachedAnchors map[string]int      // llama.cpp release tag → its nightly b-number

	// Saved build-flag presets (see flag_presets.go), loaded lazily.
	fpMu        sync.Mutex
	fpLoaded    bool
	flagPresets []FlagPreset
	fpReadOnly  string // why build-flag-presets.json is not saved, or ""

	// buildsReadOnly says why builds.json is not saved, or "". Set once by
	// loadBuilds; read-only after that.
	buildsReadOnly string
}

// NewBuilder creates a Builder and loads persisted build state.
func NewBuilder(dataDir string) *Builder {
	b := &Builder{
		dataDir:   dataDir,
		logChs:    make(map[string]chan string),
		runs:      make(map[string]*buildRun),
		patched:   make(map[string]bool),
		logBcasts: make(map[string]*broadcast.Broadcaster[string]),
	}
	b.loadBuilds()
	return b
}

// List returns the llama.cpp builds: everything that runs the router,
// benchmarks and evaluations. Builds of the generation backends are left
// out so none of those can pick one up; see ListAll and ListProject.
func (b *Builder) List() []BuildResult {
	return b.ListProject(ProjectLlamaCpp)
}

// ListProject returns the builds of one project.
func (b *Builder) ListProject(project string) []BuildResult {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []BuildResult
	for _, br := range b.builds {
		if br.ProjectID() == project {
			out = append(out, br)
		}
	}
	return out
}

// ListAll returns the builds of every project, for the Builds page.
func (b *Builder) ListAll() []BuildResult {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]BuildResult, len(b.builds))
	copy(out, b.builds)
	return out
}

// Find returns a copy of the build with the given ID, or false if unknown.
func (b *Builder) Find(id string) (*BuildResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, br := range b.builds {
		if br.ID == id {
			out := br
			return &out, true
		}
	}
	return nil, false
}

// LatestSuccessfulBuild returns the successful build of the newest
// upstream code: highest buildRank (upstream commit count) first, with
// unrankable builds below ranked ones and ordered by newest StartedAt.
// Returns nil if no successful build exists.
// SuccessfulBuildsRanked returns every successful build, newest first on
// llama.cpp's own version scale (see buildRank), falling back to build time for
// refs that cannot be placed on it.
//
// Exposed as a list, not just its head, because the caller sometimes needs to
// look past the newest one — the router skips builds that cannot run in the
// current container image, and it needs the same ordering to do that rather
// than a second copy of this ranking.
func (b *Builder) SuccessfulBuildsRanked() []BuildResult {
	return b.SuccessfulBuildsRankedFor(ProjectLlamaCpp)
}

// SuccessfulBuildsRankedFor is SuccessfulBuildsRanked for any project.
// Every project ranks by its own commit count.
func (b *Builder) SuccessfulBuildsRankedFor(project string) []BuildResult {
	b.mu.Lock()
	defer b.mu.Unlock()

	var ok []BuildResult
	for _, br := range b.builds {
		if br.Status == BuildStatusSuccess && br.ProjectID() == project {
			ok = append(ok, br)
		}
	}
	sort.SliceStable(ok, func(i, j int) bool {
		ni, oki := buildRank(ok[i])
		nj, okj := buildRank(ok[j])
		switch {
		case oki && okj:
			if ni != nj {
				return ni > nj
			}
		case oki && !okj:
			return true
		case !oki && okj:
			return false
		}
		return ok[i].StartedAt.After(ok[j].StartedAt)
	})
	return ok
}

func (b *Builder) LatestSuccessfulBuild() *BuildResult {
	ranked := b.SuccessfulBuildsRanked()
	if len(ranked) == 0 {
		return nil
	}
	res := ranked[0]
	return &res
}

// Rank places the build on llama.cpp's own version scale — the N of the
// bN release tag it matches — and reports whether that is known. See
// buildRank.
func (r BuildResult) Rank() (int, bool) { return buildRank(r) }

// buildRank places a build on llama.cpp's own version scale: the master
// commit count. Recorded directly on newer builds; recovered from the
// bN tag (whose N is that same count) on builds from before CommitCount
// existed. A legacy build of a branch or bare SHA has neither and is
// unrankable — (0, false).
func buildRank(r BuildResult) (int, bool) {
	if r.CommitCount > 0 {
		return r.CommitCount, true
	}
	return refTagNumber(r.GitRef)
}

// refTagNumber extracts N from refs shaped like "bN" (llama.cpp's release
// tag format). Returns (0, false) for non-matching refs.
func refTagNumber(ref string) (int, bool) {
	if len(ref) < 2 || ref[0] != 'b' {
		return 0, false
	}
	n, err := strconv.Atoi(ref[1:])
	if err != nil {
		return 0, false
	}
	return n, true
}

// LogChannel returns the log channel for a build in progress.
func (b *Builder) LogChannel(buildID string) (<-chan string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch, ok := b.logChs[buildID]
	return ch, ok
}

// logBcast returns the log broadcaster for a build, or nil if the build has
// no logs this process run.
func (b *Builder) logBcast(buildID string) *broadcast.Broadcaster[string] {
	b.logMu.Lock()
	defer b.logMu.Unlock()
	return b.logBcasts[buildID]
}

// SubscribeLogs returns a channel that receives log lines for a build,
// starting with any existing history. Returns nil if the build has no logs.
func (b *Builder) SubscribeLogs(buildID string) chan string {
	bc := b.logBcast(buildID)
	if bc == nil {
		return nil
	}
	return bc.Subscribe()
}

// UnsubscribeLogs removes a log subscriber.
func (b *Builder) UnsubscribeLogs(buildID string, ch chan string) {
	if bc := b.logBcast(buildID); bc != nil {
		bc.Unsubscribe(ch)
	}
}

// broadcastLog stores a log line and sends it to all subscribers.
func (b *Builder) broadcastLog(buildID, line string) {
	if bc := b.logBcast(buildID); bc != nil {
		bc.Broadcast(line)
	}
}

// LastBuildID returns the most recently started build ID.
func (b *Builder) LastBuildID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastBuildID
}

// BuildStatus returns the status of a build by ID.
func (b *Builder) BuildStatus(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, build := range b.builds {
		if build.ID == id {
			return build.Status
		}
	}
	return ""
}

// DuplicateBuildError is returned when a build with the same ref+profile already exists.
type DuplicateBuildError struct {
	ID string
}

func (e *DuplicateBuildError) Error() string {
	return fmt.Sprintf("build %s already exists", e.ID)
}

// Build runs the full build pipeline asynchronously.
// It returns the initial BuildResult immediately; logs stream via LogChannel.
// If force is true, an existing build with the same ID will be replaced.
// tag is an optional user-supplied label; when non-empty it becomes part of
// the build ID so multiple builds of the same ref+profile can coexist.
// optionOverrides allows toggling profile-specific cmake flags.
// extraCMake allows passing additional raw cmake flags.
// rocmRoot picks the ROCm install a rocm build uses, by its Root, when the
// machine has more than one; "" means the newest (see ChooseROCm).
func (b *Builder) Build(ctx context.Context, profile string, gitRef string, tag string, force bool, optionOverrides map[string]bool, extraCMake string, rocmRoot string) (*BuildResult, error) {
	return b.BuildProject(ctx, ProjectLlamaCpp, profile, gitRef, tag, force, optionOverrides, extraCMake, rocmRoot)
}

// BuildProject is Build for any project (see Projects).
func (b *Builder) BuildProject(ctx context.Context, project, profile string, gitRef string, tag string, force bool, optionOverrides map[string]bool, extraCMake string, rocmRoot string) (*BuildResult, error) {
	return b.buildProject(ctx, project, profile, gitRef, tag, force, optionOverrides, extraCMake, rocmRoot, nil)
}

// BuildPatched is Build with a curated patch set applied: llama.cpp at the
// release's upstream base, with the release's patches on top (see
// applyPatchSet). The build ranks and gets launch options as upstream at
// that base.
func (b *Builder) BuildPatched(ctx context.Context, spec PatchSpec, profile string, tag string, force bool, optionOverrides map[string]bool, extraCMake string, rocmRoot string) (*BuildResult, error) {
	return b.buildProject(ctx, ProjectLlamaCpp, profile, "", tag, force, optionOverrides, extraCMake, rocmRoot, &spec)
}

func (b *Builder) buildProject(ctx context.Context, project, profile string, gitRef string, tag string, force bool, optionOverrides map[string]bool, extraCMake string, rocmRoot string, patch *PatchSpec) (*BuildResult, error) {
	slog.Info("build requested", "project", project, "profile", profile, "git_ref", gitRef, "tag", tag, "force", force, "rocm_root", rocmRoot)

	proj, ok := FindProject(project)
	if !ok {
		return nil, fmt.Errorf("unknown project: %s", project)
	}
	prof, ok := FindProfile(profile)
	if !ok {
		return nil, fmt.Errorf("unknown profile: %s", profile)
	}
	if !proj.SupportsBackend(prof.Backend) {
		return nil, fmt.Errorf("%s can only be built with the %s profiles", proj.ID, strings.Join(proj.Backends, ", "))
	}
	if err := proj.checkRef(gitRef); err != nil {
		return nil, err
	}
	// Every form checkRef lets through means the one commit. In full it
	// gives one build ID; "43aac7b0" would give a second one.
	if proj.pinnedRef != "" {
		gitRef = proj.pinnedRef
	}
	var set patchsets.PatchSet
	if patch != nil {
		var err error
		if set, err = checkPatchSpec(*patch, proj, prof); err != nil {
			return nil, err
		}
	}

	if err := CheckBuildTools(); err != nil {
		return nil, err
	}

	if prof.Backend == "vulkan" && RunningInContainer() {
		if proj.ID == ProjectLlamaCpp {
			return nil, errors.New("vulkan builds are only supported in host mode, not inside containers")
		}
		return nil, fmt.Errorf("vulkan builds of %s are only supported in host mode, not inside containers", proj.ID)
	}

	tag = strings.ToLower(strings.TrimSpace(tag))
	if tag != "" && !validTagRE.MatchString(tag) {
		return nil, fmt.Errorf("invalid tag %q: only lowercase letters, digits, and hyphens are allowed", tag)
	}

	// Apply option overrides (or defaults) to the profile's cmake flags,
	// using the same resolution as the API's flag preview.
	ApplyOptionOverrides(prof.CMakeFlags, ProjectOptions(proj.ID, profile), optionOverrides)
	proj.MapFlags(prof.CMakeFlags)

	// Parse extra cmake flags (e.g. "-DFOO=BAR -DBAZ=ON")
	if extraCMake != "" {
		for _, flag := range strings.Fields(extraCMake) {
			flag = strings.TrimPrefix(flag, "-D")
			if parts := strings.SplitN(flag, "=", 2); len(parts) == 2 {
				prof.CMakeFlags[parts[0]] = parts[1]
			}
		}
	}

	if gitRef == "" {
		gitRef = "latest"
	}

	stamp := BuildEnvStamp(prof.Backend)
	var pin *rocmPin
	if prof.Backend == "rocm" {
		inst, pinned, err := ChooseROCm(DetectROCmInstalls(), rocmRoot, HipconfigUsable())
		if err != nil {
			return nil, err
		}
		if inst != nil {
			stamp = ROCmStamp(*inst)
		}
		if pinned {
			compiler, ok := PinROCmFlags(prof.CMakeFlags, *inst)
			if !ok {
				return nil, fmt.Errorf("no HIP compiler found in %s", inst.Label())
			}
			pin = &rocmPin{install: *inst, compiler: compiler}
		}
	}

	result := &BuildResult{
		Project:      proj.ID,
		Profile:      prof.Name,
		GitRef:       gitRef,
		Tag:          tag,
		Status:       BuildStatusBuilding,
		StartedAt:    time.Now(),
		CMakeFlags:   copyFlags(prof.CMakeFlags),
		BuiltAgainst: stamp,
	}

	release, err := b.claimCheckout(proj)
	if err != nil {
		return nil, err
	}
	// The running build takes the claim over; every return before that
	// gives it back.
	running := false
	defer func() {
		if !running {
			release()
		}
	}()

	logCh := make(chan string, 256)

	// The fetch and checkout run before the build has an ID. Their lines
	// are kept, replayed into the build's log once it has one, and shown
	// while they happen on the stream of the start token, if the caller
	// gave one (WithStartToken).
	prepCh := make(chan string, 256)
	var prepLines []string
	var start *startLog
	if token := startTokenFrom(ctx); token != "" {
		start = b.starts.get(token)
	}
	prepDone := make(chan struct{})
	go func() {
		defer close(prepDone)
		for line := range prepCh {
			prepLines = append(prepLines, line)
			if start != nil {
				start.bc.Broadcast(line)
			}
		}
	}()
	// endPrep ends the fetch and checkout phase, with a last line for the
	// start's stream.
	endPrep := func(last string) {
		close(prepCh)
		<-prepDone
		if start != nil {
			start.bc.Broadcast(last)
			b.starts.end(start)
		}
	}

	// Clone/fetch and resolve ref synchronously to get the ID before returning
	srcDir := filepath.Join(b.dataDir, proj.CloneDir)
	if err := b.ensureRepo(ctx, proj, srcDir, prepCh); err != nil {
		err = fmt.Errorf("repo setup: %w", err)
		endPrep("==> The build did not start: " + err.Error())
		close(logCh)
		return nil, err
	}

	// A patched build checks out the release's upstream base. An am left
	// by an interrupted build is cleared first: aborting it later would
	// move HEAD off the base.
	var pr *patchRelease
	if patch != nil {
		var err error
		if pr, err = b.preparePatchSet(ctx, set, *patch, srcDir, prepCh); err != nil {
			endPrep("==> The build did not start: " + err.Error())
			close(logCh)
			return nil, err
		}
		clearStaleAM(ctx, srcDir)
		gitRef = pr.rel.Base
	}

	resolvedRef, sha, commitCount, err := b.checkoutRef(ctx, proj, srcDir, gitRef, prepCh)
	if err != nil {
		err = fmt.Errorf("checkout: %w", err)
		endPrep("==> The build did not start: " + err.Error())
		close(logCh)
		return nil, err
	}

	if proj.patch != "" {
		if err := b.applyProjectPatch(ctx, proj, srcDir, prepCh); err != nil {
			endPrep("==> The build did not start: " + err.Error())
			close(logCh)
			return nil, err
		}
	}

	// commitCount stays the base's: the patched build is upstream at its
	// base for ranking and launch options.
	if pr != nil {
		sendLog(prepCh, fmt.Sprintf("==> Base: %s (b%d)", shortSHA(pr.rel.Base), commitCount))
		if sha, err = b.applyPatchSet(ctx, pr, srcDir, prepCh); err != nil {
			endPrep("==> The build did not start: " + err.Error())
			close(logCh)
			return nil, err
		}
		resolvedRef = pr.rel.Tag
		result.PatchSet = pr.set.ID
		result.PatchRelease = pr.rel.Tag
		result.PatchBase = pr.rel.Base
	}

	result.GitRef = resolvedRef
	result.GitSHA = sha
	result.CommitCount = commitCount

	// Compute ID. Tag wins. If untagged and the bare ID is already taken
	// by a build with different flags, auto-suffix a short hash of this
	// build's flags so it can coexist. If flags are identical, fall through
	// to DuplicateBuildError so the user sees the rebuild prompt.
	idRef := buildIDRef(resolvedRef, sha)
	if pr != nil {
		idRef = patchBuildIDRef(pr, commitCount)
	}
	baseID := proj.IDPrefix + fmt.Sprintf("%s-%s", idRef, prof.Name)
	if tag != "" {
		result.ID = baseID + "-" + tag
	} else {
		result.ID = baseID
		b.mu.Lock()
		for _, br := range b.builds {
			if br.ID == baseID && !flagsEqual(br.CMakeFlags, result.CMakeFlags) {
				result.ID = baseID + "-" + hashFlags(result.CMakeFlags)
				break
			}
		}
		b.mu.Unlock()
	}

	// Check for duplicate build
	b.mu.Lock()
	for i, br := range b.builds {
		if br.ID == result.ID {
			if !force {
				b.mu.Unlock()
				endPrep("==> The build did not start: build " + result.ID + " already exists.")
				close(logCh)
				return nil, &DuplicateBuildError{ID: result.ID}
			}
			// Replace existing build
			buildDir := filepath.Join(b.dataDir, "builds", br.ID)
			os.RemoveAll(buildDir)
			b.builds = append(b.builds[:i], b.builds[i+1:]...)
			break
		}
	}
	b.logChs[result.ID] = logCh
	b.builds = append(b.builds, *result)
	b.lastBuildID = result.ID
	b.mu.Unlock()

	// (Re)create the log stream for this build, discarding any history
	// from a previous build with the same ID.
	b.logMu.Lock()
	b.logBcasts[result.ID] = broadcast.New[string](buildLogHistorySize, buildLogHistorySize)
	b.logMu.Unlock()

	// The git clone/fetch/checkout lines came before the build ID existed;
	// replay them into the build's log so they show up there too.
	endPrep("==> Started build " + result.ID + ".")
	for _, line := range prepLines {
		b.broadcastLog(result.ID, line)
	}

	slog.Info("build started", "build", result.ID, "git_ref", resolvedRef, "git_sha", sha)

	// The caller gets a copy taken before the build starts: runBuild goes on
	// writing to result (status, binary path, archs) while the caller may
	// be rendering what it got. Find returns the build's later state.
	started := *result

	// Run the actual build asynchronously. Delete stops it through run.
	ctx, cancel := context.WithCancel(ctx)
	run := &buildRun{cancel: cancel}
	b.mu.Lock()
	b.runs[result.ID] = run
	b.mu.Unlock()
	running = true
	go func() {
		defer release()
		defer b.endRun(result.ID, run)
		b.runBuild(ctx, proj, prof, srcDir, result, logCh, pin)
	}()

	return &started, nil
}

// buildRun is a build that is still running.
type buildRun struct {
	cancel context.CancelFunc
}

// endRun forgets a finished build run. A forced rebuild may already have
// put a newer run under the same ID; that one is left alone.
func (b *Builder) endRun(id string, run *buildRun) {
	b.mu.Lock()
	if b.runs[id] == run {
		delete(b.runs, id)
	}
	b.mu.Unlock()
	run.cancel()
}

// Delete removes a build and its files. A build that is still running is
// stopped, and its log streams end: a log page left open on it would
// otherwise hold its connection until the build finished.
func (b *Builder) Delete(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	idx := -1
	for i, br := range b.builds {
		if br.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("build not found: %s", id)
	}

	if run := b.runs[id]; run != nil {
		run.cancel() // endRun forgets it once runBuild has returned
	}
	delete(b.logChs, id)
	b.logMu.Lock()
	bc := b.logBcasts[id]
	delete(b.logBcasts, id)
	b.logMu.Unlock()
	if bc != nil {
		bc.CloseSubscribers()
	}

	// Remove build directory
	buildDir := filepath.Join(b.dataDir, "builds", id)
	os.RemoveAll(buildDir)

	b.builds = append(b.builds[:idx], b.builds[idx+1:]...)
	b.saveBuilds()
	b.changed()
	return nil
}

// changed tells OnChange that the builds changed.
func (b *Builder) changed() {
	if f := b.OnChange; f != nil {
		go f()
	}
}

func (b *Builder) runBuild(ctx context.Context, proj Project, prof BuildProfile, srcDir string, result *BuildResult, logCh chan string, pin *rocmPin) {
	defer func() {
		close(logCh)
		// Close all subscriber channels for this build; history is kept so
		// later subscribers still get a replay.
		if bc := b.logBcast(result.ID); bc != nil {
			bc.CloseSubscribers()
		}
	}()

	sendLog := func(msg string) {
		select {
		case logCh <- msg:
		default:
		}
		b.broadcastLog(result.ID, msg)
	}

	buildDir := filepath.Join(srcDir, "build-"+prof.Name)
	os.RemoveAll(buildDir) // clean stale cmake state from previous builds
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		b.finishBuild(ctx, result, BuildStatusFailed, fmt.Sprintf("creating build directory: %v", err))
		sendLog(fmt.Sprintf("==> cmake FAILED: creating build directory: %v", err))
		return
	}

	// cmake — the project's base args (for llama.cpp: only the server and
	// the libraries it needs, no tests or examples) plus the profile flags.
	slog.Info("running cmake", "build", result.ID)
	sendLog("==> Running cmake...")
	cmakeArgs := append([]string{"..", "-G", "Ninja"}, proj.BaseCMakeArgs...)
	for k, v := range prof.CMakeFlags {
		cmakeArgs = append(cmakeArgs, fmt.Sprintf("-D%s=%s", k, v))
	}

	// NVIDIA's official RPM/DEB installs nvcc at /usr/local/cuda/bin without
	// adding it to PATH. The systemd-managed service inherits a minimal PATH,
	// so cmake's enable_language(CUDA) probe fails with "No CMAKE_CUDA_COMPILER
	// could be found" even when the toolkit is installed. Locate nvcc and pin
	// it explicitly when building the cuda profile.
	//
	// Separately, modern distros now ship a default g++ that nvcc rejects
	// (e.g. Fedora 44 ships gcc 16, but CUDA 12.x's host_config.h refuses
	// anything past gcc 13/14/15 depending on toolkit version). Probe for
	// a compatible side-by-side g++ and hand it to cmake as the host
	// compiler — without this, build fails on "unsupported GNU version".
	buildEnv := os.Environ()
	// pnpm builds the sd-server web UI. Without this, pnpm 10 downloads and
	// runs the older version that the web UI's package.json names, which has
	// known security problems. The container images set it too.
	buildEnv = setEnvDefault(buildEnv, "npm_config_manage_package_manager_versions", "false")
	// The packaged system unit runs as root with ProtectHome=read-only, so
	// tools that keep state under $HOME fail mid-build: pnpm (the sd-server
	// web UI) cannot write its store, and ccache cannot write its
	// cache. When HOME cannot be written, keep that state in the data
	// dir instead. Issue #457.
	if home := envValue(buildEnv, "HOME"); !dirWritable(home) {
		stateDir := filepath.Join(b.dataDir, "build-state")
		buildEnv = redirectStateDirs(buildEnv, stateDir)
		sendLog(fmt.Sprintf("==> HOME (%s) is read-only; build tools keep their state in %s", home, stateDir))
	}
	// Arch-family distros install ROCm under /opt/rocm without adding it
	// to PATH (Fedora/Debian symlink the tools into /usr/bin), so cmake's
	// HIP compiler probe and rocm_agent_enumerator fail even with ROCm
	// fully installed. Put the detected tool directory on PATH for the
	// build; harmless when it's already there.
	//
	// ROCM_PATH/HIP_PATH matter for the same layout: Arch's HIP clang
	// lives at <root>/lib/llvm/bin, and its automatic ROCm detection
	// walks up to <root>/lib instead of <root>. The HIP compiler-id link
	// then fails with "unable to find -lamdhip64", cmake reports "The
	// HIP compiler identification is unknown", and the HIP sources get
	// compiled in CUDA mode — surfacing as "unsupported CUDA gpu
	// architecture: gfxNNNN". Point clang at the real root (mirroring
	// the ENV block in Dockerfile.rocm); values already exported around
	// the service win, matching applyExtraEnv's precedence rule.
	if pin != nil {
		// More than one ROCm here: everything comes from the chosen install,
		// and the cmake half of that is already in prof.CMakeFlags.
		buildEnv = pinEnv(buildEnv, pin.install, pin.compiler)
		sendLog(fmt.Sprintf("==> Building against %s, HIP compiler %s", pin.install.Label(), pin.compiler))
	} else if prof.Backend == "rocm" {
		if tool := FindROCmTool("hipconfig"); tool != "" {
			binDir := filepath.Dir(tool)
			buildEnv = prependPath(buildEnv, binDir)
			root := filepath.Dir(binDir)

			// Two ROCm layouts, and what helps one breaks the other.
			//
			// Arch-family (and AMD's own) install a self-contained ROCm
			// under /opt/rocm whose clang lives at <root>/lib/llvm/bin;
			// that clang can't locate its own ROCm and needs ROCM_PATH to
			// find it. Debian/Ubuntu and Fedora instead spread ROCm across
			// /usr, and there ROCM_PATH=/usr is actively harmful: clang
			// takes it as the ROCm root and looks for the device bitcode
			// at /usr/amdgcn/bitcode, while the distro ships it beside the
			// compiler in /usr/lib/llvm-N/lib/clang/N/amdgcn/bitcode. It
			// then fails with "cannot find ROCm device library", which
			// surfaces as "The HIP compiler identification is unknown" —
			// and since cmake derives CMAKE_HIP_LIBRARY_ARCHITECTURE from
			// that identification, it also stops searching the multiarch
			// directory holding hip-lang-config.cmake and dies on "does
			// not contain the HIP runtime CMake package" with the config
			// sitting right there.
			//
			// So: point cmake at the root with a cache variable, which
			// costs clang nothing, and only export ROCM_PATH for the
			// layout that actually needs it.
			if root == "/usr" {
				if !hasCMakeArg(cmakeArgs, "CMAKE_HIP_COMPILER_ROCM_ROOT") {
					cmakeArgs = append(cmakeArgs, "-DCMAKE_HIP_COMPILER_ROCM_ROOT="+root)
				}
			} else {
				buildEnv = setEnvDefault(buildEnv, "ROCM_PATH", root)
				buildEnv = setEnvDefault(buildEnv, "HIP_PATH", root)
				if devlib := filepath.Join(root, "amdgcn", "bitcode"); dirExists(devlib) {
					buildEnv = setEnvDefault(buildEnv, "HIP_DEVICE_LIB_PATH", devlib)
				}
			}
		}
		// cmake asks `hipconfig --hipclangpath` for the HIP clang and
		// otherwise falls back to a bare "clang++" on PATH. On Debian/Ubuntu
		// neither answer lands: hipconfig names a directory with no clang++
		// in it, and the clang HIP needs is installed as the versioned
		// /usr/lib/llvm-N/bin/clang++ with no unversioned symlink. Pin it
		// ourselves, exactly as the cuda profile pins nvcc below.
		if !hasCMakeArg(cmakeArgs, "CMAKE_HIP_COMPILER") {
			if hipcc := findHIPCompiler(buildEnv); hipcc != "" {
				cmakeArgs = append(cmakeArgs, "-DCMAKE_HIP_COMPILER="+hipcc)
				sendLog(fmt.Sprintf("==> Using HIP compiler at %s", hipcc))
			}
		}
	}
	if prof.Backend == "cuda" {
		if nvcc, dir := findNVCC(); nvcc != "" {
			alreadySet := false
			for _, a := range cmakeArgs {
				if strings.HasPrefix(a, "-DCMAKE_CUDA_COMPILER=") {
					alreadySet = true
					break
				}
			}
			if !alreadySet {
				cmakeArgs = append(cmakeArgs, "-DCMAKE_CUDA_COMPILER="+nvcc)
				sendLog(fmt.Sprintf("==> Using nvcc at %s", nvcc))
			}
			buildEnv = prependPath(buildEnv, dir)
		}
		hostCC := findCUDAHostCompiler()
		if hostCC != "" {
			hostCCAlreadySet := false
			for _, a := range cmakeArgs {
				if strings.HasPrefix(a, "-DCMAKE_CUDA_HOST_COMPILER=") {
					hostCCAlreadySet = true
					break
				}
			}
			if !hostCCAlreadySet {
				cmakeArgs = append(cmakeArgs, "-DCMAKE_CUDA_HOST_COMPILER="+hostCC)
				sendLog(fmt.Sprintf("==> Using CUDA host compiler %s", hostCC))
			}
		}
	}

	if err := b.runCmd(ctx, buildDir, logCh, result.ID, buildEnv, "cmake", cmakeArgs...); err != nil {
		b.finishBuild(ctx, result, BuildStatusFailed, fmt.Sprintf("cmake failed: %v", err))
		sendLog(fmt.Sprintf("==> cmake FAILED: %v", err))
		return
	}

	// ninja — build all targets (target names vary across llama.cpp
	// versions), or only a fork's own programs (see Project.ninjaTargets).
	slog.Info("running ninja", "build", result.ID)
	sendLog("==> Running ninja...")
	ninjaArgs := append([]string{"-j", fmt.Sprintf("%d", runtime.NumCPU())}, proj.ninjaTargets()...)
	if err := b.runCmd(ctx, buildDir, logCh, result.ID, buildEnv, "ninja", ninjaArgs...); err != nil {
		b.finishBuild(ctx, result, BuildStatusFailed, fmt.Sprintf("ninja failed: %v", err))
		sendLog(fmt.Sprintf("==> ninja FAILED: %v", err))
		return
	}

	// Install the project's programs and the shared libraries they need.
	outDir := filepath.Join(b.dataDir, "builds", result.ID)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		b.finishBuild(ctx, result, BuildStatusFailed, fmt.Sprintf("install failed: %v", err))
		sendLog(fmt.Sprintf("==> Install FAILED: %v", err))
		return
	}

	srcBin := findBuilt(buildDir, proj.Required)
	if srcBin == "" {
		b.finishBuild(ctx, result, BuildStatusFailed, proj.Required.Name+" binary not found in build output")
		sendLog(fmt.Sprintf("==> Install FAILED: %s binary not found", proj.Required.Name))
		return
	}
	dstBin := filepath.Join(outDir, proj.Required.Name)

	if err := atomicfile.Copy(srcBin, dstBin); err != nil {
		b.finishBuild(ctx, result, BuildStatusFailed, fmt.Sprintf("install failed: %v", err))
		sendLog(fmt.Sprintf("==> Install FAILED: %v", err))
		return
	}
	if err := os.Chmod(dstBin, 0o755); err != nil {
		b.finishBuild(ctx, result, BuildStatusFailed, fmt.Sprintf("install failed: %v", err))
		sendLog(fmt.Sprintf("==> Install FAILED: %v", err))
		return
	}

	// Copy shared libraries the binary depends on: from lib/, from the
	// binary's own directory (some versions put them there), for projects
	// that build into the top level from the build dir itself, and from
	// the folders the project names.
	libDirs := []string{filepath.Join(buildDir, "lib"), filepath.Dir(srcBin)}
	if filepath.Dir(srcBin) != buildDir {
		libDirs = append(libDirs, buildDir)
	}
	for _, dir := range proj.libDirs {
		libDirs = append(libDirs, filepath.Join(buildDir, dir))
	}
	for _, dir := range libDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if isSharedLib(name) {
				if err := installLib(filepath.Join(dir, name), filepath.Join(outDir, name)); err == nil {
					sendLog(fmt.Sprintf("    Installed lib: %s", name))
				}
			}
		}
	}

	// Optional programs, e.g. llama-bench for benchmarks and
	// llama-perplexity for capability evaluations, which run it directly
	// without llama-server. A missing one is NOT a build failure: builds of
	// older refs or other layouts simply lack it, and its users detect the
	// absence at run time.
	for _, spec := range proj.Optional {
		if src := findBuilt(buildDir, spec); src != "" {
			dst := filepath.Join(outDir, spec.Name)
			err := atomicfile.Copy(src, dst)
			if err == nil {
				err = os.Chmod(dst, 0o755)
			}
			if err != nil {
				sendLog(fmt.Sprintf("    Not installed: %s: %v", spec.Name, err))
				continue
			}
			sendLog("    Installed: " + spec.Name)
		}
	}

	if err := copyExtras(srcDir, outDir, proj.Extras, sendLog); err != nil {
		b.finishBuild(ctx, result, BuildStatusFailed, "install failed: "+err.Error())
		sendLog(fmt.Sprintf("==> Install FAILED: %v", err))
		return
	}
	// Avalon's installer names the HRX release. Read it from the source
	// this build compiled, every time, and keep it with the build. HRX is
	// optional: an installer the parser cannot read leaves no record, and
	// an instance with HRX on then refuses to start and says why.
	if proj.ID == "avalon" {
		spec, ok, err := forks.RecordHRXSpec(srcDir, outDir)
		switch {
		case err != nil:
			sendLog(fmt.Sprintf("    WARNING: HRX runtime not recorded: %v", err))
		case ok:
			sendLog("    HRX runtime: " + spec.Tag)
		}
	}

	// Cleanup temp build dir
	os.RemoveAll(buildDir)

	result.BinaryPath = dstBin
	switch proj.ID {
	case ProjectLlamaCpp:
		result.Archs, result.NoTensorSplitArchs = archsFromCheckout(srcDir)
	case ProjectSDCpp:
		result.HasWebUI = prof.CMakeFlags[sdFrontendFlag] == "ON"
	case ProjectAceStep:
		// Its web UI ships prebuilt in the source tree.
		result.HasWebUI = true
	}
	b.finishBuild(ctx, result, BuildStatusSuccess, "")
	sendLog(fmt.Sprintf("==> Build complete: %s", dstBin))
}

// finishBuild records the end of a build. A build that failed because
// ctx ended (the user deleted it, or the server is stopping) logs at Info
// as stopped, not as an error.
func (b *Builder) finishBuild(ctx context.Context, result *BuildResult, status, errMsg string) {
	b.mu.Lock()
	defer b.mu.Unlock()

	result.Status = status
	result.Error = errMsg
	result.FinishedAt = time.Now()

	switch {
	case status == BuildStatusFailed && ctx.Err() != nil:
		slog.Info("build stopped", "build", result.ID, "error", errMsg)
	case status == BuildStatusFailed:
		slog.Error("build failed", "build", result.ID, "error", errMsg)
	default:
		slog.Info("build succeeded", "build", result.ID, "binary", result.BinaryPath)
	}

	for i, br := range b.builds {
		if br.ID == result.ID {
			b.builds[i] = *result
			break
		}
	}
	b.saveBuilds()
	b.changed()
}

// copyExtras copies each set of extra files from the checkout (srcDir)
// into the build's directory (outDir). The destination folder is replaced,
// so a file upstream deleted does not stay after a forced rebuild. A
// checkout without the files is not an error: older commits lack them.
func copyExtras(srcDir, outDir string, extras []ExtraFiles, sendLog func(string)) error {
	for _, e := range extras {
		matches, err := filepath.Glob(filepath.Join(srcDir, e.Src, e.Glob))
		if err != nil {
			return err
		}
		dst := filepath.Join(outDir, e.Dst)
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
		if len(matches) == 0 {
			sendLog("    No " + filepath.ToSlash(e.Src) + " in this checkout; the build uses the built-in list")
			continue
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		for _, m := range matches {
			if err := atomicfile.Copy(m, filepath.Join(dst, filepath.Base(m))); err != nil {
				return fmt.Errorf("copy %s: %w", filepath.Base(m), err)
			}
		}
		sendLog(fmt.Sprintf("    Copied %d files to %s", len(matches), e.Dst))
	}
	return nil
}

// repoState classifies what sits at the llama.cpp clone path.
//
// A clone interrupted partway — by a server restart, a cancelled build,
// or FetchRefs' own fetch timeout — leaves a .git directory with a
// configured remote but no refs and no objects. Testing only for .git
// mistakes that wreckage for a healthy clone, and the consequence is a
// trap: every later `git fetch` into it is really a full download of
// upstream's history, which takes far longer than any timeout we set,
// gets killed, and leaves another abandoned temp pack behind. No fetch
// ever completes, so the ref picker stays empty and builds have no tag
// to check out.
//
// Resolving HEAD is what separates the two states: a finished clone
// always has one, a half-finished clone never does. The separate
// repoUnknown case exists because that test is only meaningful when git
// itself answered — a missing or broken git must never be read as
// "discard the directory".
type repoState int

const (
	repoMissing    repoState = iota // nothing at the path yet
	repoUsable                      // a finished clone; fetch into it
	repoIncomplete                  // a clone that never finished; discard and re-clone
	repoUnknown                     // can't tell, so leave it alone
)

func inspectRepo(srcDir string) repoState {
	if _, err := os.Stat(filepath.Join(srcDir, ".git")); err != nil {
		if _, err := os.Stat(srcDir); err != nil {
			return repoMissing
		}
		// An empty directory holds nothing to lose, and git clones into
		// one without complaint. Container images used to create
		// /data/llama.cpp ahead of time, and a named volume keeps that
		// empty directory from the first start on.
		if entries, err := os.ReadDir(srcDir); err == nil && len(entries) == 0 {
			return repoMissing
		}
		// Something is there but it isn't a clone. It didn't come from
		// us, so we don't get to delete it.
		return repoUnknown
	}
	if exec.Command("git", "-C", srcDir, "rev-parse", "--verify", "HEAD").Run() == nil {
		return repoUsable
	}
	// HEAD didn't resolve. Before concluding the clone is at fault,
	// confirm git can read the repository at all; if this fails too the
	// problem is git or the environment, not the clone.
	if exec.Command("git", "-C", srcDir, "rev-parse", "--git-dir").Run() != nil {
		return repoUnknown
	}
	return repoIncomplete
}

// pruneTempPacks removes abandoned tmp_pack_* files from srcDir's pack
// directory. Git writes one per fetch and renames it into place on
// success; a fetch we kill leaves it behind instead, and llama.cpp's
// history is large enough that a handful of retries costs hundreds of
// megabytes. Best-effort, and age-guarded so it only ever collects packs
// no live fetch could still be writing.
func pruneTempPacks(srcDir string) {
	packDir := filepath.Join(srcDir, ".git", "objects", "pack")
	entries, err := os.ReadDir(packDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-tempPackMaxAge)
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "tmp_pack_") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		path := filepath.Join(packDir, e.Name())
		if err := os.Remove(path); err != nil {
			slog.Warn("failed to remove an abandoned temp pack", "path", path, "error", err)
			continue
		}
		slog.Info("removed abandoned temp pack", "path", path, "bytes", info.Size())
	}
}

func (b *Builder) ensureRepo(ctx context.Context, proj Project, srcDir string, logCh chan string) error {
	switch inspectRepo(srcDir) {
	case repoUsable:
		slog.Info("fetching the project", "project", proj.ID, "dir", srcDir)
		sendLog(logCh, "==> Fetching latest from "+proj.ID+"...")
		pruneTempPacks(srcDir)
		return b.runCmd(ctx, srcDir, logCh, "", nil, "git", "fetch", "--all", "--tags")

	case repoIncomplete:
		// The clone is a build cache we own outright, so a half-finished
		// one has nothing worth salvaging: throw it away and start clean
		// rather than fetching upstream's whole history into a repo with
		// no objects.
		slog.Warn("discarding incomplete clone", "project", proj.ID, "dir", srcDir)
		sendLog(logCh, "==> Found an incomplete clone; discarding it and starting over...")
		if err := os.RemoveAll(srcDir); err != nil {
			return fmt.Errorf("removing incomplete clone: %w", err)
		}

	case repoUnknown:
		return fmt.Errorf("%s exists but is not a usable %s clone; move it aside and build again", srcDir, proj.ID)
	}

	slog.Info("cloning the project", "project", proj.ID, "repo", redact.URL(proj.Repo), "dir", srcDir)
	sendLog(logCh, "==> Cloning "+proj.ID+"...")
	if err := os.MkdirAll(filepath.Dir(srcDir), 0o755); err != nil {
		return fmt.Errorf("creating clone parent: %w", err)
	}
	// Submodules are fetched at checkout, for the commit being built.
	return b.runCmd(ctx, filepath.Dir(srcDir), logCh, "", nil, "git", "clone", proj.Repo, filepath.Base(srcDir))
}

// checkoutRef checks out the given ref and returns (resolvedRef, sha,
// commitCount, error). commitCount is `git rev-list --count HEAD` of the
// checkout — llama.cpp's own version scale (its bN tags are exactly that
// count) — and is 0 if counting fails; ranking then falls back to the
// ref's tag number.
//
// If ref is "latest", it resolves to the newest bN nightly tag — the
// meaning "latest" has always had here. Upstream added semver release
// tags (v0.x.y) in Aug 2026 alongside the nightlies; those are offered
// in the ref picker but never chosen implicitly. Should upstream ever
// stop cutting b-tags, the newest v-tag is the fallback, then HEAD.
func (b *Builder) checkoutRef(ctx context.Context, proj Project, srcDir string, ref string, logCh chan string) (string, string, int, error) {
	if ref == "latest" {
		latest, err := proj.latestRef(ctx, srcDir)
		if err != nil {
			return "", "", 0, fmt.Errorf("listing tags: %w%s", err, exitErrDetail(err))
		}
		ref = latest
		sendLog(logCh, fmt.Sprintf("==> Latest: %s", ref))
	}

	slog.Info("checking out ref", "ref", ref)
	sendLog(logCh, fmt.Sprintf("==> Checking out %s...", ref))
	// The clone is a build cache managed entirely by us — nothing in it is
	// ever worth preserving. Force the checkout so leftover local changes
	// (e.g. a checkout interrupted by a restart, which leaves the tree
	// half-updated) can't block future builds with "Please commit your
	// changes or stash them".
	//
	// A branch name such as "master" must build the tip ensureRepo just
	// fetched. A plain checkout would pick up a local branch of that name
	// instead, and the clone's local branches never move: one left behind
	// by the original clone built months-old code. So when origin has the
	// branch, reset the local branch to it (-B) before checking it out.
	// Tags win over branches of the same name, as they do for git.
	args := []string{"checkout", "--force", ref}
	if !refExists(ctx, srcDir, "refs/tags/"+ref) && refExists(ctx, srcDir, "refs/remotes/origin/"+ref) {
		args = []string{"checkout", "--force", "-B", ref, "origin/" + ref}
	}
	if err := b.runCmd(ctx, srcDir, logCh, "", nil, "git", args...); err != nil {
		return "", "", 0, err
	}
	if proj.Submodules {
		sendLog(logCh, "==> Updating submodules...")
		if err := b.runCmd(ctx, srcDir, logCh, "", nil, "git", "submodule", "update", "--init", "--recursive", "--force"); err != nil {
			return "", "", 0, err
		}
	}

	out, err := exec.CommandContext(ctx, "git", "-C", srcDir, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", "", 0, fmt.Errorf("rev-parse: %w%s", err, exitErrDetail(err))
	}
	sha := strings.TrimSpace(string(out))

	// Best-effort: a build is still usable without its count, it just
	// ranks by its ref's tag number (or not at all) instead.
	count := 0
	if cout, err := exec.CommandContext(ctx, "git", "-C", srcDir, "rev-list", "--count", "HEAD").Output(); err == nil {
		count, _ = strconv.Atoi(strings.TrimSpace(string(cout)))
	} else {
		slog.Warn("counting commits failed; build will rank by ref only", "ref", ref, "error", err)
	}
	return ref, sha, count, nil
}

// refExists reports whether the fully qualified ref (refs/tags/...,
// refs/remotes/...) exists in srcDir.
func refExists(ctx context.Context, srcDir, ref string) bool {
	return exec.CommandContext(ctx, "git", "-C", srcDir, "rev-parse", "--verify", "--quiet", ref+"^{commit}").Run() == nil
}

// releaseTagRE matches the tag families llama.cpp releases under: bN nightlies
// and vX.Y.Z semver releases. A glob is not enough: upstream also pushes
// backup/... tags, which "b*" matches and version sorting ranks first, so
// "latest" built a backup snapshot instead of the newest nightly.
var releaseTagRE = map[string]*regexp.Regexp{
	"b": regexp.MustCompile(`^b[0-9]+$`),
	"v": regexp.MustCompile(`^v[0-9]+(\.[0-9]+)*$`),
}

// IsVersionTag reports whether ref is a vX.Y.Z release tag.
func IsVersionTag(ref string) bool { return releaseTagRE["v"].MatchString(ref) }

// listTags returns srcDir's release tags of one family ("b" or "v"), newest
// first.
func listTags(ctx context.Context, srcDir, family string) ([]string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", srcDir, "tag", "--sort=-v:refname", "-l", family+"*").Output()
	if err != nil {
		return nil, err
	}
	return filterReleaseTags(family, strings.Split(string(out), "\n")), nil
}

// filterReleaseTags keeps the lines that are release tags of family, in order.
func filterReleaseTags(family string, lines []string) []string {
	var tags []string
	for _, t := range lines {
		if t = strings.TrimSpace(t); releaseTagRE[family].MatchString(t) {
			tags = append(tags, t)
		}
	}
	return tags
}

// FetchRefs pulls the latest tags from the llama.cpp remote and returns
// the available tags: v* semver release tags first (few, stable), then
// the b* nightly tags — each family newest-first. Results are cached;
// call this to refresh.
//
// The remote fetch is best-effort: if it fails (no network, transient error,
// timeout), we still return whatever tags are already in the local clone so
// the user can pick from cached tags rather than seeing an error.
func (b *Builder) FetchRefs() ([]string, error) {
	return b.FetchRefsFor(ProjectLlamaCpp)
}

// FetchRefsFor is FetchRefs for any project. Release anchors are only
// worked out for llama.cpp.
func (b *Builder) FetchRefsFor(project string) ([]string, error) {
	proj, ok := FindProject(project)
	if !ok {
		return nil, fmt.Errorf("unknown project: %s", project)
	}
	srcDir := filepath.Join(b.dataDir, proj.CloneDir)
	if inspectRepo(srcDir) != repoUsable {
		// Includes the half-finished-clone case. Repairing one means
		// re-cloning, which belongs to a build with its own log stream
		// and no request timeout over it, not to this handler.
		return nil, fmt.Errorf("%s repo not cloned yet — run a build first", proj.ID)
	}

	// Sweep anything an earlier killed fetch left behind before starting
	// one that may add to it.
	pruneTempPacks(srcDir)

	// Fetch from origin so newly-pushed upstream tags become visible to
	// the subsequent `git tag` listing. Bounded timeout so a slow or
	// unreachable remote doesn't hang the UI request.
	ctx, cancel := context.WithTimeout(context.Background(), refsFetchTimeout)
	defer cancel()
	if err := exec.CommandContext(ctx, "git", "-C", srcDir, "fetch", "--tags", "--prune", "origin").Run(); err != nil {
		slog.Warn("git fetch failed; returning cached tags", "error", err)
	}

	refs, err := proj.listRefs(context.Background(), srcDir)
	if err != nil {
		return nil, fmt.Errorf("listing tags: %w", err)
	}
	if proj.ID != ProjectLlamaCpp {
		b.refsMu.Lock()
		b.setCachedRefs(proj.ID, refs)
		b.refsMu.Unlock()
		return refs, nil
	}
	var releases []string
	for _, ref := range refs {
		if strings.HasPrefix(ref, "v") {
			releases = append(releases, ref)
		}
	}

	// Anchor each release to the nightly scale: its commit count IS the
	// b-number of the nightly it was cut from (upstream tags releases on
	// nightlies, and bN = commit count N). Releases are few, so one
	// rev-list per tag is cheap; failures just leave that tag unanchored.
	anchors := make(map[string]int, len(releases))
	for _, tag := range releases {
		out, err := exec.Command("git", "-C", srcDir, "rev-list", "--count", tag).Output()
		if err != nil {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil && n > 0 {
			anchors[tag] = n
		}
	}

	b.refsMu.Lock()
	b.setCachedRefs(proj.ID, refs)
	b.cachedAnchors = anchors
	b.refsMu.Unlock()

	return refs, nil
}

// setCachedRefs stores a project's refs. Callers must hold refsMu.
func (b *Builder) setCachedRefs(project string, refs []string) {
	if b.cachedRefs == nil {
		b.cachedRefs = map[string][]string{}
	}
	b.cachedRefs[project] = refs
}

// CachedRefs returns the last fetched llama.cpp refs without hitting git.
func (b *Builder) CachedRefs() []string {
	return b.CachedRefsFor(ProjectLlamaCpp)
}

// CachedRefsFor returns a project's last fetched refs without hitting git.
func (b *Builder) CachedRefsFor(project string) []string {
	b.refsMu.Lock()
	defer b.refsMu.Unlock()
	return slices.Clone(b.cachedRefs[project])
}

// ReleaseAnchors returns, for each release tag from the last FetchRefs,
// the nightly b-number that release corresponds to (its commit count).
// The UI uses it to label releases like "v0.2.0 (b10500)".
func (b *Builder) ReleaseAnchors() map[string]int {
	b.refsMu.Lock()
	defer b.refsMu.Unlock()
	out := make(map[string]int, len(b.cachedAnchors))
	for k, v := range b.cachedAnchors {
		out[k] = v
	}
	return out
}

// HasBuild checks if a build with the given ID already exists.
func (b *Builder) HasBuild(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, br := range b.builds {
		if br.ID == id {
			return true
		}
	}
	return false
}

// runCmd runs a command, streaming stdout+stderr line-by-line to the log channel.
// If env is non-nil it overrides the inherited environment; pass nil to inherit
// os.Environ() unchanged (the common case for git operations).
func (b *Builder) runCmd(ctx context.Context, dir string, logCh chan string, buildID string, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout // merge stderr into stdout

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting %s: %w", name, err)
	}

	// Keep the last few output lines so a failure's error message carries
	// the actual tool output (e.g. git's "fatal: ..."), not just an exit code.
	const tailSize = 10
	var tail []string

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		select {
		case logCh <- line:
		default:
			// drop if channel full
		}
		if buildID != "" {
			b.broadcastLog(buildID, line)
		}
		tail = append(tail, line)
		if len(tail) > tailSize {
			tail = tail[1:]
		}
	}

	if err := cmd.Wait(); err != nil {
		if detail := strings.TrimSpace(strings.Join(tail, "\n")); detail != "" {
			return fmt.Errorf("%s: %w\n%s", name, err, detail)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// exitErrDetail returns the captured stderr of an exec.ExitError (as produced
// by cmd.Output()), formatted for appending to an error message.
func exitErrDetail(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return ": " + strings.TrimSpace(string(ee.Stderr))
	}
	return ""
}

func sendLog(ch chan string, msg string) {
	select {
	case ch <- msg:
	default:
	}
}

func (b *Builder) buildsPath() string {
	return filepath.Join(b.dataDir, "config", "builds.json")
}

// ReadOnlyReasons returns why builds.json or build-flag-presets.json is
// not saved, one reason per file. It is empty when both are writable.
func (b *Builder) ReadOnlyReasons() []string {
	var out []string
	if b.buildsReadOnly != "" {
		out = append(out, b.buildsReadOnly)
	}
	b.fpMu.Lock()
	b.loadFlagPresetsLocked()
	if b.fpReadOnly != "" {
		out = append(out, b.fpReadOnly)
	}
	b.fpMu.Unlock()
	return out
}

func (b *Builder) loadBuilds() {
	data, err := os.ReadFile(b.buildsPath())
	if err != nil {
		if b.buildsReadOnly = readonly.ReadReason("builds.json", "Build history", err); b.buildsReadOnly != "" {
			slog.Error("failed to read builds; build history is read-only", "error", err)
		}
		return
	}
	if err := json.Unmarshal(data, &b.builds); err != nil {
		// A part-filled list would be saved over the whole file later.
		b.builds = nil
		b.buildsReadOnly = readonly.ParseReason("builds.json", "Build history", err)
		slog.Error("failed to parse builds; build history is read-only", "error", err)
		return
	}

	// Clean up stale "building" entries — they can't recover after restart.
	cleaned := b.builds[:0]
	for _, br := range b.builds {
		if br.Status != BuildStatusBuilding {
			cleaned = append(cleaned, br)
		} else {
			slog.Warn("discarding build interrupted by restart", "build", br.ID)
		}
	}
	if len(cleaned) != len(b.builds) {
		b.builds = cleaned
		b.saveBuilds()
	}
}

func (b *Builder) saveBuilds() {
	if b.buildsReadOnly != "" {
		slog.Warn("build history not saved; builds.json is read-only")
		return
	}
	data, err := json.MarshalIndent(b.builds, "", "  ")
	if err != nil {
		slog.Error("failed to marshal builds", "error", err)
		return
	}
	if err := atomicfile.Write(b.buildsPath(), data); err != nil {
		slog.Error("failed to write builds", "path", b.buildsPath(), "error", err)
	}
}

var validTagRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// hashFlags returns a short stable hash of a cmake flag set, used to
// disambiguate untagged builds whose flags differ from an existing one.
func hashFlags(flags map[string]string) string {
	h := sha256.New()
	for _, k := range slices.Sorted(maps.Keys(flags)) {
		h.Write([]byte(k))
		h.Write([]byte{'='})
		h.Write([]byte(flags[k]))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:6]
}

// flagsEqual reports whether two flag maps have identical contents.
// A nil map (legacy builds predating flag persistence) compares unequal
// to any non-empty map, which is the conservative choice — we'd rather
// hash-suffix an unknown legacy build than collide with it.
func flagsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || vb != va {
			return false
		}
	}
	return true
}

func copyFlags(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// findBuilt returns the first existing candidate path of spec under
// buildDir, or "" when the build did not produce it.
func findBuilt(buildDir string, spec BinarySpec) string {
	for _, c := range spec.Candidates {
		p := filepath.Join(buildDir, c)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// llamaPerplexityCandidates returns the build-output locations the
// install step searches for the llama-perplexity binary, mirroring the
// llama-server search (bin/ across llama.cpp versions). The list is a
// function so tests can pin it; a build whose layout differs simply
// ships without the binary, which capability cells handle at run time.
func llamaPerplexityCandidates(buildDir string) []string {
	return []string{
		filepath.Join(buildDir, "bin", "llama-perplexity"),
	}
}

// findCUDAHostCompiler probes for a side-by-side g++ that nvcc will
// accept as host compiler. Modern distros (Fedora 44 with gcc 16,
// Ubuntu 24.04 with gcc 13/14) ship a default g++ that exceeds CUDA's
// supported range; the side-by-side packages (gcc15-c++, g++-13, ...)
// land at /usr/bin/g++-N. Returns the absolute path of the highest
// available version, or "" if none is installed.
func findCUDAHostCompiler() string {
	for _, c := range []string{
		"/usr/bin/g++-15",
		"/usr/bin/g++-14",
		"/usr/bin/g++-13",
		"/usr/bin/g++-12",
	} {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// findNVCC locates the CUDA compiler. NVIDIA's official RPM/DEB installs
// nvcc under /usr/local/cuda/bin without adding it to PATH, so PATH alone
// isn't enough. Returns (full path, containing dir) or ("", "") if absent.
func findNVCC() (string, string) {
	if p, err := exec.LookPath("nvcc"); err == nil {
		return p, filepath.Dir(p)
	}
	for _, c := range []string{"/usr/local/cuda/bin/nvcc", "/opt/cuda/bin/nvcc"} {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, filepath.Dir(c)
		}
	}
	return "", ""
}

// hasCMakeArg reports whether -D<name>=... was already supplied, so a
// user-provided value in the build's extra cmake flags wins over ours.
func hasCMakeArg(args []string, name string) bool {
	prefix := "-D" + name + "="
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

// findHIPCompiler locates a clang++ that can compile HIP device code, for
// cmake's CMAKE_HIP_COMPILER. Returns "" when nothing suitable is found,
// leaving cmake to its own search.
//
// Order matters. A ROCm install that ships its own llvm knows best, so ask
// hipconfig first and then look in the usual ROCm roots. Only then fall
// back to a distro-packaged clang, and only one that actually has the
// AMD device bitcode beside it: on Debian/Ubuntu the ROCm device libs are
// packaged per-LLVM-version (rocm-device-libs-17 installs into
// /usr/lib/llvm-17/lib/clang/17/amdgcn/bitcode), so the newest clang on
// the system is often the wrong one. Pairing on the bitcode picks the
// clang the distro actually built its HIP stack against.
func findHIPCompiler(env []string) string {
	if p := hipconfigClangPath(env); p != "" {
		return p
	}
	var roots []string
	if rp := envValue(env, "ROCM_PATH"); rp != "" {
		roots = append(roots, rp)
	}
	roots = append(roots, "/opt/rocm", "/usr/lib/rocm", "/usr/lib64/rocm")
	if c := hipClangInRoots(roots); c != "" {
		return c
	}
	return newestDistroHIPClang("/usr/lib")
}

// hipClangInRoots returns the first <root>/llvm/bin/clang++ that exists.
func hipClangInRoots(roots []string) string {
	for _, r := range roots {
		if c := filepath.Join(r, "llvm", "bin", "clang++"); isExecutable(c) {
			return c
		}
	}
	return ""
}

// hipconfigClangPath asks hipconfig where the HIP clang is and returns
// <path>/clang++ if that file exists. Empty when hipconfig is missing,
// fails, or names a directory that isn't there — which is the common case
// on Debian/Ubuntu and the reason this whole function exists.
func hipconfigClangPath(env []string) string {
	tool := FindROCmTool("hipconfig")
	if tool == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "--hipclangpath")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return ""
	}
	if c := filepath.Join(dir, "clang++"); isExecutable(c) {
		return c
	}
	return ""
}

// newestDistroHIPClang returns the highest-versioned
// <libDir>/llvm-N/bin/clang++ that has AMD device bitcode installed
// alongside it, or "" if none does.
func newestDistroHIPClang(libDir string) string {
	matches, err := filepath.Glob(filepath.Join(libDir, "llvm-*", "bin", "clang++"))
	if err != nil {
		return ""
	}
	best, bestVer := "", -1
	for _, m := range matches {
		if !isExecutable(m) {
			continue
		}
		llvmRoot := filepath.Dir(filepath.Dir(m))
		bitcode, err := filepath.Glob(filepath.Join(llvmRoot, "lib", "clang", "*", "amdgcn", "bitcode"))
		if err != nil || len(bitcode) == 0 {
			continue
		}
		ver, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(llvmRoot), "llvm-"))
		if err != nil {
			continue
		}
		if ver > bestVer {
			best, bestVer = m, ver
		}
	}
	return best
}

// isExecutable reports whether path is a regular file with an execute bit.
func isExecutable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// envValue returns the value of KEY in a KEY=value environment slice.
func envValue(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix)
		}
	}
	return ""
}

// setEnvDefault returns env with KEY=value appended unless KEY is
// already present — an inherited value stays authoritative.
func setEnvDefault(env []string, key, value string) []string {
	for _, kv := range env {
		if strings.HasPrefix(kv, key+"=") {
			return env
		}
	}
	return append(env, key+"="+value)
}

// redirectStateDirs returns env with the per-user state dirs of build
// tools pointed under root, laid out as they would be under $HOME. Values
// already in env win, as with setEnvDefault.
func redirectStateDirs(env []string, root string) []string {
	share := filepath.Join(root, "share")
	cache := filepath.Join(root, "cache")
	env = setEnvDefault(env, "XDG_DATA_HOME", share)
	env = setEnvDefault(env, "XDG_CACHE_HOME", cache)
	env = setEnvDefault(env, "XDG_STATE_HOME", filepath.Join(root, "state"))
	env = setEnvDefault(env, "PNPM_HOME", filepath.Join(share, "pnpm"))
	env = setEnvDefault(env, "CCACHE_DIR", filepath.Join(cache, "ccache"))
	return env
}

// dirWritable reports whether a file can be created in dir, by creating
// and removing a probe file.
func dirWritable(dir string) bool {
	if dir == "" {
		return false
	}
	f, err := os.CreateTemp(dir, ".llama-toolchest-probe-*")
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(f.Name())
	return true
}

// dirExists reports whether path exists and is a directory.
func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// prependPath returns env with dir prepended to PATH (no-op if dir is
// already first). Operates on a copy so the caller's slice is unchanged.
func prependPath(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	found := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			cur := strings.TrimPrefix(kv, "PATH=")
			if cur == dir || strings.HasPrefix(cur, dir+":") {
				out = append(out, kv)
			} else {
				out = append(out, "PATH="+dir+":"+cur)
			}
			found = true
		} else {
			out = append(out, kv)
		}
	}
	if !found {
		out = append(out, "PATH="+dir)
	}
	return out
}

// installLib installs one shared library from the build output. A symlink to
// a file in the same folder (libggml-hip.so -> libggml-hip.so.1) stays a
// symlink: as a copy, a dlopen by the other name loads a second instance of
// the library beside the linked one, whose static initializers run against
// the first instance and whose unload then leaves it pointing at unmapped
// code. Any other file, or a symlink elsewhere, is copied.
func installLib(src, dst string) error {
	if st, err := os.Lstat(src); err == nil && st.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err == nil && target == filepath.Base(target) {
			part := dst + atomicfile.PartSuffix
			os.Remove(part)
			if err := os.Symlink(target, part); err != nil {
				return err
			}
			return os.Rename(part, dst)
		}
	}
	return atomicfile.Copy(src, dst)
}

// isSharedLib reports whether name is a shared library a build binary may
// link against: libfoo.so and libfoo.so.1 on Linux, libfoo.dylib on macOS.
func isSharedLib(name string) bool {
	return strings.HasSuffix(name, ".so") || strings.Contains(name, ".so.") ||
		strings.HasSuffix(name, ".dylib")
}
