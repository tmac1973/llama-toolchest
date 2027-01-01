package api

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/tmac1973/llama-toolchest/internal/autotune"
	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/coredump"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/enginenotes"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/filehash"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/llmcall"
	"github.com/tmac1973/llama-toolchest/internal/memreport"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelscope"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/modelupload"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/patchsets"
	"github.com/tmac1973/llama-toolchest/internal/presets"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/recommend"
	"github.com/tmac1973/llama-toolchest/internal/strata"
	"github.com/tmac1973/llama-toolchest/internal/syncmap"
	"github.com/tmac1973/llama-toolchest/web"
)

type Server struct {
	cfg        *config.Config
	configPath string // path the cfg was loaded from; saveConfig writes back here
	version    string // injected by main via SetVersion; "" = dev build
	pages      map[string]*template.Template
	// presetBackfills counts running backfillPresets goroutines, so a
	// test can wait for them before its data directory is removed.
	presetBackfills sync.WaitGroup
	router          chi.Router
	builder         *builder.Builder
	hfClient        *huggingface.Client
	// llm asks a locally served model for structured answers
	// (autoconfigure); see helper_model.go.
	llm *llmcall.Client
	// autoconf tracks the one autoconfigure run allowed at a time.
	autoconf autoconfigState
	// releaseCheck finds whether a newer toolchest release is out, for
	// the sidebar's update badge.
	releaseCheck releaseChecker
	// tuner runs autotune; tuneStore keeps its records.
	tuner     *autotune.Runner
	tuneStore *autotune.Store
	msClient  *modelscope.Client

	// currentBuildEnv reports the GPU toolchain this process is running
	// with, for the Builds page's build-environment comparison. Nil in
	// production, where builder.CurrentBuildEnv is used; a test sets it so
	// "current" is decided by the test rather than by whichever ROCm
	// happens to be installed on the machine running it.
	currentBuildEnv func(backend string) string
	// rocmInstallsFn lists the ROCm installs a build can use. Nil in
	// production (builder.CachedROCmInstalls); tests set it for the same
	// reason as currentBuildEnv.
	rocmInstallsFn func() []builder.ROCmInstall
	// hipconfigUsableFn reports whether a lone install can build through
	// hipconfig (see builder.HipconfigUsable). Nil in production; tests
	// set it so the Builds form's preview doesn't depend on the host.
	hipconfigUsableFn func() bool
	// inContainerFn reports whether toolchest runs inside a container.
	// Nil in production (builder.RunningInContainer); tests set it so the
	// result does not depend on where the tests run.
	inContainerFn func() bool
	// genAutoStartFn replaces autoStartGenInstances when generation is
	// switched on in Settings. Nil in production; tests set it to see the
	// start without launching a backend.
	genAutoStartFn func()
	// forkAutoStartFn replaces autoStartForkInstances when forks are
	// switched on in Settings. Nil in production; tests set it.
	forkAutoStartFn func()
	// forkSwitchMu does for the forks switch what genSwitchMu does for
	// generation.
	forkSwitchMu sync.Mutex
	// genSwitchMu runs the stop after generation is switched off and the
	// start after it is switched on one at a time, so switching it off
	// and on again quickly cannot stop an instance the second one started.
	genSwitchMu sync.Mutex
	// genRigMu is held while the program of a rigging run starts, and while
	// a handler disables, edits or deletes an instance (gen_rig_run.go).
	genRigMu sync.Mutex
	// llmUse counts each LLM's requests in progress, so an unload for a
	// generation backend waits for them (see gen_evict.go).
	llmUse llmUse

	// levels tracks the models whose reasoning effort levels are being read
	// from llama-server (reasoning_levels.go).
	levels reasoningLevelsReads
	// voices does the same for the predefined voices of speech models
	// (tts_voices.go).
	voices reasoningLevelsReads
	// promptCache records the LLM prompt caches saved before an eviction
	// unload, until they are restored (see gen_prompt_cache.go).
	promptCache promptCacheStore
	// defaultState remembers the chat model used last, for the virtual
	// model name (default_model_state.go).
	defaultState *defaultModelState

	// gen holds the generation backends' model sets and instances. Like
	// forks, endpoints and radiance, it is read-only when its file could
	// not be used (storeNotices), and nil only in tests that do not set
	// it.
	gen *generation.Store
	// genSetMu serializes read-modify-write updates of model sets, which
	// download completions make from their own goroutines.
	genSetMu     sync.Mutex
	genDownloads genDownloads
	// hfRepoCache keeps Hugging Face file lists for custom set downloads;
	// hfRepoFake replaces the Hugging Face client for them in tests.
	hfRepoCache syncmap.TTL[string, []modelsource.RepoFile]
	hfRepoFake  hfRepoAPI
	// tagSearches keeps recent searches of Hugging Face by a tag (Radiance
	// and Basalt models); tagSearchFake replaces the search in tests.
	tagSearches   syncmap.TTL[huggingface.TagSearch, []huggingface.TaggedModel]
	tagSearchFake func(ctx context.Context, ts huggingface.TagSearch) ([]huggingface.TaggedModel, error)
	// uploadStores holds the Upload model store, by models directory.
	uploadStores syncmap.Map[string, *modelupload.Store]
	// radianceCardFake replaces the reads of model cards and repo files
	// for a Radiance model's serve settings in tests.
	radianceCardFake func(ctx context.Context, url string) ([]byte, error)

	// forks holds the curated forks' model sets and fork instances.
	forks *forks.Store
	// forkSetMu serializes read-modify-write updates of fork model sets,
	// which download completions make from their own goroutines.
	forkSetMu sync.Mutex
	// forkDownloads holds each fork file group's download, keyed
	// "<fork>/<set>|<first file>" (forkDownloadKey).
	forkDownloads genDownloads
	genMove       genMove
	// genMgr runs the generation backend instances.
	genMgr *generation.Manager
	// forkMgr runs the fork instances.
	forkMgr *forks.Manager
	// forkNotes holds each fork instance's warnings from its last start.
	forkNotes forkStartNotes
	// forkProxy sends API requests for a fork instance to its port.
	forkProxy forkProxies
	// forkUse keeps when each fork instance last took a chat request.
	forkUse forkUse
	// wholeUse counts the requests in flight to Radiance and fork
	// instances, for idle stop and wake (whole_gpu_idle.go).
	wholeUse wholeUse
	// testWakeHold replaces wakeHold, how long a request waits for an
	// instance it woke, when set.
	testWakeHold time.Duration
	// endpoints holds the external endpoints and the model names routed
	// to them.
	endpoints *endpoints.Store
	// endpointProber keeps each endpoint's and Radiance instance's last
	// /v1/models answer.
	endpointProber endpoints.Prober
	// radiance holds the Radiance instances (#746).
	radiance *radiance.Store
	// radianceMgr runs the Radiance containers through engine, the
	// container engine's API; engine is nil when no socket answered at
	// startup, with engineErr saying why.
	radianceMgr *radiance.Manager
	engine      radiance.Engine
	engineErr   error
	// radianceSwitchMu runs the Radiance switch's stops and starts one
	// at a time; radianceSwitchFn replaces them in tests.
	radianceSwitchMu sync.Mutex
	radianceSwitchFn func(on bool)
	// radianceTagsFn replaces the Docker Hub tag list in tests;
	// radianceTagState remembers a failed lookup.
	radianceTagsFn   func(context.Context) ([]containerapi.Tag, error)
	radianceTagState radianceTagCache
	// radianceDigests are the builds that registries have of the images of
	// instances, and cardDigests those of the images that model cards name.
	radianceDigests, cardDigests imageDigests
	// radianceSaves are the Radiance dialog's saves in progress.
	radianceSaves saveJobs[*radianceSaveJob]
	// ktq reads the releases of the radiance-ktq plugin set. ktqBuilds
	// keeps its list of builds. By tag, ktqManifests is what each release
	// says of its archive, and ktqErrs why one could not be unpacked, which
	// the downloader does not know: for it, the download is complete.
	// ktqStartMu starts one download at a time. ktqUnpackFn replaces the
	// unpacking in tests.
	ktq          radiance.KTQClient
	ktqBuilds    imageTags[radiance.KTQBuild]
	ktqManifests syncmap.Map[string, radiance.KTQManifest]
	ktqErrs      syncmap.Map[string, string]
	ktqStartMu   sync.Mutex
	ktqUnpackFn  func(archive, destRoot, name string) error
	// radianceDLs are the Radiance model downloads started since start.
	radianceDLs radianceDownloads
	// radianceNeeds is what the headers of files on Hugging Face say, by the
	// SHA-256 of the file.
	radianceNeeds syncmap.Map[string, radianceHeader]
	// radianceFits are the KV cache sizes seen in running instances.
	radianceFits radianceFits
	// radConvert holds conversion jobs, saved calibrations, and custom corpora.
	radConvert       *radconvert.Store
	radConvertCoord  *radConvertGPUCoord
	radConvertRunner *radconvert.Runner
	radConvertPubs   convertPublishTracker
	// basalt holds the Basalt instances (#1010). basaltEngine runs them,
	// with the containers in basaltMgr.
	basalt       *basalt.Store
	basaltEngine *managedEngine[basalt.Instance]
	basaltMgr    *process.Instances
	// basaltDLs are the Basalt model downloads started since start, by the
	// pack's path.
	basaltDLs syncmap.Map[string, basaltDownload]
	// basaltTags keeps the published tags of the Basalt image.
	basaltTags *imageTags[string]
	// closedNets are the container networks where toolchest does not answer.
	closedNets closedNetworks

	// strata holds the Strata instances (#1046). strataEngine runs them.
	strata       *strata.Store
	strataEngine *managedEngine[strata.Instance]
	// strataLibrary is what Strata says of the model files on the disk, and
	// strataFiles is who uses the files that it made from them.
	// strataImage is the pull of the first image.
	strataLibrary strataLibrary
	// strataURLs are the addresses of the servers that toolchest calls
	// without a published port (strata.Direct), by instance.
	strataURLs  syncmap.Map[string, string]
	strataFiles strataFiles
	strataImage strataImagePull
	// strataDLs are the downloads for Strata started since start, by
	// strataTarget.Key.
	strataDLs syncmap.Map[string, strataDownload]
	// strataPreviews are what Strata says of the files of Hugging Face
	// repos, by its image and the files.
	strataPreviews syncmap.TTL[string, []strata.Found]
	// testBasalt and testStrata change how tests run those instances, and
	// testManaged adds engines to the managed ones.
	testBasalt  managedTest
	testStrata  managedTest
	testManaged []anyManagedEngine
	// upstreamVideos maps /v1/videos job IDs to the model that made them
	// (upstream_videos.go).
	upstreamVideos upstreamVideoJobs
	// traffic sends proxied requests to the live traffic viewer while
	// one is open.
	traffic trafficTap
	// testForkHostInfo replaces this host's RAM, CPU and GPU details in
	// the fork needs checks. Nil in production; tests set it.
	testForkHostInfo *forks.HostInfo
	// genMeasure holds each instance's last measured-test-run error.
	genMeasure genMeasureState
	// genProcVRAM caches per-process VRAM readings briefly.
	genProcVRAM procVRAMCache
	// genQueue lets one image or music job run per GPU at a time.
	genQueue *generation.Queue
	// genMusic holds the music jobs, kept on disk across restarts.
	genMusic jobStore[musicJob]
	// genSound holds the sound-effect jobs, kept on disk across restarts.
	genSound jobStore[soundJob]
	// gen3D holds the 3D model jobs, kept on disk across restarts.
	gen3D jobStore[model3DJob]
	// genRigJobs holds the rig jobs, kept on disk across restarts.
	genRigJobs jobStore[rigJob]
	// glbTurn is taken by everything that reads a 3D model from outside.
	glbTurn glbTurn
	// gen3DWorked is, per 3D instance, the process ID of the server that
	// last worked on a model (keeps3DMemory).
	gen3DWorked sync.Map
	// closing is set when the server shuts down: no generation instance
	// starts after that.
	closing atomic.Bool
	// streams ends the open event streams when the server shuts down.
	streams streamEnd
	// aceMusicCleaned is, per ACE Music instance, the start time of the
	// run whose library was last cleaned (cleanAceMusicLibrary).
	aceMusicCleaned   map[string]time.Time
	aceMusicCleanedMu sync.Mutex
	// genImageJobs holds the image jobs, kept on disk across restarts.
	genImageJobs jobStore[imageJob]
	// genVideoJobs holds the video jobs, kept on disk across restarts,
	// at most videoJobMax finished ones.
	genVideoJobs jobStore[videoJob]
	// genVUpscaleJobs holds the video upscale jobs, kept on disk across
	// restarts, at most videoJobMax finished ones.
	genVUpscaleJobs jobStore[vupscaleJob]

	// probeCache memoizes remote GGUF header probes, keyed by source,
	// repo and file. A published file's layout does not change, so the
	// answer is good for the life of the process.
	probeMu    sync.RWMutex
	probeCache map[string]modelsource.ProbeResult

	// metaCache holds the model descriptions read from remote GGUF
	// headers, which the Download Models Fit column plans from. Nil in
	// tests that do not set it, which then read every header afresh.
	metaCache *modelsource.MetaCache

	// recommend builds and keeps the "Find recommended models" list.
	recommend *recommend.Engine
	// pendingSeeds holds, by download ID, the context class a download
	// started from a recommendation was suggested for, so the finished
	// model can start with the planned settings. Downloads are not kept
	// across a restart, and neither is this.
	seedMu       sync.Mutex
	pendingSeeds map[string]models.ContextClass

	// otherVRAM is the GPU memory other programs hold, which plans leave
	// alone (see other_vram.go).
	otherVRAM otherVRAMState

	// testHardware replaces the system monitor's machine in hardware(),
	// for tests that plan against a known one. Nil in production.
	testHardware *models.Hardware
	// testGPUReadings replaces the system monitor's GPU readings in
	// gpuReadings, for tests of the real free-memory check. Nil in
	// production.
	testGPUReadings func() []monitor.GPUInfo
	// testVulkanDevices replaces monitor.VulkanDevices, for tests of what
	// a Vulkan build of llama.cpp sees. Nil in production.
	testVulkanDevices func(env []string) ([]monitor.VulkanDevice, error)
	// testMeasureTimeout replaces measureTimeout, for a test of a
	// measurement that ends at its time limit. Zero in production.
	testMeasureTimeout time.Duration
	// test3DTimeout replaces model3DTimeout, for a test of a 3D job that
	// never ends.
	test3DTimeout time.Duration
	// testRigTimeout replaces rigTimeout, for a test of a rig job that never
	// ends.
	testRigTimeout time.Duration

	// memoryMode is how the running router shares GPU memory between
	// LLMs, fixed at its start (llm_room.go). llmLoadMu keeps loads in
	// toolchest memory mode apart: one at a time, from the first room
	// check until the router lists the model as loading.
	memoryMode atomic.Int32
	llmLoadMu  sync.Mutex

	// detailCache holds a repository's file list for long enough to serve
	// one page: the listing and the deferred request that fills in its
	// VRAM figures both need it, and fetching twice per click would double
	// the calls made against a host that rate-limits.
	detailCache syncmap.TTL[string, *modelsource.Detail]
	// projectors caches where each repository's vision projector is,
	// for models whose own repository has none (projector.go).
	// findProjector replaces the HuggingFace lookup, for tests.
	projectors    syncmap.TTL[string, projectorEntry]
	findProjector func(ctx context.Context, repo, base string) (*huggingface.ProjectorRepo, error)
	// hashes holds the SHA-256 of downloaded files, which the Update
	// button on a model card compares with the repository's.
	hashes *filehash.Store
	// updates holds each model's update check, by registry id; see
	// model_update.go. Kept in memory only.
	updatesMu   sync.Mutex
	updates     map[string]*modelUpdate
	downloader  *huggingface.Downloader
	registry    *models.Registry
	presets     *presets.Fetcher
	process     *process.Manager
	monitor     *monitor.Monitor
	bench       *benchmark.Store
	jobs        *benchmark.JobQueue
	dirtyModels map[string]bool // models whose config changed since last load
	// runningConfigs holds a value-copy of each model's launch config at the
	// time the router last started, so /api/models/{id}/info can report the
	// live value of any restart-requiring field separately from a config
	// edit that hasn't been picked up yet (the router reads preset.ini only
	// at startup). Populated by startRouter, cleared by Stop.
	// stateMu guards runningConfigs and dirtyModels. They used to be
	// touched only from HTTP handlers, but the benchmark queue now
	// restarts the router once per cell from its own goroutine, and a
	// concurrent map read/write is a fatal runtime error that would take
	// the whole process down rather than failing one request.
	stateMu        sync.RWMutex
	runningConfigs map[string]*models.ModelConfig
	// routerBuild is the build id the router was last started with.
	// Distinct from cfg.ActiveBuild, which is the user's saved choice: a
	// job launches other builds without changing that.
	routerBuild string
	// cfgMu serializes access to cfg and its persistence. The benchmark
	// queue and the Settings handlers both write config fields, and two
	// interleaved saveConfig calls could otherwise serialize a
	// half-updated struct and lose one side's changes.
	cfgMu sync.Mutex

	// env is the JobEnv handed to the queue, kept so interactive handlers
	// can ask whether a job currently controls the router.
	env *jobEnv

	// memory records what each load actually allocated, read off the
	// router's log stream by watchRouterMemory. Distinct from the VRAM
	// estimate everywhere else in the UI: this is measurement, and it
	// exists only for models that have been loaded since the server
	// started. See internal/api/memory_measured.go.
	memory *memreport.Collector

	// notes keeps the router's starts, loads, crashes and unloads, each
	// model's requests, and the generation instances' starts and ends,
	// in <data>/engine-notes.json. Nil when the
	// file could not be opened. notesOpen is what the log reader last saw
	// loaded, and notesJob the job that last started the router; see
	// engine_notes.go.
	notes     *enginenotes.Store
	notesOpen atomic.Pointer[[]enginenotes.OpenInstance]
	notesJob  atomic.Pointer[jobRef]
	// pendingUnloads keeps why toolchest asked the router to unload a
	// model, by router name, until the log reports the unload
	// (noteUnloadReason).
	pendingUnloadsMu sync.Mutex
	pendingUnloads   map[string]pendingUnload
	// instanceJobs keeps the job that held the router when an instance
	// loaded, by the instance's port, until the instance ends
	// (instanceJob).
	instanceJobsMu sync.Mutex
	instanceJobs   map[string]*jobRef
	// genNotesOpen holds the generation instances loaded now, by id, for
	// engine notes' time-loaded figures (gen_engine_notes.go).
	genNotesOpenMu sync.Mutex
	genNotesOpen   map[string]enginenotes.OpenInstance
}

