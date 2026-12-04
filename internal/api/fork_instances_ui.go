package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/syncmap"
)

// forkStartNotes keeps, per fork instance, the hardware warnings of its
// last start, so the Server page can show them under its state. Cleared
// on stop; lost on restart.
type forkStartNotes struct {
	byID syncmap.Map[string, []string]
}

func (n *forkStartNotes) set(id string, notes []string) {
	if len(notes) == 0 {
		n.byID.Delete(id)
		return
	}
	n.byID.Set(id, notes)
}

func (n *forkStartNotes) get(id string) []string {
	notes, _ := n.byID.Get(id)
	return notes
}

// forkRow is one fork instance in the Server page card.
type forkRow struct {
	forks.Instance
	ForkName string
	// SetName is the name of the instance's model set.
	SetName string
	// GPUList is the instance's GPUs with their names, the first one
	// first.
	GPUList []genGPUChoice
	// BuildLabel is the build the instance would run: the chosen one, or
	// the newest of the fork; empty when there is none.
	BuildLabel string
	Status     process.Status
	// SetReady reports whether the instance's model set is downloaded.
	SetReady bool
	Warnings []string
	// DefaultBadge titles the "default" badge of the instance requests
	// to the virtual model name go to now; "" for every other one.
	DefaultBadge string
	// WebUIURL opens llama-server's own web page while the instance
	// runs; WebUINote says why there is no link then.
	WebUIURL  string
	WebUINote string
}

// Active reports whether the instance is starting or running.
func (r forkRow) Active() bool {
	return r.Status.State == process.StateStarting || r.Status.State == process.StateRunning
}

func (s *Server) forkRows(store *forks.Store) []forkRow {
	gpuNames := map[int]string{}
	for _, g := range s.monitor.Current().GPU {
		gpuNames[g.Index] = g.Name
	}
	_, defaultID := s.defaultTargetIDs()
	var rows []forkRow
	for _, inst := range store.Instances() {
		row := forkRow{Instance: inst, ForkName: inst.ForkID,
			Status: s.forkMgr.Status(inst.ID), Warnings: s.forkNotes.get(inst.ID)}
		for _, g := range inst.GPUs() {
			row.GPUList = append(row.GPUList, genGPUChoice{Index: g, Name: gpuNames[g]})
		}
		row.SetName = inst.SetID
		if f, ok := findFork(inst.ForkID); ok {
			row.ForkName = f.Name
			if spec, ok := f.Set(inst.SetID); ok {
				row.SetName = spec.Name
			}
			if b := s.resolveForkBuild(f.ID, inst.BuildID); b != nil {
				row.BuildLabel = b.ID
			}
		}
		if set, err := store.ModelSet(inst.ForkID, inst.SetID); err == nil {
			row.SetReady = set.Complete
		}
		if inst.ID == defaultID {
			row.DefaultBadge = s.defaultBadgeTitle()
		}
		if row.Status.State == process.StateRunning {
			row.WebUIURL, row.WebUINote = s.webUIPortLink(inst.Port)
		}
		rows = append(rows, row)
	}
	return rows
}

// forkFormData feeds the fork_instance_form partial.
type forkFormData struct {
	Forks []forkChoice
	GPUs  []genGPUChoice
	// PortStart and PortEnd are the shared generation port range.
	PortStart, PortEnd int
	// Editing is set when the form changes a stopped instance.
	Editing bool
	Inst    forks.Instance
	// SecondGPU is the edited instance's second GPU, -1 for none.
	SecondGPU int
	// ExtraArgs and ExtraEnv are the instance's values as the fields
	// show them.
	ExtraArgs, ExtraEnv string
}

// forkChoice is one fork in the form, with what the form says about it.
type forkChoice struct {
	forks.Fork
	Sets   []forkSetChoice
	Builds []forkBuildChoice
}

// forkSetChoice is one model set of a fork in the form.
type forkSetChoice struct {
	forks.SetSpec
	Ready bool
}

// SetReady reports whether any of the fork's sets is downloaded.
func (c forkChoice) SetReady() bool {
	for _, set := range c.Sets {
		if set.Ready {
			return true
		}
	}
	return false
}

type forkBuildChoice struct {
	ID string
}

