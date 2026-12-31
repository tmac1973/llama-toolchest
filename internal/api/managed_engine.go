package api

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/instancestore"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// A managed engine (#1010, #1046) runs its instances in containers of
// their own, each on whole GPUs. managedEngine starts and stops them, and
// managed_save.go adds and edits them. What differs from one engine to the
// next is in its managedKind.

// managedLogHistory is how many log lines an instance keeps for new
// viewers.
const managedLogHistory = 500

// managedKind is what the shared code needs to know of an engine with
// instances of the type I.
type managedKind[I any] struct {
	managedInfo
	// Store gives the instances; nil before the store is loaded.
	Store func() *instancestore.Store[I]
	// View reads an instance, and Set stores what the shared code changes:
	// the ID, the image and the one before it, the API key, the port and
	// the lock.
	View func(I) managedView
	Set  func(*I, managedView)
	// Validate checks an instance by itself.
	Validate func(I) error
	// Served are the models of an instance.
	Served func(I) []managedServed

	// EngineNeeded is the refusal when no container engine answered.
	EngineNeeded string
	// Place is where the containers run. It refuses an engine that cannot
	// give them the GPUs.
	Place func(radiance.Placement) (managed.Place, error)
	// CheckGPU refuses a GPU that the engine does not run on, and CheckImage
	// an image that is not for the GPUs of an instance. CheckImage is nil
	// for an engine with one image for all GPUs.
	CheckGPU   func(monitor.GPUInfo) error
	CheckImage func(image string, gpus []monitor.GPUInfo) error
	// CheckStart, before anything is unloaded, refuses an instance that
	// cannot start, such as one without its model files.
	CheckStart func(I, managed.Place) error
	// BeforeLaunch makes what the container needs: its network, and the
	// files of its folder.
	BeforeLaunch func(context.Context, I, managed.Place) error
	// Spec is the container on gpus, which are in the order of View.
	Spec func(inst I, p managed.Place, gpus []monitor.GPUInfo) (containerapi.CreateSpec, error)
	// Direct reports whether toolchest calls the containers at their own
	// addresses on a host install, so the instances have no port there. nil
	// for an engine whose containers always publish one.
	Direct func(managed.Place) bool
	// Started, when set, is called when the container id of an instance has
	// started. BaseURL is asked for the health check after it.
	Started func(ctx context.Context, inst I, p managed.Place, id string) error
	// BaseURL is where toolchest reaches the instance's server.
	BaseURL func(inst I, inContainer bool) string
	// HealthReady reads the answer of /health (containerrun.Config).
	HealthReady func(body []byte) (bool, error)
	// StartTimeout bounds a start, without the image pull, and StopTimeout
	// is how long the server gets to end.
	StartTimeout, StopTimeout time.Duration
	// ErrorHint may add what to do to an engine error, nil for no hint.
	ErrorHint func(error) string

	// Releases are the releases of the usual image for an instance, and
	// DefaultImage is the image of a new one.
	Releases     func(I) managed.Releases
	DefaultImage func(I) string
	// Folders are the folders of the instances.
	Folders managed.Folders
	// Prepare is the work of a save between the image pull and the store,
	// such as the engine's own check of the settings. It runs with the
	// engine's lock, and an error ends the save.
	Prepare func(context.Context, I, managed.Place) error
	// Save replaces managedEngine.save, and so Prepare, for an engine whose
	// work takes minutes: others must not wait for it. nil for the others.
	Save func(job *managedSave[I], asked, old I) (managedSaved[I], error)
	// NeedsRestart reports whether a running instance must start again for
	// a change from old to now.
	NeedsRestart func(old, now I) bool
	// ChangedModels are the models of old whose details from the server are
	// no longer true with now.
	ChangedModels func(old, now I) []string
	// Load loads a model of a running instance now; nil when the engine has
	// one model, which loads with the start.
	Load func(id, model string) error
	// OwnModelName is set when an instance has one model, which its server
	// lists under a name of its own, not under the one in the settings.
	OwnModelName bool
	// Deleted removes what a deleted instance leaves beside its folder. It
	// returns the answer to the request; nil answers with no content.
	Deleted func(I) any

	// SaveForm saves the dialog's form. old is the zero value for a new
	// instance.
	SaveForm func(w http.ResponseWriter, r *http.Request, old I)
	// JSON is an instance as the API shows it, without its key.
	JSON func(I, managedJSON) any
	// Section is the data of the tab, and Form that of the dialog after a
	// save that failed: problem is why, and output are the lines of the save.
	Section func(context.Context) any
	Form    func(inst I, originalID, problem string, output []string) any
	// CheckText is what a save shows while the engine checks the instance,
	// and PrepareText while it makes files from the model.
	CheckText, PrepareText string
}