// jobEnv returns the benchmark job environment, if wired.
func (s *Server) jobEnv() (*jobEnv, bool) {
	return s.env, s.env != nil
}

// withConfig runs fn with the config lock held, so a mutation and its
// persistence are atomic with respect to other writers.
func (s *Server) withConfig(fn func()) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	fn()
}

// setRunningBuild records the build the router was last launched with.
func (s *Server) setRunningBuild(id string) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.routerBuild = id
}

// runningBuild returns the build the router is actually serving, which
// differs from the user's saved selection while a job runs.
func (s *Server) runningBuild() string {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.routerBuild
}

// activeBuild reads the selected build under lock.
func (s *Server) activeBuild() string {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.cfg.ActiveBuild
}

// Settings and a backup restore change config fields while requests read
// them, so code outside cfgMu reads them through these getters or a
// cfgCopy. Code that already holds cfgMu (the Settings save, the restore)
// reads s.cfg directly: the mutex is not reentrant.

// cfgCopy returns a copy of the config taken under cfgMu, for code that
// reads several settings, such as a page handler. Its maps and slices are
// shared with the live config; writers replace them rather than editing
// them in place, so the copy stays as it was.
func (s *Server) cfgCopy() config.Config {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return config.Config{}
	}
	return s.cfg.Clone()
}

// generationOn reports whether generation is switched on in Settings.
func (s *Server) generationOn() bool {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.cfg != nil && s.cfg.GenerationEnabled
}

// forksOn reports whether llama.cpp forks are switched on in Settings.
func (s *Server) forksOn() bool {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.cfg != nil && s.cfg.ForksEnabled
}

// forkOn reports whether the fork with this ID is switched on in
// Settings: forks are on and this fork is not switched off.
func (s *Server) forkOn(id string) bool {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return s.cfg != nil && s.cfg.ForkOn(id)
}

// apiKey returns the API key for /v1, "" when none is set.
func (s *Server) apiKey() string {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return ""
	}
	return s.cfg.APIKey
}

// llamaPort returns the port llama-server listens on.
func (s *Server) llamaPort() int {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return 0
	}
	return s.cfg.LlamaPort
}

// routerBaseURL is the address of the llama-server router, without a
// trailing slash.
func (s *Server) routerBaseURL() string {
	return "http://localhost:" + strconv.Itoa(s.llamaPort())
}

// externalURL returns the URL the dashboard links are built from.
func (s *Server) externalURL() string {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if s.cfg == nil {
		return ""
	}
	return s.cfg.ExternalURL
}

// setRunningConfigs replaces the launch-config snapshot under lock.
func (s *Server) setRunningConfigs(m map[string]*models.ModelConfig) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.runningConfigs = m
}

// runningConfigFor returns the launch config recorded for a model.
func (s *Server) runningConfigFor(id string) (*models.ModelConfig, bool) {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	cfg, ok := s.runningConfigs[id]
	return cfg, ok
}

// enabledSinceStart returns those of ids that are turned on now but were
// not in the running router's preset: off, or not registered, when it
// last started. The router reads its preset only at startup, so it answers
// 404 for these until it restarts — the Models page's PendingEnable
// restart icon, for a job's models.
func (s *Server) enabledSinceStart(ids []string) []string {
	s.stateMu.RLock()
	running := s.runningConfigs
	s.stateMu.RUnlock()
	var out []string
	for _, id := range ids {
		cfg, err := s.registry.GetConfig(id)
		if err != nil || !cfg.Enabled {
			continue
		}
		if was, ok := running[id]; !ok || !was.Enabled {
			out = append(out, id)
		}
	}
	return out
}

// markDirty / isDirty / clearDirty guard the pending-reload set.
func (s *Server) markDirty(id string) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.dirtyModels[id] = true
}

func (s *Server) isDirty(id string) bool {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.dirtyModels[id]
}

func (s *Server) clearDirty() {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.dirtyModels = make(map[string]bool)
}

// SetVersion records the build's version string. main.go calls this with
// the ldflags-injected `version` package var so the sidebar can display
// "v1.2.3" or "dev-<sha>" depending on the build. Must be called before
// the first page render.
func (s *Server) SetVersion(v string) { s.version = v }

// Shutdown releases server-owned resources that outlive the HTTP listener.
// Today that's the child llama-server router and the generation backends:
// without this, the cgroup keeps them alive until systemd's TimeoutStopSec
// fires SIGKILL. Generation jobs stop being saved first (jobStore.close).
// It also ends the open event streams, which the HTTP server waits for.
func (s *Server) Shutdown() {
	s.streams.end()
	// A job whose backend stops gives its GPU to the next one waiting,
	// which would start its backend again.
	s.closing.Store(true)
	s.genMusic.close()
	s.genSound.close()
	s.gen3D.close()
	s.genRigJobs.close()
	s.genImageJobs.close()
	s.genVideoJobs.close()
	s.genVUpscaleJobs.close()
	s.stopAllGen()
	s.forkMgr.StopAll()
	for _, e := range s.managedEngines() {
		e.stopAll()
	}
	if s.radConvertRunner != nil {
		s.radConvertRunner.Stop()
	}
	if err := s.process.Stop(); err != nil {
		// "router not running" is the expected case when nothing was started.
		slog.Warn("failed to stop the router during shutdown", "error", err)
	}
	// After the router, so its last lines are recorded first.
	if s.notes != nil {
		if err := s.notes.Close(); err != nil {
			slog.Warn("engine notes not saved during shutdown", "error", err)
		}
	}
}