func (s *Server) forkFormChoices(store *forks.Store) forkFormData {
	cfg := s.cfgCopy()
	start, count := cfg.GenPorts(s.inContainer())
	data := forkFormData{PortStart: start, PortEnd: start + count - 1, SecondGPU: -1}
	for _, g := range s.monitor.Current().GPU {
		data.GPUs = append(data.GPUs, genGPUChoice{Index: g.Index, Name: g.Name, Link: g.PCIe})
	}
	vendor := s.monitor.GPUVendor()
	for _, f := range curatedForks() {
		c := forkChoice{Fork: f}
		for _, spec := range f.Sets {
			sc := forkSetChoice{SetSpec: spec}
			if set, err := store.ModelSet(f.ID, spec.ID); err == nil {
				sc.Ready = set.Complete
			}
			c.Sets = append(c.Sets, sc)
		}
		for _, b := range s.builder.SuccessfulBuildsRankedFor(f.ID) {
			// Only builds this machine's GPUs can run.
			if backend, err := generation.BuildBackend(b); err == nil && generation.CheckGPUVendor(backend, vendor) != nil {
				continue
			}
			c.Builds = append(c.Builds, forkBuildChoice{ID: b.ID})
		}
		data.Forks = append(data.Forks, c)
	}
	return data
}

// handleForkInstanceForm is the Add form, or with ?id= the Edit form of
// a stopped instance.
func (s *Server) handleForkInstanceForm(w http.ResponseWriter, r *http.Request) {
	store := s.forkStore(w)
	if store == nil {
		return
	}
	data := s.forkFormChoices(store)
	if id := r.URL.Query().Get("id"); id != "" {
		inst, err := store.Instance(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		if s.forkMgr.IsActive(id) {
			http.Error(w, "stop the instance before editing it", http.StatusConflict)
			return
		}
		data.Editing, data.Inst = true, inst
		if len(inst.ExtraGPUs) > 0 {
			data.SecondGPU = inst.ExtraGPUs[0]
		}
		data.ExtraArgs = joinArgs(inst.ExtraArgs)
		data.ExtraEnv = strings.Join(inst.ExtraEnv, "\n")
	}
	respondHTML(w)
	s.renderPartial(w, "fork_instance_form", data)
}

// joinArgs writes arguments back as one line, quoting those with spaces,
// so ValidateExtraArgs reads them back the same.
func joinArgs(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t\"") {
			a = "'" + a + "'"
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

// handleForkNeeds lists the needs of a fork that this host falls short of
// on the chosen GPUs, for the form's warning box.
func (s *Server) handleForkNeeds(w http.ResponseWriter, r *http.Request) {
	if s.forkStore(w) == nil {
		return
	}
	f, ok := findFork(r.URL.Query().Get("fork"))
	if !ok {
		respondHTML(w)
		return
	}
	gpu, _ := strconv.Atoi(r.URL.Query().Get("gpu"))
	gpus := []int{gpu}
	if second, err := strconv.Atoi(r.URL.Query().Get("second_gpu")); err == nil && second != gpu && f.GPULimit() > 1 {
		gpus = append(gpus, second)
	}
	backend := ""
	if b := s.resolveForkBuild(f.ID, r.URL.Query().Get("build")); b != nil {
		backend, _ = generation.BuildBackend(*b)
	} else if s.monitor.GPUVendor() == "nvidia" {
		backend = "cuda"
	} else if s.monitor.GPUVendor() == "rocm" {
		backend = "rocm"
	}
	var set *forks.SetSpec
	if spec, ok := f.Set(r.URL.Query().Get("set")); ok {
		set = &spec
	}
	respondHTML(w)
	s.renderPartial(w, "fork_needs", forks.CheckNeeds(f, set, s.forkHostInfo(gpus, backend)))
}

// forkReservationAllocations adds the running fork instances to the GPU
// map, each as its whole GPUs, striped as reserved.
func (s *Server) forkReservationAllocations(firstColor int) []models.GPUAllocation {
	if !s.forksEnabled() {
		return nil
	}
	var out []models.GPUAllocation
	for _, inst := range s.forks.Instances() {
		if !s.forkMgr.IsActive(inst.ID) {
			continue
		}
		if a, ok := s.wholeGPUAllocation(forkKey(inst.ID), wholeGPUName(inst.ID, "fork"), inst.GPUs(), firstColor+len(out)); ok {
			out = append(out, a)
		}
	}
	return out
}