// managedServed is a model of an instance, as the instance's settings
// describe it.
type managedServed struct {
	Name string
	// Context is in tokens; 0 when the settings do not say.
	Context int
	// Image says that the model reads images.
	Image bool
	// Parallel is how many requests it answers at once, each with the whole
	// context.
	Parallel int
	// Efforts are the thinking levels that it accepts, from the lowest, when
	// they are known and the server does not list them.
	Efforts []string
}

// managedTest changes how tests run the instances of an engine: url is the
// address of every one, poll is the time between two health checks,
// keepOwner leaves the owner of an instance's folder as it is, which only
// root can change, and tags and imageSize replace the answers of the
// registry.
type managedTest struct {
	url       string
	poll      time.Duration
	keepOwner bool
	tags      func(ctx context.Context, repo string) ([]string, error)
	imageSize func(ctx context.Context, repo, tag string) (int64, error)
}

// managedEngine runs the instances of one engine.
type managedEngine[I any] struct {
	s     *Server
	kind  managedKind[I]
	test  *managedTest
	procs *process.Instances
	// mu makes changes to the instances one at a time: a start's checks and
	// the last part of a save, for example. So no two instances take the
	// same GPU, and nothing starts an instance that is being renamed. An
	// image pull is outside it.
	mu sync.Mutex
	// switchMu runs the switch's stops and starts one at a time.
	switchMu sync.Mutex
	// saves are the dialog's saves in progress.
	saves saveJobs[*managedSave[I]]
	// tags keeps the published tags of the engine's image.
	tags imageTags[string]
}

func newManagedEngine[I any](s *Server, kind managedKind[I], test *managedTest) *managedEngine[I] {
	return &managedEngine[I]{s: s, kind: kind, test: test, procs: process.NewInstances(managedLogHistory)}
}

func (e *managedEngine[I]) info() managedInfo    { return e.kind.managedInfo }
func (e *managedEngine[I]) key(id string) string { return e.kind.key(id) }

// name is an instance in a message: "Basalt instance main".
func (e *managedEngine[I]) name(id string) string { return e.kind.Name + " instance " + id }

// enabled reports whether the engine is switched on and its store loaded.
// It does not look at the GPUs: a start refuses a GPU that the engine does
// not run on, and a missing GPU reading must not cut off an instance that
// runs.
func (e *managedEngine[I]) enabled() bool {
	if e == nil || e.kind.Store() == nil {
		return false
	}
	e.s.cfgMu.Lock()
	defer e.s.cfgMu.Unlock()
	return e.s.cfg != nil && e.kind.On(*e.s.cfg)
}

// readOnlyReason says why the store does not save; "" when it does.
func (e *managedEngine[I]) readOnlyReason() string { return e.kind.Store().ReadOnlyReason() }

// instances are the stored ones, also while the engine is off.
func (e *managedEngine[I]) instances() []I {
	if store := e.kind.Store(); store != nil {
		return store.Instances()
	}
	return nil
}

// views are the instances as the shared code reads them.
func (e *managedEngine[I]) views() []managedView {
	var out []managedView
	for _, inst := range e.instances() {
		out = append(out, e.kind.View(inst))
	}
	return out
}

// status is an instance's state; stopped when it never ran.
func (e *managedEngine[I]) status(id string) process.Status {
	if e == nil {
		return process.Status{State: process.StateStopped}
	}
	return e.procs.Status(id)
}

// active reports whether an instance starts or runs.
func (e *managedEngine[I]) active(id string) bool { return e != nil && e.procs.IsActive(id) }