func NewServer(cfg *config.Config, configPath string) *Server {
	mon := monitor.New(3 * time.Second)
	mon.Start()

	bld := builder.NewBuilder(cfg.DataDir)
	s := &Server{
		cfg:            cfg,
		configPath:     configPath,
		builder:        bld,
		hfClient:       huggingface.NewClient(cfg.HFToken),
		msClient:       modelscope.NewClient(cfg.MSToken),
		downloader:     huggingface.NewDownloader(cfg.DataDir, cfg.ModelsPath(), cfg.HFToken),
		registry:       models.NewRegistry(cfg.DataDir, cfg.ModelsPath()),
		presets:        presets.NewFetcher(filepath.Join(cfg.DataDir, "cache", "presets"), cfg.HFToken),
		metaCache:      modelsource.NewMetaCache(filepath.Join(cfg.DataDir, "cache", "gguf-meta")),
		process:        process.NewManager(),
		monitor:        mon,
		bench:          benchmark.NewStore(cfg.DataDir, builderResolver(bld)),
		dirtyModels:    make(map[string]bool),
		runningConfigs: make(map[string]*models.ModelConfig),
		memory:         memreport.NewCollector(),
		hashes:         filehash.Open(filepath.Join(cfg.DataDir, "cache", "file-hashes.json")),
		updates:        make(map[string]*modelUpdate),
		defaultState:   loadDefaultModelState(filepath.Join(cfg.DataDir, "default-model.json")),
		ktq:            radiance.KTQClient{Site: radiance.KTQSite},

		radianceDigests: imageDigests{read: containerapi.RemoteDigest},
		cardDigests:     imageDigests{read: containerapi.PublicDigest},
	}
	s.downloader.SetHashStore(s.hashes)
	// The downloads a restart stopped, read before anything starts a
	// download and writes the list again; they start below (#987).
	interrupted := s.downloader.Interrupted()
	bld.OnChange = s.refreshRecipes
	s.refreshRecipes()
	s.genMgr = generation.NewManager()
	s.forkMgr = forks.NewManager()
	s.genVideoJobs.max = videoJobMax
	s.genVUpscaleJobs.max = videoJobMax
	s.genMusic.onRemove = s.dropAceMusicSong
	s.genQueue = generation.NewQueue()
	s.gen = generation.Load(cfg.DataDir)
	s.forks = forks.Load(cfg.DataDir)
	s.endpoints = endpoints.Load(cfg.DataDir)
	s.endpointProber.Path = filepath.Join(cfg.DataDir, "cache", "endpoint-models.json")
	s.initRadiance(cfg.DataDir)
	s.initRadConvert(cfg.DataDir)
	s.removeLeftoverContainers("ACE Music", generation.LabelGenInstance)
	s.initBasalt(cfg.DataDir)
	s.initStrata(cfg.DataDir)
	for _, reason := range s.storeNotices(true) {
		slog.Warn("settings store is read-only", "reason", reason)
	}
	// Before the watchers below start: they ask whether a job holds the
	// router.
	s.env = newJobEnv(s)
	s.jobs = benchmark.NewJobQueue(s.bench, s.env)
	s.startGenMove()
	// Subscribes to the router log for the life of the process. Started
	// before anything can launch the router, so no load goes unwatched.
	go s.watchRouterMemory()
	if notes, err := enginenotes.Open(filepath.Join(cfg.DataDir, "engine-notes.json"), time.Now); err != nil {
		slog.Error("engine notes not opened", "error", err)
	} else {
		s.notes = notes
	}
	go s.watchEngineNotes()
	go s.watchOtherVRAM()
	s.openGenJobs()
	go s.watchGenJobs()
	go s.watchIdleStop()
	s.downloader.SetOnComplete(s.onDownloadComplete)
	// The downloader is source-agnostic apart from URL construction and
	// auth; teach it where ModelScope files live so a download started
	// against that source resolves correctly.
	s.downloader.RegisterProvider(modelsource.SourceModelScope, huggingface.Provider{
		URL:   s.msClient.DownloadURL,
		Token: cfg.MSToken,
	})
	s.registerKTQSource()
	s.registry.BackfillGGUFMeta()
	if n := s.registry.BackfillSpecAssist(); n > 0 {
		slog.Info("migrated draftless speculative configs", "configs", n)
	}
	if n := s.registry.DeduplicateModels(); n > 0 {
		slog.Info("removed duplicate model entries", "count", n)
	}
	if n := s.registry.ScanModels(); n > 0 {
		slog.Info("discovered models on disk", "count", n)
	}
	// Fetch sampling presets for models that have never been attempted —
	// pre-existing registry records and files ScanModels just found.
	s.startPresetBackfill()
	if n := s.registry.AutoDetectMMProj(); n > 0 {
		slog.Info("auto-detected mmproj files", "count", n)
	}
	// Runs unconditionally rather than only inside ScanModels: a head the
	// backfill just dropped leaves its main model with no MtpPath, and a
	// scan that finds nothing new would not re-attach it.
	s.adoptExistingHelper()

	if n := s.registry.AutoDetectMTP(); n > 0 {
		slog.Info("auto-detected MTP drafter heads", "count", n)
	}
	// Before the router can start, so its first preset has the placement.
	s.placeEmbeddingModels()
	if orphans := s.registry.FindOrphans(); len(orphans) > 0 {
		for _, m := range orphans {
			slog.Warn("model file missing", "model", m.ID, "path", m.FilePath)
		}
	}
	s.scanStrataLibrary()
	s.pages = s.parseTemplates()
	// Builds made before the architecture list was recorded get it from
	// the checkout's history; a git call per build, so off the startup path.
	go bld.BackfillArchs()
	// VRAM estimates made before any plan asks for the hardware (the
	// model list, the GPU map) use the active build's backend and version too.
	models.SetVRAMBuild(buildTarget(s.resolveActiveBuild()))
	models.SetVRAMDraftSharing(process.DraftSharingOn(s.cfg.RuntimeEnvPairs()))
	s.recommend = s.newRecommendEngine(filepath.Join(cfg.DataDir, "cache", "recommend"))
	s.llm = &llmcall.Client{Backend: &helperBackend{s: s}, HTTP: &http.Client{Timeout: 5 * time.Minute}}
	s.tuneStore = autotune.NewStore(cfg.DataDir)
	s.tuner = autotune.NewRunner(autotune.Deps{
		Store: s.tuneStore, Runs: s.bench, Jobs: s.jobs, Registry: s.registry,
		ActiveBuild: func() string {
			if b := s.resolveActiveBuild(); b != nil {
				return b.ID
			}
			return ""
		},
		Hardware:           s.autotuneHardware,
		PerfCores:          func() int { return s.hardware().PerfCores },
		MoECache:           s.autotuneMoECache,
		TensorSplitRefused: s.tensorSplitRefused,
		MoECacheCPUShare:   func() bool { return s.activeTarget().MoECacheCPUShareOption() },
		Busy:               s.gpuBusyReason,
		ReleaseGPUs:        s.env.ReleaseGPUs,
	})
	// A run finished by an older version may have measured its fastest
	// settings and saved none of them. The measurements are still in its
	// record, so they are turned into profiles here, once.
	s.tuner.SaveUnsavedWinners()
	s.router = s.buildRouter()

	if len(interrupted) > 0 {
		go func() {
			time.Sleep(resumeDelay)
			s.resumeInterruptedDownloads(interrupted)
		}()
	}

	if cfg.AutoStart {
		go func() {
			// Small delay so the HTTP listener is up and log subscribers
			// can attach before the router spews its startup output.
			time.Sleep(500 * time.Millisecond)
			if err := s.startRouter(); err != nil {
				slog.Warn("failed to auto-start the inference server", "error", err)
			} else {
				slog.Info("auto-started inference server")
			}
			s.autoStartGenInstances(true)
			s.autoStartForkInstances(true)
			s.startRadiance(true)
			for _, e := range s.managedEngines() {
				e.autoStart(true)
			}
		}()
	} else {
		go func() {
			s.autoStartGenInstances(false)
			s.autoStartForkInstances(false)
			s.startRadiance(false)
			for _, e := range s.managedEngines() {
				e.autoStart(false)
			}
		}()
	}

	return s
}

