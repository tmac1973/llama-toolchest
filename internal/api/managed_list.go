package api

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/enginekey"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// The managed engines: engines that toolchest runs in containers through
// the shared code of managed_engine.go. This file has their list, and what
// the rest of toolchest asks all of them: which GPUs, ports and model names
// they have. Code that names one engine in a loop or a sum uses this list,
// so a new engine is in all of those places once it is in the list.

// managedInfo is what is known of a managed engine without its instances.
type managedInfo struct {
	// Name is the engine's name in messages: "Basalt".
	Name string
	// Prefix starts the key of each instance (instance_keys.go): "basalt:".
	Prefix string
	// On reads the engine's switch.
	On func(config.Config) bool
	// WakeHold is how long a request waits for an instance that it woke; 0
	// is the usual time (wakeHold).
	WakeHold time.Duration
}

// kind is the engine's word in addresses, events and upstream.Kind:
// "basalt".
func (i managedInfo) kind() string { return strings.TrimSuffix(i.Prefix, ":") }

// key is an instance's key: "basalt:main".
func (i managedInfo) key(id string) string { return i.Prefix + id }

// off is the answer to a request while the engine is off.
func (i managedInfo) off() string { return i.Name + " is switched off; switch it on in Settings" }

var basaltInfo = managedInfo{Name: "Basalt", Prefix: enginekey.Basalt,
	On: func(c config.Config) bool { return c.BasaltEnabled }}

// A start of a Strata instance loads its model, which took up to two and a
// half minutes.
var strataInfo = managedInfo{Name: "Strata", Prefix: enginekey.Strata, WakeHold: 5 * time.Minute,
	On: func(c config.Config) bool { return c.StrataEnabled }}

// managedInfos are the managed engines, in the order of the pages.
var managedInfos = []managedInfo{basaltInfo, strataInfo}

// managedInfoOf is the managed engine whose instance has the key. ok is
// false for the key of anything else.
func managedInfoOf(key string) (info managedInfo, id string, ok bool) {
	for _, info := range managedInfos {
		if id, ok := strings.CutPrefix(key, info.Prefix); ok {
			return info, id, true
		}
	}
	return managedInfo{}, "", false
}

// wholeGPUInstances names the kinds of instances that hold their GPUs whole:
// "fork, Radiance, Basalt and Strata instances".
func wholeGPUInstances() string {
	names := []string{"fork", "Radiance"}
	for _, info := range managedInfos {
		names = append(names, info.Name)
	}
	return joinAnd(names) + " instances"
}

// joinAnd is "a", "a and b" or "a, b and c".
func joinAnd(words []string) string {
	last := len(words) - 1
	if last < 1 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:last], ", ") + " and " + words[last]
}

// managedView is what the shared code reads of an instance.
type managedView struct {
	ID string
	// GPUs are the GPUs that the instance holds whole.
	GPUs []int
	// Image is the container's image, and PrevImage the one before the last
	// change, "" when there is none.
	Image, PrevImage string
	APIKey           string
	// Port is the port on a host install; 0 on a container install.
	Port        int
	AutoStart   bool
	IdleStopMin int
	Locked      bool
	// Models are the names that clients send.
	Models []string
}

// anyManagedEngine is a managed engine, without the type of its instances.
// managedEngine has the comments on its methods.
type anyManagedEngine interface {
	info() managedInfo
	enabled() bool
	readOnlyReason() string
	views() []managedView
	status(id string) process.Status
	active(id string) bool
	held() []managedView
	start(ctx context.Context, id string) error
	stop(id string) error
	waitRunning(ctx context.Context, id string) error
	stopAll()
	autoStart(afterRouter bool)
	baseURL(id string) string
	models(ctx context.Context) []endpointModel
}

// managedEngines are the managed engines that are set up, on or off, in the
// order of the pages.
func (s *Server) managedEngines() []anyManagedEngine {
	var out []anyManagedEngine
	if s.basaltEngine != nil {
		out = append(out, s.basaltEngine)
	}
	if s.strataEngine != nil {
		out = append(out, s.strataEngine)
	}
	return append(out, s.testManaged...)
}

// managedEnabled reports whether any managed engine is on.
func (s *Server) managedEnabled() bool {
	return slices.ContainsFunc(s.managedEngines(), anyManagedEngine.enabled)
}

// hasManagedInstances reports whether a managed engine is on with any
// instance.
func (s *Server) hasManagedInstances() bool {
	return slices.ContainsFunc(s.managedEngines(), func(e anyManagedEngine) bool { return e.enabled() && len(e.views()) > 0 })
}

