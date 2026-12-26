package api

import (
	"fmt"
	"net/http"
	"slices"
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
	// SetName is the name of the instance's model set, and PresetLabel
	// its card preset ("16dense, no display"; "" for none).
	SetName     string
	PresetLabel string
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
	// Wakes is set while the instance is stopped and a request would
	// start it (idle stop on, not stopped with the Stop button).
	Wakes bool
}

// Active reports whether the instance is starting or running.
func (r forkRow) Active() bool {
	return activeState(r.Status)
}

// Shared is what the row has in common with the other engines' rows.
func (r forkRow) Shared() instanceRow {
	return instanceRow{Engine: "fork", Kind: "fork", ID: r.ID,
		URL: "/api/forks/instances/" + r.ID, Query: "?fork=" + r.ForkID, Target: "closest .fork-instances",
		AutoStart: r.AutoStart, Locked: r.Locked, IdleStopMin: r.IdleStopMin,
		Status: r.Status, Wakes: r.Wakes,
		StartTip:    "Start the fork server. It uses each of its GPUs whole, so they must be empty.",
		StartingTip: "Loading the model. A large model can take several minutes.",
	}
}

func (s *Server) forkRows(store *forks.Store) []forkRow {
	gpuNames := map[int]string{}
	for _, g := range s.monitor.Current().GPU {
		gpuNames[g.Index] = g.Name
	}
	_, defaultID := s.defaultTargetIDs()
	var rows []forkRow
	for _, inst := range store.Instances() {
		if !s.forkOn(inst.ForkID) {
			continue
		}
		row := forkRow{Instance: inst, ForkName: inst.ForkID,
			Status: s.forkMgr.Status(inst.ID), Warnings: s.forkNotes.get(inst.ID)}
		row.Wakes = !row.Active() && s.wakeable(s.forkWhole(inst))
		for _, g := range inst.GPUs() {
			row.GPUList = append(row.GPUList, genGPUChoice{Index: g, Name: gpuNames[g]})
		}
		row.SetName = inst.SetID
		if inst.Preset != "" {
			row.PresetLabel = inst.Preset
			if inst.Headless {
				row.PresetLabel += ", no display"
			}
		}
		if f, ok := findFork(inst.ForkID); ok {
			row.ForkName = f.Name
			if spec, ok := f.Set(inst.SetID); ok {
				row.SetName = spec.Name
			}
			if b := s.resolveForkBuild(f.ID, inst.BuildID); b != nil {
				row.BuildLabel = b.ID
			}
		}
		if inst.ModelID != "" {
			row.SetName = inst.ModelID + " (chat model)"
			_, err := s.forkRouterModel(inst.ModelID)
			row.SetReady = err == nil
		} else if set, err := store.ModelSet(inst.ForkID, inst.SetID); err == nil {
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
	// Preselect is the fork the Add form opens with (?fork=, from that
	// fork's tab); empty for the first.
	Preselect string
	// ChatModels are the router's downloaded chat models, for forks that
	// run any model, sorted by ID.
	ChatModels []string
	GPUs       []genGPUChoice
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
	for _, m := range s.registry.ListServing() {
		if m.Kind() == models.KindChat {
			data.ChatModels = append(data.ChatModels, m.ID)
		}
	}
	slices.Sort(data.ChatModels)
	vendor := s.monitor.GPUVendor()
	for _, f := range s.onForks() {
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
	data.Preselect = r.URL.Query().Get("fork")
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
		data.ExtraEnv = strings.Join(maskEnvLines(inst.ExtraEnv), "\n")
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

// forkPresetData feeds the fork_preset_field partial.
type forkPresetData struct {
	Presets  []forks.Preset
	Selected string
	Headless bool
	// ShowHeadless reports whether the selected preset has a variant
	// for a GPU with no display.
	ShowHeadless bool
	// Note warns that the smallest chosen GPU is below the selected
	// preset's card size.
	Note string
}

// handleForkPreset is the instance form's card preset field for a fork,
// set and GPUs: the set's presets and None, with the stored preset
// selected (preset=, headless=) when it is one of them, else the one
// SuggestPreset picks. Empty for a set without presets.
func (s *Server) handleForkPreset(w http.ResponseWriter, r *http.Request) {
	if s.forkStore(w) == nil {
		return
	}
	q := r.URL.Query()
	respondHTML(w)
	_, set, ok := findForkSet(q.Get("fork"), q.Get("set"))
	if !ok || len(set.Presets) == 0 {
		return
	}
	var totals []int
	gpu, err := strconv.Atoi(q.Get("gpu"))
	if err == nil {
		totals = append(totals, s.gpuTotalMiB(gpu))
	}
	if second, err := strconv.Atoi(q.Get("second_gpu")); err == nil && second != gpu {
		totals = append(totals, s.gpuTotalMiB(second))
	}
	data := forkPresetData{Presets: set.Presets, Selected: forks.SuggestPreset(set, totals)}
	if q.Has("preset") {
		want := q.Get("preset")
		if _, ok := set.Preset(want); ok || want == "" {
			data.Selected = want
			data.Headless = q.Get("headless") == "true"
		}
	}
	if p, ok := set.Preset(data.Selected); ok {
		data.Headless = data.Headless && p.Headless
		data.ShowHeadless = p.Headless
		smallest := 0
		for i, mib := range totals {
			if i == 0 || mib < smallest {
				smallest = mib
			}
		}
		if smallest > 0 && smallest < p.MinVRAMMiB {
			data.Note = fmt.Sprintf("This GPU has %.1f GiB. The %s preset is made for a %s.", float64(smallest)/1024, p.Name, p.Label)
		}
	}
	s.renderPartial(w, "fork_preset_field", data)
}

// forkReservationAllocations adds the fork instances that hold their
// GPUs (running, starting or locked) to the GPU map, each as its whole GPUs, striped as reserved.
func (s *Server) forkReservationAllocations(firstColor int) []models.GPUAllocation {
	if !s.forksEnabled() {
		return nil
	}
	var out []models.GPUAllocation
	for _, inst := range s.forks.Instances() {
		if !s.forkHolds(inst) {
			continue
		}
		if a, ok := s.wholeGPUAllocation(forkKey(inst.ID), wholeGPUName(inst.ID, "fork"), inst.GPUs(), firstColor+len(out)); ok {
			out = append(out, a)
		}
	}
	return out
}