// templateFuncs builds the custom function map the templates are
// parsed with. Split out of parseTemplates so tests can parse the same
// template set with the same functions instead of a hand-copied
// duplicate: a template referencing a func the copy lacked failed the
// WHOLE partial set's parse, which surfaced as a dozen unrelated render
// tests breaking at once and left renderPartial silently writing
// nothing in production.
//
// Only vramFit reads live server state; a test may replace that one and
// inherit the rest.
func (s *Server) templateFuncs() template.FuncMap {
	return template.FuncMap{
		"divGB": models.BytesToGiB,
		// sizeText writes a file size in GiB, or MiB below 1 GiB.
		"sizeText": sizeText,
		// kindLabel and kindTitle name a generation set's kind: "image",
		// "video", "music", "upscale" or "video upscale", and the same with
		// a capital letter.
		"kindLabel": genKindText,
		"kindTitle": func(k generation.BackendKind) string {
			l := genKindText(k)
			return strings.ToUpper(l[:1]) + l[1:]
		},
		// kindProject names the build project that runs a generation kind,
		// e.g. stable-diffusion.cpp.
		"kindProject": kindProject,
		// cssID sanitizes a string so it's safe to use as both an HTML id
		// attribute and a CSS selector (see domID in hf.go).
		"cssID": domID,
		// docsURL gives the full URL of a page on the documentation site,
		// such as {{docsURL "gpu/eviction#modes"}} (see docs_links.go).
		"docsURL": docsURL,
		// groupThousands writes a number with thousands separators.
		"groupThousands": models.GroupDigits,
		// profileCell renders a run's saved profile for the comparison
		// table: the name, "(edited)" when what ran differed from it.
		"profileCell":     benchmark.ProfileCellText,
		"compareCell":     benchmark.CompareCellText,
		"isSamplingField": benchmark.IsSamplingField,
		"hxVals":          hxVals,
		// usesDraftFile and isHeadBasedDraftMode keep the model config
		// panel's speculative-decoding sections on the same mode sets as
		// the code that launches them.
		"usesDraftFile":        models.UsesDraftFile,
		"isHeadBasedDraftMode": models.IsHeadBasedDraftMode,
		// deref turns a pointer like *int / *bool / *string / *float64
		// into its underlying value for templates. Non-pointers pass
		// through; nil pointers return empty string.
		"deref": func(v any) any {
			if v == nil {
				return ""
			}
			rv := reflect.ValueOf(v)
			if rv.Kind() == reflect.Ptr {
				if rv.IsNil() {
					return ""
				}
				return rv.Elem().Interface()
			}
			return v
		},
		"shortSHA": func(s string) string {
			if len(s) > 12 {
				return s[:12]
			}
			return s
		},
		"divf": func(a, b any) float64 {
			af, bf := toFloat64(a), toFloat64(b)
			if bf == 0 {
				return 0
			}
			return af / bf
		},
		"pctOf": func(value, max float64) float64 {
			if max == 0 {
				return 0
			}
			return (value / max) * 100
		},
		// evalScoreText renders a run's capability score in its
		// mode-appropriate form ("PPL 6.234 ±0.04 (100 chunks)",
		// "HellaSwag 77.2% [75.9–78.5] (400)", …). Shared by the
		// results list, job cell matrix, compare table, and run detail
		// so every surface shows the identical string.
		"evalScoreText": func(e *benchmark.EvalScores) string {
			return evalScoreText(e)
		},
		// constCol marks a column of the compare table that every run
		// agrees on. Such a column is hidden until the reader asks for
		// it, because a table wide enough to need sideways scrolling
		// hides the columns that do differ. A nil map means there was
		// nothing to compare (fewer than two runs), so nothing is
		// collapsed.
		"constCol": func(varies map[string]bool, name string) string {
			if varies == nil || varies[name] {
				return ""
			}
			return "bc-const"
		},
		// memText and memDetail render a run's measured footprint: the
		// figure for a table cell, and the breakdown behind it for the
		// cell's tooltip. A run with nothing measured reads as an
		// em-dash, the same as any other absent measurement here — a
		// zero would claim the model used no memory.
		// sweepChips renders a cell's sweep point as one short label per
		// setting. See benchmark.SweepChips for why the speculative
		// value is split rather than shown as it is stored.
		"sweepChips": benchmark.SweepChips,
		"memText":    memText,
		"memDetail":  memDetail,
		// minCardFreeMiB is the free memory every GPU must keep, for the
		// tooltip that explains the run detail's "Least free" line.
		"minCardFreeMiB": func() int { return benchmark.MinCardFreeMiB },
		// evalScoreValue is the comparable magnitude behind evalScoreText,
		// used only for sorting the compare view. Zero for performance
		// runs — the score sort button is hidden in that case.
		"evalScoreValue": func(e *benchmark.EvalScores) float64 {
			return evalScoreValue(e)
		},
		// fmtBytes renders a byte count in binary units (the evaluation
		// data card's dataset and logits sizes).
		"fmtBytes": func(b int64) string { return evaluate.FormatBytes(b) },
		// fmtAge renders an mtime as a relative age ("3 days ago") for
		// the KL logits cache list.
		"fmtAge": func(t time.Time) string {
			return agoText(time.Since(t))
		},
		// add is plain integer addition for template column math.
		"add": func(a, b int) int { return a + b },
		// tern is the classic three-argument conditional.
		"tern": func(cond bool, a, b int) int {
			if cond {
				return a
			}
			return b
		},
		// evalHas reports whether a single run carries capability
		// scores (the template-side form of hasEvalRuns).
		"evalHas": func(e *benchmark.EvalScores) bool { return evalHas(e) },
		// evalSizeText renders a capability preset's run size (task or
		// chunk count, or "full") for the About modal's capability
		// section.
		"evalSizeText": func(p benchmark.Preset) string { return evalSizeText(p) },
		// evalMeaningText renders what the mode's score means, in one
		// line, for the same section.
		"evalMeaningText": func(p benchmark.Preset) string { return evalMeaningText(p) },
		// evalDoc returns the "how to read this score" guidance for a
		// run's mode: headline, reading rules, reference values, and the
		// authoritative link. Returns nil for a mode this build does not
		// recognise, so the template renders nothing rather than wrong
		// guidance.
		"evalDoc": func(mode string) *evalDoc {
			if d, ok := evalDocFor(mode); ok {
				return &d
			}
			return nil
		},
		// evalPresetDoc is the same guidance keyed by preset, for the
		// About modal's capability table.
		"evalPresetDoc": func(p benchmark.Preset) *evalDoc {
			if d, ok := evalDocForPreset(p); ok {
				return &d
			}
			return nil
		},
		// pctBehind is how far a value falls short of the best in the
		// comparison, as a positive percentage. The bar length already
		// shows this, but reading a gap off two bar lengths is guesswork
		// once there are more than a handful.
		"pctBehind": func(value, max float64) float64 {
			if max <= 0 || value >= max {
				return 0
			}
			return (max - value) / max * 100
		},
		"vramFit": func(estimatedGB float64) string {
			// The same cards the fit planner uses: an integrated GPU is
			// left out when a dedicated one exists. Counting it made a
			// 16 GB card plus an iGPU read as "fits in 2 GPUs".
			cards := models.PlanCards(s.hardware())
			numGPUs := len(cards)
			perGPU := 32.0 // fallback
			if numGPUs > 0 {
				// What each card leaves free of other programs' use and
				// generation reservations.
				avail := func(c models.GPUSpec) float64 { return float64(c.UsableMiB()) / 1024.0 }
				perGPU = avail(cards[0])
				for _, c := range cards[1:] {
					perGPU = min(perGPU, avail(c))
				}
			} else {
				numGPUs = 1
			}
			// Default to layer mode (no tensor parallelism) for rough estimates
			return models.VRAMFitLabel(estimatedGB, perGPU, numGPUs, 0)
		},
		// sourceModelURL is the repository page for a model, asked of that
		// source's own client so each host spells its own URLs. Empty when
		// the id isn't a linkable owner/name pair, which is how the
		// templates decide whether to render a link at all.
		"sourceModelURL": func(source, modelID string) string {
			return s.sourceClient(source).ModelURL(modelID)
		},
		"sourceName": func(source string) string {
			if modelsource.NormalizeSource(source) == modelsource.SourceModelScope {
				return "ModelScope"
			}
			return "HuggingFace"
		},
		"radianceOn": func() bool { return s.radianceOn() },
		"mul100":     func(v float64) float64 { return v * 100 },
		"version": func() string {
			v := s.version
			if v == "" || v == "dev" {
				return "dev"
			}
			// Released versions (e.g. "1.2.3") get a "v" prefix; dev builds
			// from goreleaser's --snapshot or the host_build_binary path
			// already include the marker (e.g. "dev-abc1234" or
			// "1.2.3-snapshot+abc1234") and read fine without one.
			if strings.HasPrefix(v, "dev") || strings.Contains(v, "snapshot") {
				return v
			}
			return "v" + v
		},
	}
}

// parseTemplates parses the layout+partials as a base, then clones it
// per page so each page's {{define "content"}} doesn't collide.
func (s *Server) parseTemplates() map[string]*template.Template {
	base := template.Must(template.New("").Funcs(s.templateFuncs()).ParseFS(web.Templates,
		"templates/layout.html",
		"templates/partials/*.html",
	))

	pages := map[string]*template.Template{}
	pageFiles := []string{
		"builds.html",
		"models.html",
		"models_browse.html",
		"convert.html",
		"benchmarks.html",
		"service.html",
		"server.html",
		"settings.html",
		"help.html",
		"home.html",
		"visualize.html",
	}
	for _, pf := range pageFiles {
		clone := template.Must(base.Clone())
		pages[pf] = template.Must(clone.ParseFS(web.Templates, "templates/"+pf))
	}
	return pages
}

func (s *Server) Router() http.Handler {
	return s.router
}