// managedNameOwner is the managed instance that has a model name, such as
// "Basalt instance main", also while its engine is off. It leaves out the
// instance with the key skipKey, and is "" when no other one has the name.
func (s *Server) managedNameOwner(model, skipKey string) string {
	for _, e := range s.managedEngines() {
		for _, v := range e.views() {
			if slices.Contains(v.Models, model) && e.info().key(v.ID) != skipKey {
				return e.info().Name + " instance " + v.ID
			}
		}
	}
	return ""
}

// --- GPU holds ---

// managedGPUOccupants names the managed instances that hold a GPU, leaving
// out the one with the key skipKey.
func (s *Server) managedGPUOccupants(gpu int, skipKey string) []string {
	var out []string
	for _, e := range s.managedEngines() {
		for _, v := range e.held() {
			if slices.Contains(v.GPUs, gpu) && e.info().key(v.ID) != skipKey {
				out = append(out, v.ID+" ("+e.info().Name+")")
			}
		}
	}
	return out
}

// managedVRAM adds the instances that hold their GPUs to the per-GPU
// reservations, each with its whole GPUs: these engines fill a GPU with a
// model. Using is what the GPU shows used while the instance is active,
// since the container's own process is not visible from here.
func (s *Server) managedVRAM(out map[int]*genVRAM) {
	for _, e := range s.managedEngines() {
		for _, v := range e.held() {
			active := e.active(v.ID)
			for _, gpu := range v.GPUs {
				using := 0
				if active {
					using = s.gpuUsedMiB(gpu)
				}
				s.reserveWholeGPU(out, gpu, using, wholeGPUName(v.ID, e.info().Name))
			}
		}
	}
}

// managedReservationAllocations adds the instances that hold their GPUs to
// the GPU map, each as its whole GPUs, striped as reserved.
func (s *Server) managedReservationAllocations(firstColor int) []models.GPUAllocation {
	var out []models.GPUAllocation
	for _, e := range s.managedEngines() {
		for _, v := range e.held() {
			if a, ok := s.wholeGPUAllocation(e.info().key(v.ID), wholeGPUName(v.ID, e.info().Name), v.GPUs, firstColor+len(out)); ok {
				out = append(out, a)
			}
		}
	}
	return out
}

// managedPorts adds the ports of the managed instances to used, leaving out
// the instance with the key skipKey. They have ports only on a host
// install.
func (s *Server) managedPorts(used map[int]string, skipKey string) {
	for _, e := range s.managedEngines() {
		for _, v := range e.views() {
			if v.Port != 0 && e.info().key(v.ID) != skipKey {
				used[v.Port] = v.ID + " (" + e.info().Name + ")"
			}
		}
	}
}

// managedWhole is an instance as idle stop and wake see it.
func managedWhole(e anyManagedEngine, v managedView) wholeInst {
	return wholeInst{
		key: e.info().key(v.ID), kind: e.info().Name, id: v.ID, gpus: v.GPUs,
		idleStopMin: v.IdleStopMin, locked: v.Locked, hold: e.info().WakeHold,
		status:      func() process.Status { return e.status(v.ID) },
		start:       func(ctx context.Context) error { return e.start(ctx, v.ID) },
		stop:        func() error { return e.stop(v.ID) },
		waitRunning: func(ctx context.Context) error { return e.waitRunning(ctx, v.ID) },
	}
}

// --- routing ---

// managedRoute is where a model name goes while an instance of a managed
// engine that is on serves it.
func (s *Server) managedRoute(model string) (upstream, bool) {
	if model == "" {
		return upstream{}, false
	}
	for _, e := range s.managedEngines() {
		if !e.enabled() {
			continue
		}
		for _, v := range e.views() {
			if !slices.Contains(v.Models, model) {
				continue
			}
			u := upstream{Kind: e.info().kind(), ID: v.ID, APIKey: v.APIKey}
			u.setState(e.status(v.ID).State, func() string { return e.baseURL(v.ID) })
			return u, true
		}
	}
	return upstream{}, false
}

// readyManaged is readyRadiance for an upstream of a managed engine. It
// does nothing for any other one.
func (s *Server) readyManaged(ctx context.Context, u *upstream) (end func()) {
	for _, e := range s.managedEngines() {
		if e.info().kind() != u.Kind || !e.enabled() {
			continue
		}
		views := e.views()
		i := slices.IndexFunc(views, func(v managedView) bool { return v.ID == u.ID })
		if i < 0 {
			break
		}
		end, notReady, loading := s.enterWhole(ctx, managedWhole(e, views[i]))
		u.NotReady, u.Loading = notReady, loading
		if notReady == "" {
			u.BaseURL = e.baseURL(u.ID)
		}
		return end
	}
	return func() {}
}

// managedModels lists the models of the managed instances that take
// requests.
func (s *Server) managedModels(ctx context.Context) []endpointModel {
	var out []endpointModel
	for _, e := range s.managedEngines() {
		out = append(out, e.models(ctx)...)
	}
	return out
}