func (e *managedEngine[I]) stop(id string) error { return e.procs.Stop(id) }
func (e *managedEngine[I]) stopAll()             { e.procs.StopAll() }

func (e *managedEngine[I]) waitRunning(ctx context.Context, id string) error {
	return e.procs.WaitRunning(ctx, id)
}

// held lists the instances that hold their GPUs: while they start or run,
// and while they are locked, stopped or not. A lock counts only while the
// engine is on.
func (e *managedEngine[I]) held() []managedView {
	on := e.enabled()
	return slices.DeleteFunc(e.views(), func(v managedView) bool {
		return !e.active(v.ID) && (!on || !v.Locked)
	})
}

// --- the checks of a start ---

// gpus are the readings of an instance's GPUs, in the same order. It refuses
// a GPU that the engine does not run on, and one that the image is not for.
func (e *managedEngine[I]) gpus(v managedView) ([]monitor.GPUInfo, error) {
	readings := e.s.gpuReadings()
	var out []monitor.GPUInfo
	for _, index := range v.GPUs {
		i := slices.IndexFunc(readings, func(g monitor.GPUInfo) bool { return g.Index == index })
		if i < 0 {
			return nil, fmt.Errorf("GPU %d does not exist on this host", index)
		}
		if err := e.kind.CheckGPU(readings[i]); err != nil {
			return nil, err
		}
		out = append(out, readings[i])
	}
	if e.kind.CheckImage != nil {
		if err := e.kind.CheckImage(v.Image, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// checkFree checks that nothing but the instance skipID holds one of gpus.
// With idleOK, router models that no request uses do not count: the start
// unloads them (unloadIdleRouterLLMsOn).
func (e *managedEngine[I]) checkFree(gpus []int, skipID string, idleOK bool) error {
	var held []string
	for _, gpu := range gpus {
		if busy := e.s.gpuHolders(gpu, e.key(skipID), idleOK); len(busy) > 0 {
			held = append(held, fmt.Sprintf("GPU %d holds %s.", gpu, strings.Join(busy, ", ")))
		}
	}
	if len(held) == 0 {
		return nil
	}
	its := "its GPU"
	if len(gpus) > 1 {
		its = "each of its GPUs"
	}
	return conflictf("%s A %s instance uses %s whole; unload or stop them first.", strings.Join(held, " "), e.kind.Name, its)
}

// placement works out where the engine's containers run, as
// radiancePlacement does for Radiance.
func (e *managedEngine[I]) placement(ctx context.Context) (managed.Place, error) {
	p, err := e.s.enginePlacement(ctx, e.kind.Name, e.kind.EngineNeeded)
	if err != nil {
		return managed.Place{}, err
	}
	place, err := e.kind.Place(p)
	if err != nil {
		return managed.Place{}, err
	}
	if e.test.keepOwner {
		place.OwnerUID, place.OwnerGID = -1, -1
	}
	return place, nil
}

// direct reports whether the instances have no port on this host install
// (managedKind.Direct).
func (e *managedEngine[I]) direct() bool {
	if e.kind.Direct == nil || e.s.inContainer() {
		return false
	}
	p, err := e.placement(context.Background())
	return err == nil && e.kind.Direct(p)
}

// givePort gives inst its port on a host install (instancePort). skipID is
// the stored instance that is being changed.
func (e *managedEngine[I]) givePort(inst *I, raw, skipID string) error {
	v := e.kind.View(*inst)
	if e.direct() {
		v.Port = 0
	} else if err := e.s.instancePort(&v.Port, raw, func() map[int]string { return e.s.portHolders(e.key(skipID)) }); err != nil {
		return err
	}
	e.kind.Set(inst, v)
	return nil
}

// checkPort refuses a port that something else uses now. Without it, the
// container engine's own message would not name what that is.
func (e *managedEngine[I]) checkPort(v managedView) error {
	if who, ok := e.s.portHolders(e.key(v.ID))[v.Port]; ok {
		return conflictf("Port %d is already used by %s. Give the %s instance another port.", v.Port, who, e.kind.Name)
	}
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(v.Port)))
	if err != nil {
		return conflictf("Port %d is already used by another program on this machine. Give the %s instance another port. (%v)", v.Port, e.kind.Name, err)
	}
	return l.Close()
}

// --- start and stop ---

// start checks a start, then starts the instance in the background: the
// state is starting when it returns. It does nothing when the instance
// starts or runs already.
func (e *managedEngine[I]) start(ctx context.Context, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.startLocked(ctx, id)
}

// startLocked is start for a caller that has mu.
func (e *managedEngine[I]) startLocked(ctx context.Context, id string) error {
	if !e.enabled() {
		return conflictf("%s.", e.kind.off())
	}
	inst, err := e.kind.Store().Instance(id)
	if err != nil {
		return err
	}
	if e.active(id) {
		return nil
	}
	// A store file edited by hand can have anything in it.
	if err := e.kind.Validate(inst); err != nil {
		return err
	}
	p, err := e.placement(ctx)
	if err != nil {
		return err
	}
	if p.Mode == radiance.PlaceHost && (e.kind.Direct == nil || !e.kind.Direct(p)) {
		if e.kind.View(inst).Port == 0 {
			// Added on a container install, or with Docker.
			if err := e.givePort(&inst, "", id); err != nil {
				return err
			}
			if inst, err = e.kind.Store().Update(inst); err != nil {
				return err
			}
		}
		if err := e.checkPort(e.kind.View(inst)); err != nil {
			return err
		}
	}
	indexes := e.kind.View(inst).GPUs
	gpus, err := e.gpus(e.kind.View(inst))
	if err != nil {
		return err
	}
	if err := e.kind.CheckStart(inst, p); err != nil {
		return err
	}
	if err := e.checkFree(indexes, id, true); err != nil {
		return err
	}
	if err := e.s.unloadIdleRouterLLMsOn(ctx, indexes, e.name(id)); err != nil {
		return err
	}
	if err := e.checkFree(indexes, id, false); err != nil {
		return err
	}
	return e.launch(ctx, id, inst, p, gpus)
}

// launch starts the container of an instance that passed its checks. The
// image is pulled the first time, which the log shows.
func (e *managedEngine[I]) launch(ctx context.Context, id string, inst I, p managed.Place, gpus []monitor.GPUInfo) error {
	if err := e.kind.BeforeLaunch(ctx, inst, p); err != nil {
		return err
	}
	spec, err := e.kind.Spec(inst, p, gpus)
	if err != nil {
		return err
	}
	cfg := containerrun.Config{
		Spec:           spec,
		HealthURL:      e.baseURLOf(inst) + "/health",
		HealthReady:    e.kind.HealthReady,
		HealthInterval: e.test.poll,
		HealthTimeout:  e.kind.StartTimeout,
		StopTimeout:    e.kind.StopTimeout,
		ErrorHint:      e.kind.ErrorHint,
		// The list of the run before is no longer true.
		OnReady: func() { e.s.endpointProber.Forget(e.key(id)) },
		OnExit:  func(info process.ExitInfo) { e.logExit(id, info) },
	}
	if e.kind.Started != nil {
		cfg.Started = func(ctx context.Context, containerID string) (string, error) {
			err := e.kind.Started(ctx, inst, p, containerID)
			return e.baseURLOf(inst) + "/health", err
		}
	}
	eng := e.s.engine
	return process.StartWith(e.procs, id, func() process.Starter[containerrun.Config] {
		return containerrun.New(e.kind.Name, eng, e.procs.History())
	}, cfg)
}

// logExit writes to the server log that an instance ended, unless toolchest
// stopped it: a failed pull or start, a crash, or a health check that did
// not pass. The instance's own log has the details.
func (e *managedEngine[I]) logExit(id string, info process.ExitInfo) {
	if info.Stopped {
		return
	}
	// The status first: after a failed health check the container was
	// stopped, so its exit does not say why.
	reason := e.status(id).Error
	if reason == "" && info.Err != nil {
		reason = info.Err.Error()
	}
	slog.Warn("a "+e.kind.Name+" instance ended", "instance", id, "error", cmp.Or(reason, "it stopped by itself, with exit status 0"))
}

// autoStart starts the auto-start instances, when toolchest starts and when
// the engine is switched on. A failure is logged and shown in the
// instance's status.
func (e *managedEngine[I]) autoStart(afterRouter bool) {
	if !e.enabled() {
		return
	}
	var ids []string
	for _, v := range e.views() {
		if v.AutoStart && !e.active(v.ID) {
			ids = append(ids, v.ID)
		}
	}
	e.s.autoStartInstances(e.kind.Name, afterRouter, ids, func(id string) error {
		return e.start(context.Background(), id)
	})
}

// switched follows the engine's switch: off stops every instance, on starts
// the auto-start ones. In the background, since a stop can take half a
// minute.
func (e *managedEngine[I]) switched(was, now bool) {
	if was == now || e == nil {
		return
	}
	go func() {
		e.switchMu.Lock()
		defer e.switchMu.Unlock()
		// As the switch is now, not as it was for this change: two quick
		// changes can get here in the other order.
		if e.enabled() {
			e.autoStart(false)
			return
		}
		// With the lock of a start, so none that began before the switch
		// comes after the stop.
		e.mu.Lock()
		defer e.mu.Unlock()
		e.stopAll()
	}()
}

// --- routing and model lists ---

// baseURLOf is where toolchest reaches an instance's server: its
// container's name on a shared network, or on a host install its port of
// 127.0.0.1 or its container's address (managedKind.Direct).
func (e *managedEngine[I]) baseURLOf(inst I) string {
	if e.test.url != "" {
		return e.test.url
	}
	return e.kind.BaseURL(inst, e.s.inContainer())
}

// baseURL is baseURLOf for the instance id; "" when there is none.
func (e *managedEngine[I]) baseURL(id string) string {
	inst, err := e.kind.Store().Instance(id)
	if err != nil {
		return ""
	}
	return e.baseURLOf(inst)
}

// probed is an instance as the endpoint prober asks it for its models.
func (e *managedEngine[I]) probed(inst I) endpoints.Endpoint {
	v := e.kind.View(inst)
	return endpoints.Endpoint{ID: e.key(v.ID), BaseURL: e.baseURLOf(inst), APIKey: v.APIKey}
}

// models lists the model names of the instances that take requests: a
// running one's with what its /v1/models says, a starting one's as loading,
// and as unloaded those of a stopped one that a request wakes. An instance
// that the user stopped, or that does not answer, is left out.
func (e *managedEngine[I]) models(ctx context.Context) []endpointModel {
	if !e.enabled() {
		return nil
	}
	var out []endpointModel
	for _, inst := range e.instances() {
		v := e.kind.View(inst)
		add := func(m managedServed, rm endpoints.RemoteModel, listed bool) {
			// Not listed in full yet: what the instance's settings say.
			if rm.MaxModelLen <= 0 {
				rm.MaxModelLen = m.Context
				rm.Capabilities.Image = rm.Capabilities.Image || m.Image
			}
			if c := &rm.Capabilities; !c.ReasoningKnown && len(m.Efforts) > 0 {
				c.ReasoningKnown, c.Reasoning, c.ReasoningEfforts = true, true, m.Efforts
			}
			out = append(out, endpointModel{Name: m.Name, Kind: e.kind.kind(), Remote: rm, Listed: listed,
				Managed: managedModel{ID: v.ID, GPUs: v.GPUs, Parallel: m.Parallel}})
		}
		state := "loading"
		switch e.status(v.ID).State {
		case process.StateRunning:
			st := e.s.endpointProber.Status(ctx, e.probed(inst))
			if st.Reachable() {
				for _, m := range e.kind.Served(inst) {
					rm, listed := st.Models[m.Name]
					if e.kind.OwnModelName {
						rm, listed = st.OnlyModel()
					}
					add(m, rm, listed)
				}
			}
			continue
		case process.StateStarting:
		default:
			if !e.s.wakeable(managedWhole(e, v)) {
				continue
			}
			state = "unloaded"
		}
		for _, m := range e.kind.Served(inst) {
			rm := e.s.endpointProber.Remembered(e.key(v.ID), m.Name)
			if e.kind.OwnModelName {
				rm = e.s.endpointProber.RememberedOnly(e.key(v.ID))
			}
			rm.State = state
			add(m, rm, true)
		}
	}
	return out
}