func (s *Server) buildRouter() chi.Router {
	r := chi.NewRouter()
	r.Use(requestLogger)
	r.Use(s.streams.middleware)
	r.Use(middleware.Recoverer)
	r.Use(crossOriginProtection)
	r.Use(middleware.Compress(5))

	// Static assets (htmx, Pico CSS)
	staticFS, _ := fs.Sub(web.Static, "static")
	r.Handle("/static/*", http.StripPrefix("/static/",
		http.FileServer(http.FS(staticFS))))

	// Page routes (server-rendered HTML). / is the phone launcher;
	// a wide window leaves it for /server.
	r.Get("/", s.handleIndex)
	r.Get("/builds", s.handleBuildsPage)
	r.Get("/models", s.handleModelsPage)
	r.Get("/models/browse", s.handleModelsBrowsePage)
	r.Get("/convert", s.handleConvertPage)
	r.Get("/benchmarks", s.handleBenchmarksPage)
	r.Get("/benchmarks/visualize", s.handleVisualizePage)
	r.Get("/server", s.handleServerPage)
	r.Get("/settings", s.handleSettingsPage)
	r.Get("/help", s.handleHelpPage)

	// API reference (apidocs.go)
	r.Get("/docs/api", s.handleAPIDocsPage)
	r.Get("/openapi.json", s.handleOpenAPIJSON)
	r.Get("/openapi.yaml", s.handleOpenAPIYAML)

	// Dashboard API (outside /api group, htmx-only)
	r.Get("/api/dashboard", s.handleDashboard)
	r.Get("/api/engine-tabs", s.handleEngineTabs)

	// API routes
	r.Route("/api", func(r chi.Router) {
		r.Get("/release-check", s.handleReleaseCheck)
		r.Route("/builds", func(r chi.Router) {
			r.Get("/", s.handleListBuilds)
			r.Post("/", s.handleTriggerBuild)
			r.Get("/backends", s.handleListBackends)
			r.Get("/refs", s.handleListRefs)
			r.Get("/options", s.handleProfileOptions)
			r.Get("/flag-presets", s.handleFlagPresetRow)
			r.Post("/flag-presets", s.handleSaveFlagPreset)
			r.Post("/flag-presets/delete", s.handleDeleteFlagPreset)
			r.Get("/active-log", s.handleActiveBuildLog)
			r.Get("/start/{token}/logs", s.handleBuildStartLogs)
			r.Get("/{id}/logs", s.handleBuildLogs)
			r.Get("/{id}/info", s.handleBuildInfo)
			r.Delete("/{id}", s.handleDeleteBuild)
		})
		r.Get("/backup", s.handleBackupExport)
		r.Post("/restore", s.handleRestore)
		r.Post("/backup/pending/discard", s.handleDiscardPending)
		r.Get("/gpu-map", s.handleGPUMap)
		r.Get("/agent-configs", s.handleAgentConfigs)
		r.Get("/agent-configs/{agent}", s.handleAgentConfigDownload)
		r.Route("/benchmark-jobs", func(r chi.Router) {
			r.Get("/", s.handleListJobs)
			r.Post("/", s.handleCreateJob)
			r.Get("/form", s.handleJobForm)
			r.Get("/version", s.handleJobListVersion)
			r.Post("/delete", s.handleBulkDeleteJobs)
			r.Get("/{id}", s.handleGetJob)
			r.Put("/{id}", s.handleUpdateJob)
			r.Delete("/{id}", s.handleDeleteJob)
			r.Post("/{id}/cancel", s.handleCancelJob)
			r.Post("/{id}/retry-failed", s.handleRetryFailedCells)
			r.Get("/{id}/progress", s.handleJobProgress)
			r.Get("/{id}/export", s.handleExportJob)
		})
		r.Route("/benchmarks", func(r chi.Router) {
			r.Get("/", s.handleListBenchmarks)
			r.Post("/", s.handleStartBenchmark)
			r.Get("/about", s.handleBenchmarksAbout)
			r.Get("/form", s.handleBenchmarkForm)
			r.Get("/compare", s.handleCompareBenchmarks)
			r.Get("/export", s.handleExportBenchmarks)
			r.Get("/eval-data", s.handleEvalData)
			r.Get("/visualize", s.handleVisualizeData)
			r.Post("/eval-data/delete-logits", s.handleDeleteKLLogits)
			r.Delete("/batch-delete", s.handleBatchDeleteBenchmarks)
			r.Get("/{id}", s.handleGetBenchmark)
			r.Delete("/{id}", s.handleDeleteBenchmark)
			r.Get("/{id}/use", s.handleBenchUseForm)
			r.Post("/{id}/use", s.handleBenchUseSave)
		})
		r.Get("/timings", s.handleTimings)
		r.Get("/timings/{model_id}", s.handleTimings)
		r.Post("/timings/reset", s.handleTimingsReset)
		r.Route("/models", func(r chi.Router) {
			r.Get("/", s.handleListModels)
			r.Get("/embeddings", s.handleListEmbeddingModels)
			r.Get("/rerankers", s.handleListRerankModels)
			r.Get("/helpers", s.handleListHelperModels)
			r.Post("/helpers/remove", s.handleRemoveHelperFromList)
			r.Post("/scan", s.handleScanModels)
			r.Get("/uploads", s.handleUploadPartials)
			r.Post("/uploads/plan", s.handleUploadPlan)
			r.Put("/uploads/file", s.handleUploadFile)
			r.Post("/uploads/finish", s.handleUploadFinish)
			r.Post("/uploads/discard", s.handleUploadDiscard)
			r.Get("/embedding-presets", s.handleEmbeddingPresets)
			r.Post("/embedding-presets/download", s.handleDownloadEmbeddingPreset)
			r.Get("/rerank-presets", s.handleRerankPresets)
			r.Post("/rerank-presets/download", s.handleDownloadRerankPreset)
			r.Get("/speech-presets", s.handleSpeechPresets)
			r.Post("/speech-presets/download", s.handleDownloadSpeechPreset)
			r.Get("/decision-presets", s.handleDecisionPresets)
			r.Post("/decision-presets/download", s.handleDownloadDecisionPreset)
			r.Get("/{id}", s.handleGetModel)
			r.Get("/{id}/info", s.handleModelInfo)
			r.Delete("/{id}", s.handleDeleteModel)
			r.Put("/{id}/activate", s.handleActivateModel)
			r.Delete("/{id}/activate", s.handleDeactivateModel)
			r.Put("/{id}/enable", s.handleModelEnable)
			r.Post("/{id}/update/check", s.handleModelUpdateCheck)
			r.Get("/{id}/update", s.handleModelUpdateStatus)
			r.Post("/{id}/update", s.handleModelUpdateApply)
			r.Delete("/{id}/update", s.handleModelUpdateDismiss)
			r.Get("/{id}/config", s.handleGetModelConfig)
			r.Put("/{id}/config", s.handleUpdateModelConfig)
			r.Get("/{id}/projector-sources", s.handleProjectorSources)
			r.Post("/{id}/projector-download", s.handleProjectorDownload)
			r.Get("/{id}/autotune", s.handleAutotuneDialog)
			r.Post("/{id}/autotune", s.handleAutotuneStart)
			r.Post("/{id}/autotune/estimate", s.handleAutotuneEstimate)
			r.Post("/{id}/autotune/save-current", s.handleAutotuneSaveCurrent)
			r.Get("/{id}/autotune/status", s.handleAutotuneStatus)
			r.Post("/{id}/autotune/cancel", s.handleAutotuneCancel)
			r.Post("/{id}/autotune/resume", s.handleAutotuneResume)
			r.Post("/{id}/autotune/restore", s.handleAutotuneRestore)
			r.Post("/{id}/autotune/use-alternative", s.handleAutotuneUseAlternative)
			r.Get("/{id}/autoconfig", s.handleAutoconfigDialog)
			r.Post("/{id}/autoconfig", s.handleAutoconfigStart)
			r.Get("/{id}/autoconfig/status", s.handleAutoconfigStatus)
			r.Post("/{id}/autoconfig/save", s.handleAutoconfigSave)
			r.Post("/{id}/autoconfig/discard", s.handleAutoconfigDiscard)
			r.Post("/{id}/profiles", s.handleSaveProfile)
			r.Post("/{id}/profiles/apply", s.handleApplyProfile)
			r.Post("/{id}/profiles/delete", s.handleDeleteProfile)
			r.Post("/{id}/refresh-presets", s.handleRefreshPresets)
			r.Post("/{id}/ngram-cache/clear", s.handleClearNgramCache)
			r.Get("/{id}/vram-estimate", s.handleModelVRAMEstimate)
			r.Get("/{id}/vram-corpus", s.handleVRAMCorpus)
		})
		r.Route("/gen/instances", func(r chi.Router) {
			r.Get("/", s.handleGenInstances)
			r.Get("/form", s.handleGenInstanceForm)
			r.Post("/", s.handleGenCreateInstance)
			r.Put("/{id}", s.handleGenEditInstance)
			r.Get("/{id}/form", s.handleGenInstanceEditForm)
			r.Delete("/{id}", s.handleGenDeleteInstance)
			r.Post("/{id}/measure", s.handleGenMeasure)
			r.Put("/{id}/reservation", s.handleGenSetReservation)
			r.Post("/{id}/{action}", s.handleGenInstanceAction)
			r.Get("/{id}/logs", s.handleGenInstanceLogs)
			r.Post("/{id}/sound", s.handleGenSoundCreate)
			r.Post("/{id}/3d", s.handleGen3DCreate)
		})
		r.Route("/gen/sound/jobs/{id}", func(r chi.Router) {
			r.Get("/", s.handleGenSoundGet)
			r.Delete("/", s.handleSoundDelete)
			r.Get("/takes/{n}/audio", s.handleSoundTakeAudio)
		})
		r.Route("/gen/3d/jobs/{id}", func(r chi.Router) {
			r.Get("/", s.handleGen3DGet)
			r.Delete("/", s.handle3DDelete)
			r.Get("/model", s.handleGen3DModel)
		})
		r.Post("/gen/3d/rig/jobs", s.handleRigCreate)
		r.Route("/gen/3d/rig/jobs/{id}", func(r chi.Router) {
			r.Get("/", s.handleGenRigGet)
			r.Delete("/", s.handleRigDelete)
			r.Get("/model", s.handleGenRigModel)
			r.Get("/preview", s.handleGenRigPreview)
		})
		r.Get("/gen/queue/history", s.handleGenQueueHistory)
		r.Route("/gen/models", func(r chi.Router) {
			r.Get("/", s.handleGenModels)
			r.Get("/catalog", s.handleGenCatalog)
			r.Get("/catalog/{id}/details", s.handleGenCatalogDetails)
			r.Post("/catalog/{id}/download", s.handleGenCatalogDownload)
			r.Post("/sets", s.handleGenCreateSet)
			r.Get("/sets/form", s.handleGenSetForm)
			r.Get("/sets/form/fields", s.handleGenSetFormFields)
			r.Get("/sets/form/browse", s.handleGenSetBrowse)
			r.Get("/sets/form/size", s.handleGenSetFormSize)
			r.Get("/files", s.handleGenModelFiles)
			r.Put("/sets/{id}", s.handleGenUpdateSet)
			r.Delete("/sets/{id}", s.handleGenDeleteSet)
			r.Get("/sets/{id}/details", s.handleGenSetDetails)
			r.Post("/sets/{id}/download", s.handleGenSetDownload)
		})
		r.Get("/forks/needs", s.handleForkNeeds)
		r.Get("/forks/preset", s.handleForkPreset)
		r.Route("/forks/instances", func(r chi.Router) {
			r.Get("/", s.handleForkInstances)
			r.Get("/form", s.handleForkInstanceForm)
			r.Post("/", s.handleForkAddInstance)
			r.Put("/{id}", s.handleForkEditInstance)
			r.Delete("/{id}", s.handleForkDeleteInstance)
			r.Post("/{id}/{action}", s.handleForkInstanceAction)
			r.Get("/{id}/logs", s.handleForkInstanceLogs)
		})
		r.Route("/radiance/instances", func(r chi.Router) {
			r.Get("/", s.handleRadianceInstances)
			r.Get("/form", s.handleRadianceForm)
			r.Post("/warnings", s.handleRadianceWarnings)
			r.Post("/merge-settings", s.handleRadianceMergeSettings)
			r.Get("/save/{token}", s.handleRadianceSaveStatus)
			r.Get("/{id}/logs", s.handleRadianceInstanceLogs)
			r.Post("/", s.handleRadianceAddInstance)
			r.Put("/{id}", s.handleRadianceEditInstance)
			r.Delete("/{id}", s.handleRadianceDeleteInstance)
			r.Post("/{id}/update", s.handleRadianceUpdateImage)
			r.Post("/{id}/update-plugins", s.handleRadianceUpdatePlugins)
			r.Post("/{id}/{action}", s.handleRadianceInstanceAction)
		})
		r.Route("/basalt/instances", func(r chi.Router) {
			r.Get("/", s.basaltEngine.handleInstances(s.basaltOn))
			r.Get("/form", s.handleBasaltForm)
			r.Get("/save/{token}", s.basaltEngine.handleSaveStatus)
			r.Post("/", s.basaltEngine.handleAdd)
			r.Put("/{id}", s.basaltEngine.handleEdit)
			r.Delete("/{id}", s.basaltEngine.handleDelete)
			r.Get("/{id}/logs", s.basaltEngine.handleLogs)
			r.Post("/{id}/{action}", s.basaltEngine.handleAction)
		})
		r.Route("/basalt/models", func(r chi.Router) {
			r.Get("/", s.handleBasaltModels)
			r.Delete("/", s.handleBasaltModelDelete)
			r.Get("/catalog", s.handleBasaltModelCatalog)
			r.Get("/repo", s.handleBasaltRepo)
			r.Get("/search", s.handleBasaltModelSearch)
			r.Get("/status", s.handleBasaltModelStatus)
			r.Post("/download", s.handleBasaltModelDownload)
		})
		r.Route("/strata/instances", func(r chi.Router) {
			r.Get("/", s.strataEngine.handleInstances(s.strataOn))
			r.Get("/form", s.handleStrataForm)
			r.Get("/form/image", s.handleStrataFormImage)
			r.Get("/save/{token}", s.strataEngine.handleSaveStatus)
			r.Post("/", s.strataEngine.handleAdd)
			r.Put("/{id}", s.strataEngine.handleEdit)
			r.Delete("/{id}", s.strataEngine.handleDelete)
			r.Get("/{id}/logs", s.strataEngine.handleLogs)
			r.Post("/{id}/tested", s.handleStrataTested)
			r.Post("/{id}/{action}", s.strataEngine.handleAction)
		})
		r.Get("/strata/image", s.handleStrataImage)
		r.Post("/strata/image", s.handleStrataImagePull)
		r.Delete("/strata/image/old", s.handleStrataOldImagesDelete)
		r.Get("/strata/library", s.handleStrataLibrary)
		r.Post("/strata/library/scan", s.handleStrataLibraryScan)
		r.Route("/strata/models", func(r chi.Router) {
			r.Get("/", s.handleStrataModels)
			r.Delete("/", s.handleStrataModelDelete)
			r.Delete("/prepared", s.handleStrataPreparedDelete)
			r.Get("/catalog", s.handleStrataModelCatalog)
			r.Get("/choice", s.handleStrataModelChoice)
			r.Get("/find", s.handleStrataModelFind)
			r.Get("/repo", s.handleStrataRepo)
			r.Get("/search", s.handleStrataModelSearch)
			r.Get("/status", s.handleStrataModelStatus)
			r.Post("/download", s.handleStrataModelDownload)
		})
		r.Route("/radiance/models", func(r chi.Router) {
			r.Get("/", s.handleRadianceModels)
			r.Delete("/", s.handleRadianceModelDelete)
			r.Get("/catalog", s.handleRadianceModelCatalog)
			r.Get("/card", s.handleRadianceModelCard)
			r.Get("/image", s.handleRadianceModelImage)
			r.Get("/needs", s.handleRadianceModelNeeds)
			r.Get("/repo", s.handleRadianceRepoFiles)
			r.Get("/search", s.handleRadianceModelSearch)
			r.Get("/status", s.handleRadianceModelStatus)
			r.Post("/download", s.handleRadianceModelDownload)
			r.Post("/update/check", s.handleRadianceUpdateCheck)
			r.Get("/update", s.handleRadianceUpdateStatus)
			r.Post("/update", s.handleRadianceUpdateApply)
			r.Delete("/update", s.handleRadianceUpdateDismiss)
		})
		r.Get("/radiance/plugins", s.handleRadiancePlugins)
		r.Delete("/radiance/plugins", s.handleRadiancePluginDelete)
		r.Get("/radiance/plugins/builds", s.handleKTQBuilds)
		r.Post("/radiance/plugins/download", s.handleKTQDownload)
		r.Get("/radiance/plugins/status", s.handleKTQStatus)
		r.Route("/radiance/convert", func(r chi.Router) {
			r.Get("/images", s.handleConvertImages)
			r.Get("/sources", s.handleConvertSources)
			r.Get("/discover", s.handleConvertDiscover)
			r.Post("/probe", s.handleConvertProbe)
			r.Post("/inspect", s.handleConvertInspect)
			r.Get("/jobs", s.handleConvertJobsList)
			r.Post("/jobs", s.handleConvertJobCreate)
			r.Get("/jobs/{id}", s.handleConvertJobGet)
			r.Patch("/jobs/{id}", s.handleConvertJobPatch)
			r.Post("/jobs/{id}/cancel", s.handleConvertJobCancel)
			r.Post("/jobs/{id}/resume", s.handleConvertJobResume)
			r.Post("/jobs/{id}/restore-gpus", s.handleConvertJobRestoreGPUs)
			r.Delete("/jobs/{id}", s.handleConvertJobDelete)
			r.Get("/jobs/{id}/logs", s.handleConvertJobLogs)
			r.Delete("/jobs/{id}/source-checkpoint", s.handleConvertDeleteSourceCheckpoint)
			r.Get("/publish/whoami", s.handleConvertPublishWhoAmI)
			r.Post("/jobs/{id}/readme", s.handleConvertJobReadme)
			r.Post("/jobs/{id}/publish", s.handleConvertJobPublishStart)
			r.Get("/jobs/{id}/publish/status", s.handleConvertJobPublishStatus)
			r.Post("/jobs/{id}/publish/cancel", s.handleConvertJobPublishCancel)
			r.Get("/calibrations", s.handleConvertCalibrationsList)
			r.Delete("/calibrations/{id}", s.handleConvertCalibrationDelete)
			r.Get("/corpora", s.handleConvertCorporaList)
			r.Post("/corpora", s.handleConvertCorpusCreate)
			r.Delete("/corpora/{id}", s.handleConvertCorpusDelete)
			r.Get("/assistant/models", s.handleConvertAssistantModels)
			r.Get("/assistant/readiness", s.handleConvertAssistantReadiness)
			r.Post("/assistant/advise", s.handleConvertAssistantAdvise)
			r.Post("/assistant/card", s.handleConvertAssistantCard)
			r.Post("/assistant/diagnose", s.handleConvertAssistantDiagnose)
			r.Post("/assistant/corpus", s.handleConvertAssistantCorpus)
		})
		r.Route("/endpoints", func(r chi.Router) {
			r.Get("/", s.handleEndpointsCard)
			r.Get("/status", s.handleEndpointsStatus)
			r.Post("/", s.handleEndpointSave)
			r.Post("/read-models", s.handleEndpointReadModels)
			r.Delete("/{id}", s.handleEndpointDelete)
		})
		r.Route("/forks/models", func(r chi.Router) {
			r.Get("/", s.handleForkModels)
			r.Post("/{fork}/{set}/download", s.handleForkModelDownload)
			r.Delete("/{fork}/{set}", s.handleForkModelDelete)
		})
		r.Route("/hf", func(r chi.Router) {
			r.Get("/search", s.handleHFSearch)
			r.Get("/model", s.handleHFModel)
			r.Get("/model/estimates", s.handleHFModelEstimates)
			r.Get("/recommend", s.handleRecommend)
			r.Post("/recommend/refresh", s.handleRecommendRefresh)
			r.Post("/download", s.handleHFDownload)
			r.Get("/downloads", s.handleHFActiveDownloads)
			r.Get("/downloads-panel", s.handleDownloadsPanel)
			r.Get("/incomplete", s.handleIncompleteDownloads)
			r.Delete("/incomplete", s.handleIncompleteDiscard)
			r.Get("/download/{id}/progress", s.handleHFDownloadProgress)
			r.Delete("/download/{id}", s.handleHFDownloadCancel)
		})
		r.Route("/service", func(r chi.Router) {
			r.Get("/status", s.handleServiceStatus)
			r.Post("/start", s.handleServiceStart)
			r.Post("/stop", s.handleServiceStop)
			r.Post("/restart", s.handleServiceRestart)
			r.Get("/logs", s.handleServiceLogs)
			r.Delete("/logs", s.handleServiceLogsClear)
			r.Get("/traffic", s.handleTrafficStream)
			r.Post("/traffic/render", s.handleTrafficRender)
			r.Get("/log-tabs", s.handleServiceLogTabs)
			r.Get("/health", s.handleServiceHealth)
			r.Get("/loaded-models", s.handleLoadedModels)
			r.Get("/notes", s.handleEngineNotes)
			r.Get("/notes/strip", s.handleEngineNotesStrip)
			r.Get("/notes/download", s.handleEngineNotesDownload)
			r.Post("/notes/delete", s.handleEngineNotesDelete)
		})
		r.Get("/ps", s.handlePS)
		r.Get("/helper-model/panel", s.handleHelperPanel)
		r.Post("/helper-model/remove", s.handleRemoveHelperModel)
		r.Post("/helper-model/download", s.handleDownloadHelperModel)
		r.Route("/settings", func(r chi.Router) {
			r.Get("/", s.handleGetSettings)
			r.Put("/", s.handleUpdateSettings)
			r.Get("/eviction", s.handleEvictionCard)
			r.Get("/vram-margin", s.handleVRAMMarginCard)
			r.Get("/default-model", s.handleDefaultModelCard)
			r.Post("/test-connection", s.handleTestConnection)
		})
		r.Route("/monitor", func(r chi.Router) {
			r.Get("/", s.handleMonitorStatus)
			r.Get("/stream", s.handleMonitorStream)
		})
	})

	// OpenAI-compatible endpoints: models are served directly,
	// everything else is proxied to llama-server.
	// The official ACE-Step 1.5 server's job routes, at the root as that
	// server has them, so its clients can point here. API key as for /v1.
	r.With(s.apiKeyAuth).Post("/release_task", s.handleReleaseTask)
	r.With(s.apiKeyAuth).Post("/query_result", s.handleQueryResult)

	// llama-server's text-to-speech route, at the root as llama-server
	// has it. Proxied like /v1, with the same API key.
	llamaProxy := s.newProxyHandler()
	r.With(s.apiKeyAuth).Post("/tts", llamaProxy.ServeHTTP)
	// llama-server's rerank route, at the root as llama-server has it (the
	// Jina and TEI clients call it there). Proxied like /v1, with the
	// same API key.
	r.With(s.apiKeyAuth).Post("/rerank", llamaProxy.ServeHTTP)

	r.Route("/v1", func(r chi.Router) {
		r.Use(s.apiKeyAuth)
		r.Get("/models", s.handleV1Models)
		r.Get("/models/{model}", s.handleV1Model)
		// Before the catch-all, so every other path still goes to the
		// llama router.
		r.Post("/images/generations", s.handleGenImages)
		r.Post("/images/edits", s.handleGenImages)
		r.Post("/images/upscale", s.handleGenUpscale)
		r.Post("/images/jobs", s.handleImageJobCreate)
		r.Get("/images/jobs", s.handleImageJobList)
		r.Get("/images/jobs/{id}", s.handleImageJobGet)
		r.Get("/images/jobs/{id}/image/{n}", s.handleImageJobImage)
		r.Delete("/images/jobs/{id}", s.handleImageJobDelete)
		r.Post("/videos/jobs", s.handleVideoJobCreate)
		r.Get("/videos/jobs", s.handleVideoJobList)
		r.Get("/videos/jobs/{id}", s.handleVideoJobGet)
		r.Get("/videos/jobs/{id}/video", s.handleVideoJobVideo)
		r.Get("/videos/jobs/{id}/segment", s.handleVideoJobSegment)
		r.Delete("/videos/jobs/{id}", s.handleVideoJobDelete)
		r.Post("/videos/generations", s.handleVideoGenerate)
		r.Post("/videos/upscale/jobs", s.handleVUpscaleJobCreate)
		r.Get("/videos/upscale/jobs", s.handleVUpscaleJobList)
		r.Get("/videos/upscale/jobs/{id}", s.handleVUpscaleJobGet)
		r.Get("/videos/upscale/jobs/{id}/video", s.handleVUpscaleJobVideo)
		r.Delete("/videos/upscale/jobs/{id}", s.handleVUpscaleJobDelete)
		// OpenAI-style video jobs, for Radiance and external endpoints
		// (#746). The static segments above (jobs, generations, upscale)
		// win over {id}.
		r.Post("/videos", s.handleUpstreamVideoCreate)
		r.Get("/videos/{id}", s.handleUpstreamVideoJob)
		r.Get("/videos/{id}/content", s.handleUpstreamVideoJob)
		r.Delete("/videos/{id}", s.handleUpstreamVideoJob)
		r.Post("/music/jobs", s.handleMusicCreate)
		r.Get("/music/jobs", s.handleMusicList)
		r.Get("/music/jobs/{id}", s.handleMusicGet)
		r.Get("/music/jobs/{id}/audio", s.handleMusicAudio)
		r.Get("/music/jobs/{id}/score", s.handleMusicScore)
		r.Delete("/music/jobs/{id}", s.handleMusicDelete)
		r.Post("/sound/jobs", s.handleSoundCreate)
		r.Get("/sound/jobs", s.handleSoundList)
		r.Get("/sound/jobs/{id}", s.handleSoundGet)
		r.Get("/sound/jobs/{id}/takes/{n}/audio", s.handleSoundTakeAudio)
		r.Delete("/sound/jobs/{id}", s.handleSoundDelete)
		r.Post("/3d/jobs", s.handle3DCreate)
		r.Get("/3d/jobs", s.handle3DList)
		r.Get("/3d/jobs/{id}", s.handle3DGet)
		r.Get("/3d/jobs/{id}/model", s.handle3DModel)
		r.Delete("/3d/jobs/{id}", s.handle3DDelete)
		r.Post("/3d/rig/jobs", s.handleRigCreate)
		r.Get("/3d/rig/jobs", s.handleRigList)
		r.Get("/3d/rig/jobs/{id}", s.handleRigGet)
		r.Get("/3d/rig/jobs/{id}/model", s.handleRigModel)
		r.Delete("/3d/rig/jobs/{id}", s.handleRigDelete)
		// The official ACE-Step server's audio download path.
		r.Get("/audio", s.handleAceStepAudio)
		// llama-server's realtime voice sessions (WebSocket).
		r.Get("/realtime", s.realtimeHandler(llamaProxy))
		r.Handle("/*", llamaProxy)
	})

	return r
}

// detailCacheTTL is short on purpose: a repository's contents can change,
// and this only has to outlive a single page's two requests.
const detailCacheTTL = 90 * time.Second

// pageData holds common template data for page rendering.
type pageData struct {
	Title string
	Nav   string
}

// Page handlers — render full HTML pages

// handleIndex renders the phone launcher: status, then one large button
// per section. layout.html sends a wide window on to /server, so the
// sidebar there is unchanged.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	s.render(w, "home.html", pageData{Title: "Home", Nav: "home"})
}

func (s *Server) handleBuildsPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgCopy()
	env, base := s.buildEnvBanner()
	data := struct {
		pageData
		Backends []builder.Backend
		// BuildEnv is the GPU toolchain this container runs, e.g.
		// "rocm 10.0.0", and BaseImage the image it was built from when
		// that is known. Shown at the top of the page: it is the other
		// half of each build's "Built against" column, and without it the
		// page can say a build is stale but not what it is stale against.
		BuildEnv  string
		BaseImage string
		// Projects fills the project picker: llama.cpp, the curated patch
		// sets this machine can build, the generation backends while they
		// are on, and the curated forks while forks are on. The picker is
		// hidden when llama.cpp is the only one.
		Projects []projectChoice
		// ReadOnlyReasons says why builds.json or build-flag-presets.json
		// is not saved; shown as a warning at the top of the page.
		ReadOnlyReasons []string
	}{
		pageData:        pageData{Title: "Builds", Nav: "builds"},
		Backends:        buildsPageBackends(),
		BuildEnv:        env,
		BaseImage:       base,
		ReadOnlyReasons: s.builder.ReadOnlyReasons(),
	}
	for _, p := range builder.Projects() {
		if !projectShown(p, &cfg) {
			continue
		}
		c := projectChoice{
			ID:             p.ID,
			Label:          p.ID,
			Backends:       strings.Join(p.Backends, ","),
			NotesURL:       p.ReleaseNotesURL,
			LatestNotesURL: p.LatestNotesURL,
		}
		if f, ok := forks.Find(p.ID); ok && p.IsFork() {
			c.Label = f.Name + " (fork)"
			c.Notes = f.Notes
		}
		data.Projects = append(data.Projects, c)
		if p.ID == builder.ProjectLlamaCpp {
			data.Projects = append(data.Projects, patchSetChoices(data.Backends)...)
		}
	}
	if len(data.Projects) < 2 {
		data.Projects = nil
	}
	s.render(w, "builds.html", data)
}

// projectShown reports whether the Builds page offers p: llama.cpp
// always, generation backends while they are on, each fork while it is on.
func projectShown(p builder.Project, cfg *config.Config) bool {
	switch {
	case p.ID == builder.ProjectLlamaCpp:
		return true
	case p.IsFork():
		return cfg.ForkOn(p.ID)
	default:
		return cfg.GenerationEnabled
	}
}

// projectChoice is one option in the Builds page's project picker.
type projectChoice struct {
	ID string
	// Backends is the comma-separated profile backends the project builds
	// with; empty for all.
	Backends                 string
	NotesURL, LatestNotesURL string
	// Label is the name shown, and Notes a fork's or patch set's tooltip.
	Label, Notes string
	// PatchNote is the line shown under the ref picker for a patch set's
	// tested release (PatchPinned), and PatchOtherNote the one for its
	// other releases, whose base and patch count the builder reads at
	// build time. All empty for a project.
	PatchNote, PatchOtherNote, PatchPinned string
}

// buildsPageBackends detects the build backends for the Builds page. A
// var so tests do not depend on the GPUs of the machine they run on.
var buildsPageBackends = builder.DetectBackends

// patchSetChoices are the project picker's entries for the curated patch
// sets, shown after llama.cpp: each builds llama.cpp with the set applied.
// A set none of whose backends this machine has (no ROCm) is left out.
func patchSetChoices(backends []builder.Backend) []projectChoice {
	var out []projectChoice
	for _, ps := range patchsets.Curated() {
		if !slices.ContainsFunc(backends, func(b builder.Backend) bool {
			return b.Available && slices.Contains(ps.Backends, b.Name)
		}) {
			continue
		}
		out = append(out, projectChoice{
			ID:             patchSetChoicePrefix + ps.ID,
			Label:          "llama.cpp + " + ps.Name,
			Backends:       strings.Join(ps.Backends, ","),
			NotesURL:       ps.Repo + "/releases/tag/{ref}",
			LatestNotesURL: ps.Repo + "/releases/latest",
			Notes:          ps.Notes,
			PatchNote: fmt.Sprintf("Upstream llama.cpp at %s with %d patches. The build fails if the patched source does not match the release.",
				ps.Pinned.Base[:9], ps.Pinned.NBlocks),
			PatchOtherNote: "Upstream llama.cpp with the patches of the chosen release. The build reads the base and the patches from that release. It fails if the patched source does not match the release.",
			PatchPinned:    ps.Pinned.Tag,
		})
	}
	return out
}

// buildEnvBanner reports the toolchain this container runs and the container
// image it came from. The toolchain is detected; the base image can only be
// told to us, because from inside the container there is no way to read the
// image's own metadata — Dockerfile.rocm-next sets it as an environment
// variable. Either may be empty, in which case the page says less rather than
// guessing.
func (s *Server) buildEnvBanner() (env, baseImage string) {
	// Ask each GPU backend for its version and take the first that answers.
	//
	// Deliberately not DetectBackends()'s Available flag: that reports whether
	// the GPU is reachable, and a container started without /dev/kfd would
	// then say nothing at all even though a ROCm SDK is plainly installed.
	// The question here is which toolchain the container carries, which is
	// what a build gets compiled against — a separate thing from whether the
	// card is currently visible.
	//
	// Also not the active build's backend: the banner describes the container
	// and has to work with no builds at all, which is the state right after a
	// variant switch.
	for _, backend := range []string{"rocm", "cuda"} {
		if env = s.currentBuildEnvFor(backend); env != "" {
			return env, s.cfg.ROCmBaseImage
		}
	}
	return "", ""
}

func (s *Server) handleModelsPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgCopy()
	s.render(w, "models.html", modelsPageData{
		pageData:          pageData{Title: "Models", Nav: "models"},
		GenerationEnabled: cfg.GenerationEnabled,
		ForksEnabled:      cfg.ForksEnabled,
		RadianceOn:        s.radianceOn(),
		StoreNotices:      s.storeNotices(false),
		TabBar:            s.modelsTabBar(),
	})
}

// modelsPageData is what models.html renders.
type modelsPageData struct {
	pageData
	// GenerationEnabled shows the Generation models section,
	// ForksEnabled the Fork model sets section and RadianceOn the
	// Radiance models section.
	GenerationEnabled bool
	ForksEnabled      bool
	RadianceOn        bool
	// StoreNotices say why generation.json or forks.json is not saved.
	StoreNotices []string
	// TabBar is the engine tabs, with model counts; each tab has a panel.
	TabBar engineTabBar
}

// benchmarksPageData is what benchmarks.html renders.
type benchmarksPageData struct {
	pageData
	// ReadOnlyReason is set when benchmarks.json cannot be saved; the page
	// says why, and new jobs are refused until it is fixed.
	ReadOnlyReason string
}

func (s *Server) handleBenchmarksPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "benchmarks.html", benchmarksPageData{
		pageData:       pageData{Title: "Benchmarks", Nav: "benchmarks"},
		ReadOnlyReason: s.bench.ReadOnlyReason(),
	})
}

// browsePageData is the data of the Download Models page.
type browsePageData struct {
	pageData
	DefaultSource string
	// GenerationEnabled shows the "Model sets" tab, RadianceOn, BasaltOn and
	// StrataOn the "Models" tabs of these engines, and ForksOn the fork
	// "Model sets" tab while any fork is switched on.
	GenerationEnabled bool
	RadianceOn        bool
	BasaltOn          bool
	StrataOn          bool
	ForksOn           bool
}

func (s *Server) handleModelsBrowsePage(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgCopy()
	s.render(w, "models_browse.html", browsePageData{
		pageData:          pageData{Title: "Download Models", Nav: "browse"},
		DefaultSource:     s.defaultModelSource(),
		GenerationEnabled: cfg.GenerationEnabled,
		RadianceOn:        s.radianceOn(),
		BasaltOn:          s.basaltOn() && s.basaltEnabled(),
		StrataOn:          s.strataOn() && s.strataEngine.enabled(),
		ForksOn:           s.forks != nil && len(s.onForks()) > 0,
	})
}

func (s *Server) handleServicePage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "service.html", pageData{Title: "Service", Nav: "service"})
}

func (s *Server) handleServerPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgCopy()
	choices, allMismatched := s.serverBuildChoices(cfg.ActiveBuild)

	// Whether "Auto (newest ref)" would itself land on a build that cannot run
	// here. Without this the one option that looks safest is the one that
	// silently picks a broken build.
	autoMismatch := false
	if row := s.buildRowFor(s.resolveBuild("")); row.BuildResult != nil {
		autoMismatch = row.Mismatch
	}

	data := struct {
		pageData
		ActiveBuild string
		// BuildChoices is every build with its runnability. PickerHint is the
		// select's tooltip: the marked options say which builds cannot run,
		// and this says why, without a line of text under the control.
		BuildChoices []serverBuildChoice
		AutoMismatch bool
		PickerHint   string
		// GenerationEnabled shows the Generation backends section, and
		// ForksEnabled the Fork instances section.
		GenerationEnabled bool
		ForksEnabled      bool
		// RadianceOn, BasaltOn and StrataOn add the dialogs of these tabs.
		RadianceOn bool
		BasaltOn   bool
		StrataOn   bool
		// Eviction is the line that links to Settings → Eviction.
		Eviction evictionView
		// StoreNotices say why generation.json or forks.json is not saved.
		StoreNotices []string
		// TabBar is the engine tabs; each tab has a panel on the page.
		TabBar engineTabBar
	}{
		TabBar:            s.engineTabBarData(),
		GenerationEnabled: cfg.GenerationEnabled,
		ForksEnabled:      cfg.ForksEnabled,
		RadianceOn:        s.radianceEnabled(),
		BasaltOn:          s.basaltOn(),
		StrataOn:          s.strataOn(),
		pageData:          pageData{Title: "Server", Nav: "server"},
		ActiveBuild:       cfg.ActiveBuild,
		BuildChoices:      choices,
		AutoMismatch:      autoMismatch,
		Eviction:          s.evictionInfo(),
		StoreNotices:      s.storeNotices(false),
	}
	data.PickerHint = s.buildPickerHint(choices, allMismatched)
	s.render(w, "server.html", data)
}

// buildPickerHint is the Server page build picker's tooltip. Empty when every
// build can run here, so the control carries no tooltip at all rather than one
// explaining a situation that does not apply.
func (s *Server) buildPickerHint(choices []serverBuildChoice, allMismatched bool) string {
	marked := false
	for _, c := range choices {
		if c.Mismatch {
			marked = true
			break
		}
	}
	if !marked {
		return ""
	}
	running, _ := s.buildEnvBanner()
	where := "the one running now"
	if running != "" {
		where = running
	}
	if allMismatched {
		return "All builds come from another container image than " + where +
			", so any of them may fail to load. They stay selectable, so that something can start. Rebuild on the Builds page."
	}
	return "Builds with a warning sign come from another container image than " + where +
		" and cannot be chosen. Rebuild them on the Builds page."
}

func (s *Server) handleHelpPage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "help.html", pageData{Title: "Help", Nav: "help"})
}

func (s *Server) handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgCopy()
	proxyEndpoint := proxyEndpointFor(cfg.ExternalURL)
	data := struct {
		pageData
		ProxyEndpoint    string
		LlamaPort        int
		HasAPIKey        bool
		HasHFToken       bool
		HasMSToken       bool
		DefaultSource    string
		HasExtURL        bool
		ExternalURL      string
		ExternalURLEnv   string
		ExternalURLInUse string
		DataDir          string
		ModelsDir        string
		DefaultModelsDir string
		AutoStart        bool
		// UIAgent is the Llama Chat agent mode switch; UIAgentOption
		// whether the active build uses it, and UIAgentIgnored whether
		// it is new enough to ignore it (b13110).
		UIAgent         bool
		UIAgentOption   bool
		UIAgentIgnored  bool
		CoreDumps       bool
		RuntimeEnvOpts  []config.RuntimeEnvOption
		RuntimeEnv      map[string]string
		RuntimeEnvExtra string
		EnvBackends     []string
		ActiveBackend   string
		EnvWarnings     []string
		EffectiveEnv    []envLine

		GenerationEnabled bool
		ForksEnabled      bool
		// ForkSwitches are the per-fork switches, shown while forks are on.
		ForkSwitches []forkSwitch
		// RadianceSupported shows the Radiance card at all; RadianceNote
		// is the host's limits for Radiance (radianceSupported).
		RadianceEnabled   bool
		RadianceSupported bool
		RadianceNote      string
		Basalt            basaltCard
		Strata            strataCard
		Eviction          evictionView
		GenPortStart      int
		GenPortEnd        int
		GenPortCount      int
		InContainer       bool
		GenPortsPublished bool
	}{
		pageData:         pageData{Title: "Settings", Nav: "settings"},
		ProxyEndpoint:    proxyEndpoint,
		LlamaPort:        cfg.LlamaPort,
		HasAPIKey:        cfg.APIKey != "",
		HasHFToken:       cfg.HFToken != "",
		HasMSToken:       cfg.MSToken != "",
		DefaultSource:    s.defaultModelSource(),
		HasExtURL:        cfg.ExternalURL != "",
		ExternalURL:      cfg.SavedExternalURL(),
		ExternalURLEnv:   cfg.EnvVar(config.FieldExternalURL),
		ExternalURLInUse: cfg.ExternalURL,
		DataDir:          s.cfg.DataDir,
		ModelsDir:        cfg.ModelsDir,
		DefaultModelsDir: filepath.Join(s.cfg.DataDir, "models"),
		AutoStart:        cfg.AutoStart,
		UIAgent:          cfg.UIAgent,
		UIAgentOption:    s.activeTarget().UIAgentOption(),
		UIAgentIgnored:   s.activeTarget().UIAgentIgnored(),
		CoreDumps:        cfg.CoreDumps,
		RuntimeEnvOpts:   config.RuntimeEnvOptions(),
		RuntimeEnv:       cfg.RuntimeEnv,
		RuntimeEnvExtra:  config.MaskEnvText(cfg.RuntimeEnvExtra),
		EnvBackends:      config.RuntimeEnvBackends(),
		ActiveBackend:    s.activeBackend(),
		EnvWarnings:      cfg.EnvSet().Warnings(),
		EffectiveEnv:     effectiveEnvLines(cfg.EnvSet()),

		GenerationEnabled: cfg.GenerationEnabled,
		ForksEnabled:      cfg.ForksEnabled,
		Eviction:          s.evictionInfo(),
		InContainer:       s.inContainer(),
		GenPortsPublished: s.genPortsPublished(),
	}
	data.GenPortStart, data.GenPortCount = cfg.GenPorts(data.InContainer)
	data.GenPortEnd = data.GenPortStart + data.GenPortCount - 1
	data.RadianceEnabled = cfg.RadianceEnabled
	data.RadianceSupported, data.RadianceNote = s.radianceSupported()
	data.Basalt = s.basaltCardInfo(cfg.BasaltEnabled)
	data.Strata = s.strataCardInfo(cfg.StrataEnabled)
	for _, f := range curatedForks() {
		data.ForkSwitches = append(data.ForkSwitches, forkSwitch{Fork: f, On: !slices.Contains(cfg.ForksOff, f.ID)})
	}
	s.render(w, "settings.html", data)
}

// forkSwitch is one fork's switch on the Settings page.
type forkSwitch struct {
	forks.Fork
	On bool
}

// dashboardCardsData feeds the dashboard_cards partial.
type dashboardCardsData struct {
	// Available is every chat model the running router serves; empty
	// when the router is stopped or serves none. Embedding and Reranking
	// are the same for those kinds, shown in their own sections. Speech
	// is the text-to-speech-only models, which Available leaves out, and
	// Decision the decision models that make no text.
	Available []availableModelRow
	Embedding []availableModelRow
	Reranking []availableModelRow
	Speech    []availableModelRow
	Decision  []availableModelRow
	// Groups are the other engines' models, one group per engine.
	Groups []availableModelGroup
	// Engines is the Engines card: one row per engine.
	Engines    []engineTab
	BuildCount int
	ModelCount int
	APIURL     string
	ChatURL    string // empty when ExternalURL has no host
}

// availableModelRow is one line of the "Available Models" card.
type availableModelRow struct {
	ID         string
	PublicName string
	Tooltip    string
	// State is "loaded", "loading" or "" (idle: offers the load button
	// unless NoLoad).
	State string
	// Kind is shown after the name when set ("image", "embedding", …).
	Kind string
	// NoLoad leaves out the load button: the engine loads the model
	// itself (another engine than llama.cpp).
	NoLoad bool
	// LoadURL is where the load button posts for a model of another
	// engine. Empty: the llama.cpp router's activate route.
	LoadURL string
	// LoadTitle is the load button's tooltip. Empty: "Load into VRAM".
	LoadTitle string
}

// copyButtonData feeds the copy_button template: the button's tooltip
// and the text it copies.
type copyButtonData struct {
	Title string
	Copy  string
}

// CopyButton is the row's button that copies the model's public name.
func (r availableModelRow) CopyButton() copyButtonData {
	return copyButtonData{Title: "Copy model name", Copy: r.PublicName}
}

// ServedCount is how many model names the card lists, all engines.
func (d dashboardCardsData) ServedCount() int {
	n := len(d.Available) + len(d.Embedding) + len(d.Reranking) + len(d.Speech) + len(d.Decision)
	for _, g := range d.Groups {
		n += len(g.Rows)
	}
	return n
}

// APICopyButton is the button that copies the API endpoint URL.
func (d dashboardCardsData) APICopyButton() copyButtonData {
	return copyButtonData{Title: "Copy endpoint URL", Copy: d.APIURL}
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgCopy()
	builds := s.builder.List()
	registeredModels := s.registry.List()

	data := dashboardCardsData{
		ModelCount: len(registeredModels),
		APIURL:     proxyEndpointFor(cfg.ExternalURL),
	}
	for _, b := range builds {
		if b.Status == builder.BuildStatusSuccess {
			data.BuildCount++
		}
	}
	if u, err := url.Parse(cfg.ExternalURL); err == nil && u.Hostname() != "" {
		data.ChatURL = fmt.Sprintf("%s://%s:%d", u.Scheme, u.Hostname(), cfg.ChatPort())
	}

	data.Available = s.availableModelRows(s.servedModels(models.KindChat))
	data.Embedding = s.availableModelRows(s.servedModels(models.KindEmbedding))
	data.Reranking = s.availableModelRows(s.servedModels(models.KindRerank))
	data.Speech = s.availableModelRows(s.servedSpeechModels())
	data.Decision = s.availableModelRows(s.servedDecisionModels())
	data.Groups = s.otherModelGroups(r.Context())
	data.Engines = s.engineTabs()

	respondHTML(w)
	s.renderPartial(w, "dashboard_cards", data)
}

// availableModelRows is one Available Models row for each served model.
func (s *Server) availableModelRows(served []servedModel) []availableModelRow {
	var rows []availableModelRow
	for _, sm := range served {
		// What this model actually took the last time it loaded,
		// against what it is estimated to take. Per model, because
		// the answer depends on the configuration each one runs.
		rows = append(rows, availableModelRow{
			ID:         sm.Model.ID,
			PublicName: sm.Model.PublicName(),
			Tooltip:    s.memoryTooltip(sm.Model, sm.Config, sm.State),
			State:      sm.State,
		})
	}
	return rows
}

// servedModel is a model the running router serves.
type servedModel struct {
	Model  *models.Model
	Config *models.ModelConfig // nil when the model has none
	// State is "loaded", "loading" or "" (idle).
	State string
}

// servedChatModels lists every chat model the running router actually
// serves, in registry order; nil when the router is stopped. It backs the
// Server tab's "Available Models" card and the agent configs, so the two
// always agree.
//
// Membership is driven solely by router-known state (the running router's
// startup preset), NOT the live cfg.Enabled toggle — so toggling a model on
// or off in the Models tab doesn't change this list until the router is
// restarted, matching what the server can genuinely serve.
func (s *Server) servedChatModels() []servedModel {
	return s.servedModels(models.KindChat)
}

// servedModels is servedChatModels for any kind of model. Only chat
// models leave out the text-to-speech-only ones (servedSpeechModels).
func (s *Server) servedModels(kind models.ModelKind) []servedModel {
	all := s.routerServedModels(kind)
	if kind != models.KindChat {
		return all
	}
	return slices.DeleteFunc(all, func(sm servedModel) bool { return !sm.Model.CanChat(sm.Config) })
}

// servedSpeechModels lists the text-to-speech-only models the running
// router serves: chat-kind models that make speech and no text. Clients
// call them at /tts, not /v1/chat/completions.
func (s *Server) servedSpeechModels() []servedModel {
	return slices.DeleteFunc(s.routerServedModels(models.KindChat), func(sm servedModel) bool {
		return sm.Model.CanChat(sm.Config) || !sm.Model.Speaks(sm.Config)
	})
}

// servedDecisionModels lists the decision models the running router
// serves that make no text. Clients call them at /v1/systemone. A
// decision model that also makes text (granite-switch) stays with the
// chat models.
func (s *Server) servedDecisionModels() []servedModel {
	return slices.DeleteFunc(s.routerServedModels(models.KindChat), func(sm servedModel) bool {
		return sm.Model.CanChat(sm.Config) || !sm.Model.Decides()
	})
}

// routerServedModels is every model of the kind the running router
// serves, in registry order; nil when the router is stopped.
func (s *Server) routerServedModels(kind models.ModelKind) []servedModel {
	if s.process.GetStatus().State != process.StateRunning {
		return nil
	}
	// routerKnownStates maps every name the running router serves (i.e. is
	// in its current preset) to its status. The router reads preset.ini
	// only at startup, so a model enabled in config but absent from the map
	// isn't truly available yet — it needs a restart. Such models are
	// excluded below so the list reflects what the running server can
	// actually serve.
	routerStates := s.routerKnownStates()
	var out []servedModel
	for _, m := range s.registry.List() {
		if m.Kind() != kind {
			continue
		}
		routerName := s.registry.RouterName(m.ID)
		state, known := routerStateFor(routerStates, routerName, m.ID, m.PublicName())
		if !known {
			continue
		}
		if state != "loaded" && state != "loading" {
			state = ""
		}
		cfg, err := s.registry.GetConfig(m.ID)
		if err != nil {
			cfg = nil
		}
		out = append(out, servedModel{Model: m, Config: cfg, State: state})
	}
	return out
}

// render executes the "layout" template for the given page.
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	tmpl, ok := s.pages[name]
	if !ok {
		slog.Error("template not found", "name", name)
		http.Error(w, "page not found", http.StatusNotFound)
		return
	}
	// Pages carry the polling endpoints and swap targets for this build's
	// partials; a heuristically-cached page from an older build can poll new
	// endpoints with mismatched expectations. Make browsers revalidate.
	w.Header().Set("Cache-Control", "no-cache")
	respondHTML(w)
	if err := tmpl.ExecuteTemplate(w, "layout", data); err != nil {
		slog.Error("template render error", "name", name, "error", err)
		http.Error(w, "template error", http.StatusInternalServerError)
	}
}

// applySourceCredentials pushes the currently configured tokens into the
// live clients, the preset fetcher and the downloader's providers.
//
// The alternative — rebuilding the clients — would mean reassigning
// pointers that request handlers read from other goroutines. Instead each
// holder owns its token behind its own lock and this only swaps the
// values, so nothing a concurrent request is already using changes
// underneath it. In-flight downloads pick the new credential up on their
// next file, because the provider is read per file rather than captured
// for the whole job.
//
// Callers must hold cfgMu, which every settings mutation already does.
func (s *Server) applySourceCredentialsLocked() {
	s.hfClient.SetToken(s.cfg.HFToken)
	s.msClient.SetToken(s.cfg.MSToken)
	s.presets.SetToken(s.cfg.HFToken)
	s.downloader.SetProviderToken(modelsource.SourceHuggingFace, s.cfg.HFToken)
	s.downloader.SetProviderToken(modelsource.SourceModelScope, s.cfg.MSToken)
}

// applyCoreDumpsLocked puts the core dump setting into force, for the
// engines that start from now on. Callers must hold cfgMu.
func (s *Server) applyCoreDumpsLocked() {
	if err := coredump.Allow(s.cfg.CoreDumps); err != nil {
		slog.Warn("failed to set the core dump limit", "allow", s.cfg.CoreDumps, "error", err)
	}
}

// requestSource resolves which model source a browse request is aimed
// at: the explicit parameter when there is one, otherwise the user's
// configured default.
//
// Deliberately not the same as modelsource.NormalizeSource, which maps an
// empty id onto HuggingFace. That one answers a question about a stored
// record — a model downloaded before a second source existed came from
// HuggingFace, and no preference set later changes where it came from.
// This one answers a question about a new request, where the preference
// is exactly what should apply. Conflating them would make every
// pre-existing model's "open model page" link follow the preference and
// point at a host it was never on.
func (s *Server) requestSource(explicit string) string {
	if explicit != "" {
		return modelsource.NormalizeSource(explicit)
	}
	return s.defaultModelSource()
}

// defaultModelSource is the configured browse default, falling back to
// HuggingFace when unset or unrecognized.
func (s *Server) defaultModelSource() string {
	return modelsource.NormalizeSource(s.cfgCopy().DefaultModelSource)
}

// sourceToken returns the credential for a source, for callers that make
// their own requests rather than going through a client.
func (s *Server) sourceToken(source string) string {
	cfg := s.cfgCopy()
	if modelsource.NormalizeSource(source) == modelsource.SourceModelScope {
		return cfg.MSToken
	}
	return cfg.HFToken
}

// sourceClient returns the client for a source id, defaulting to
// HuggingFace for an empty or unrecognized one so old links and any
// caller that predates the source parameter keep working.
func (s *Server) sourceClient(source string) modelsource.Client {
	if modelsource.NormalizeSource(source) == modelsource.SourceModelScope {
		return s.msClient
	}
	return s.hfClient
}
