package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// genListenHost is the address generation backends listen on: the same
// as the router's default, so each web UI is reachable on its published
// port the way the chat UI is on 8080.
const genListenHost = "0.0.0.0"

// genInstancesData feeds the gen_instances_table partial.
type genInstancesData struct {
	Rows []genInstanceRow `json:"instances"`
	// EvictOn shows the keep-running buttons: without eviction every
	// instance already keeps its reservation and is never stopped for
	// another.
	EvictOn bool `json:"evict_on"`
}

type genInstanceRow struct {
	generation.Instance
	SetName string                 `json:"set_name"`
	Kind    generation.BackendKind `json:"kind"`
	// BuildLabel is the build the instance runs, or the one it would
	// start with when it has none pinned.
	BuildLabel string         `json:"build"`
	GPUName    string         `json:"gpu_name"`
	Status     process.Status `json:"status"`
	// RigState is "rigging", "ready" or "not measured" for an instance of
	// a per-job kind (rigState); empty for the others.
	RigState string `json:"rig_state,omitempty"`
	// Measuring is true during a measured test run. MeasureNote is what
	// the last one found, MeasureError how it failed, and MeasureAt when it
	// ended; all empty before the first one since llama-toolchest started.
	Measuring    bool      `json:"measuring"`
	MeasureNote  string    `json:"measure_note,omitempty"`
	MeasureError string    `json:"measure_error,omitempty"`
	MeasureAt    time.Time `json:"measure_at,omitzero"`
	// Video instances only: the size the instance may make (VideoLimit),
	// shown in the row, and VideoJSON, what the Measure dialog offers.
	Limit         generation.VideoSize `json:"video_limit,omitzero"`
	LimitMeasured bool                 `json:"video_limit_measured,omitempty"`
	VideoJSON     string               `json:"-"`
	// 3D instances only: the highest resolution of the instance's jobs
	// (TrellisLimit), and the one its Measure dialog starts at.
	Resolution         int  `json:"resolution_limit,omitempty"`
	ResolutionMeasured bool `json:"resolution_limit_measured,omitempty"`
	MeasureResolution  int  `json:"-"`
	// TryJSON3D is what a 3D instance's Try it dialog offers
	// (model3DTryJSON); empty for other kinds.
	TryJSON3D string `json:"-"`
	// SoundJSON is what a sound-effect instance's Try it dialog offers
	// (soundTryJSON); empty for other kinds.
	SoundJSON string `json:"-"`
	// VUpscaleJSON is what a video upscaler's Measure dialog offers.
	VUpscaleJSON string `json:"-"`
	// VUpscaleLimited is true when a video upscaler's build runs it
	// inside --max-vram (stable-diffusion.cpp master-1129 and newer).
	VUpscaleLimited bool `json:"-"`
	// MeasuredStale is true when the last measurement ran with other
	// backend flags than the instance has now (see measuredStale).
	MeasuredStale bool `json:"measured_stale,omitempty"`
	// EditMeasureStale is true when the last measurement's test edit had
	// one image, but edits may have more, so the reservation can be too
	// small (see editMeasureStale).
	EditMeasureStale bool `json:"edit_measure_stale,omitempty"`
	// EditImages is how many images one edit may have now
	// (generation.EditImageLimit); EditImagesDefault and EditImagesMax
	// are what the Measure dialog offers. All 0 for a set that cannot
	// edit; EditImages and EditImagesMax are also 0 when no limit is known.
	EditImages        int `json:"edit_images,omitempty"`
	EditImagesDefault int `json:"edit_images_default,omitempty"`
	EditImagesMax     int `json:"edit_images_max,omitempty"`
	// SuggestedMiB is the reservation the last measurement suggests; 0
	// before any measurement.
	SuggestedMiB int `json:"suggested_mib,omitempty"`
	// WebUIURL opens the backend's own web page; empty unless it is
	// running and its build has one. WebUINote says why there is no link
	// and how to get one, when that is not simply that it is stopped.
	WebUIURL  string `json:"web_ui_url,omitempty"`
	WebUINote string `json:"web_ui_note,omitempty"`
	// BuildNote says why the instance's build cannot run its set.
	BuildNote string `json:"build_note,omitempty"`
	// GPUJobsRunning and GPUJobsWaiting are the image and music jobs on
	// the instance's GPU, whichever instance they are for.
	GPUJobsRunning int `json:"gpu_jobs_running"`
	GPUJobsWaiting int `json:"gpu_jobs_waiting"`
	// GPUHeldBy names what has the GPU while its jobs wait: an LLM
	// measurement (a benchmark, Autotune or Autoconfigure's test load), an
	// LLM load, or a Measure with eviction on.
	GPUHeldBy string `json:"gpu_held_by,omitempty"`
}

// ReservedGiB and the others render the VRAM figures for the table.
func (r genInstanceRow) ReservedGiB() float64  { return float64(r.ReservedMiB) / 1024 }
func (r genInstanceRow) PeakGiB() float64      { return float64(r.MeasuredPeakMiB) / 1024 }
func (r genInstanceRow) SuggestedGiB() float64 { return float64(r.SuggestedMiB) / 1024 }

// BudgetGiB is the budget a video instance runs inside, when smaller than
// the room.
func (r genInstanceRow) BudgetGiB() float64 { return float64(r.BudgetMiB) / 1024 }

// RAMGiB is the most system RAM the backend held during its last
// measurement.
func (r genInstanceRow) RAMGiB() float64 { return float64(r.MeasuredRAMMiB) / 1024 }

// measuredStale says an instance's last measurement ran with other backend
// flags or files than it has now, so its reservation may no longer fit
// what it needs: a catalog set's flags changed after it was measured, or a
// custom set was edited.
//
// A measurement that recorded its files (MeasuredFiles) also recorded its
// flags, and no flags are stored as nil: an upscaler or music set has
// none. Older measurements recorded neither or only the flags. Of those, an
// sd-server catalog instance measured before flags were recorded counts as
// stale: the catalog moved its text encoders to the CPU since.
func measuredStale(inst generation.Instance, set generation.ModelSet) bool {
	if inst.MeasuredPeakMiB == 0 {
		return false
	}
	if inst.MeasuredFiles != nil {
		return !slicesEqual(inst.MeasuredFiles, generation.FilesKey(set)) || !slicesEqual(inst.MeasuredArgs, runArgs(set, inst))
	}
	if inst.MeasuredArgs == nil {
		return set.CatalogID != "" && (set.Kind == generation.KindSD || set.Kind == generation.KindVideo)
	}
	return !slicesEqual(inst.MeasuredArgs, runArgs(set, inst))
}

// editMeasureStale reports whether an edit instance was measured before
// the test edit's image count was recorded: it was measured with one
// image, but edits are held only to the model's limit.
func editMeasureStale(inst generation.Instance, set generation.ModelSet) bool {
	return inst.MeasuredPeakMiB > 0 && inst.MeasuredEditImages == 0 &&
		set.DefaultMeasureEditImages() > 0 && set.MaxEditImages() != 1
}

// LastVideoTime is how long the instance's last video took, for the row,
// e.g. "about 7 min"; empty before its first.
func (r genInstanceRow) LastVideoTime() string {
	return durationText(r.LastVideo.Seconds)
}

// durationText rounds seconds for a person: "about 45 s" under two
// minutes, "about 11 min" up to two hours, then hours and minutes. Empty
// for zero.
func durationText(sec int) string {
	switch {
	case sec <= 0:
		return ""
	case sec < 120:
		return fmt.Sprintf("about %d s", sec)
	case sec < 2*3600:
		return fmt.Sprintf("about %d min", (sec+30)/60)
	default:
		m := (sec + 30) / 60
		return fmt.Sprintf("about %d h %d min", m/60, m%60)
	}
}

// genPortsPublished reports whether a browser can reach the generation
// backend ports. On the host it always can. A container publishes them
// only when setup.sh was told to, and docker-compose.gen-ports.yml (or the
// Quadlet unit) then sets LLAMA_TOOLCHEST_GEN_PORTS=1.
func (s *Server) genPortsPublished() bool {
	return !s.inContainer() || s.cfg.GenPortsPublished
}

// genWebUIURL is where a browser reaches the backend listening on port:
// the external URL's host, as for the chat UI link, on the port as seen
// from outside (a container may publish the range on other host ports).
// Empty when the external URL has no host, or the ports are not published.
func (s *Server) genWebUIURL(port int) string {
	if !s.genPortsPublished() {
		return ""
	}
	cfg := s.cfgCopy()
	u, err := url.Parse(cfg.ExternalURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	inC := s.inContainer()
	start, _ := cfg.GenPorts(inC)
	return fmt.Sprintf("%s://%s:%d", u.Scheme, u.Hostname(), port-start+cfg.GenPublicStart(inC))
}

// genWebUILink is the link to an instance's own web page, or why there is
// none and what to do about it. A stopped instance has neither: the link
// appears once it runs. A build without the web page is reported either
// way, since starting the instance would not help.
func (s *Server) genWebUILink(b *builder.BuildResult, inst generation.Instance, running bool) (link, note string) {
	if !b.HasWebUI {
		return "", "No web UI: this build was made without the \"Built-in web UI\" option, which needs pnpm on the machine that builds. " +
			"To get one, build " + b.ProjectID() + " again on the Builds page with that option on, then use Edit to switch this instance to the new build."
	}
	if !running {
		return "", ""
	}
	return s.webUIPortLink(inst.Port)
}

// webUIPortLink is the link to the web page of a running generation or
// fork instance on port, or why there is none and what to do about it.
func (s *Server) webUIPortLink(port int) (link, note string) {
	if link := s.genWebUIURL(port); link != "" {
		return link, ""
	}
	if !s.genPortsPublished() {
		return "", "No web UI link: this container does not publish the web UI ports. Run setup.sh install again and answer yes to publishing them."
	}
	return "", "No web UI link: set the Server URL in Settings, which gives the host name the link uses."
}

// genFormData feeds the gen_instance_form partial: the choices a new
// instance can be made from, and when editing, the instance's current
// values to fill the form with.
type genFormData struct {
	Sets []generation.ModelSet
	// Builds are the successful builds that can run on this machine's
	// GPUs, by backend kind (sd, which video sets use too, and ace).
	Builds map[generation.BackendKind][]builder.BuildResult
	GPUs   []genGPUChoice
	// ForSet is the set a new instance is for, when the form was opened
	// from that set on the Models page. Sets and Builds then hold only it
	// and the builds of its backend.
	ForSet *generation.ModelSet
	// Missing explains why an instance cannot be made yet, e.g. no
	// downloaded set or no build.
	Missing []string
	// Editing is true for the edit form; the Edit fields hold the
	// instance's current values.
	Editing   bool
	EditID    string
	EditName  string
	EditSet   string
	EditBuild string
	// Image is the container image that runs the instance, shown in
	// place of the build choice, for a set that runs no build.
	Image         string
	EditGPU       int
	EditArgs      string
	EditAutoStart bool
	EditPort      int
	// EditTextGPU is the instance's text model choice (TextModelGPU).
	// TextModelShown shows that choice at first: the set the form opens
	// with puts its text model on the CPU. Picking another set in the form
	// shows or hides it.
	EditTextGPU    bool
	TextModelShown bool
	// PerJob hides the fields that only a server has, at first: the port,
	// the launch arguments and auto-start. The set the form opens with is of
	// a per-job kind. Picking another set in the form shows or hides them.
	PerJob bool
	// PortStart and PortEnd are the generation port range, which a chosen
	// port must be in.
	PortStart, PortEnd int
}

type genGPUChoice struct {
	Index int
	Name  string
	Link  *monitor.PCIeLink
}

func (s *Server) genInstanceRows(store *generation.Store) []genInstanceRow {
	sets := map[string]generation.ModelSet{}
	for _, m := range store.ModelSets() {
		sets[m.ID] = m
	}
	gpuNames := map[int]string{}
	for _, g := range s.monitor.Current().GPU {
		gpuNames[g.Index] = g.Name
	}
	var rows []genInstanceRow
	for _, inst := range store.Instances() {
		row := genInstanceRow{
			Instance: inst, SetName: sets[inst.ModelSetID].Name, Kind: sets[inst.ModelSetID].Kind,
			GPUName: gpuNames[inst.GPU], Status: s.genMgr.Status(inst.ID),
			Measuring: s.genMgr.IsMeasuring(inst.ID),
		}
		if o := s.genMeasure.get(inst.ID); !row.Measuring {
			row.MeasureNote, row.MeasureError, row.MeasureAt = o.Note, o.Err, o.At
		}
		row.MeasuredStale = measuredStale(inst, sets[inst.ModelSetID])
		row.EditMeasureStale = editMeasureStale(inst, sets[inst.ModelSetID])
		if set := sets[inst.ModelSetID]; set.DefaultMeasureEditImages() > 0 {
			row.EditImages = generation.EditImageLimit(inst, set)
			row.EditImagesDefault = set.DefaultMeasureEditImages()
			row.EditImagesMax = cmp.Or(set.MaxEditImages(), maxMeasureEditImages)
			if inst.MeasuredEditImages > 0 {
				// Measure again offers the count it was measured with.
				row.EditImagesDefault = min(inst.MeasuredEditImages, row.EditImagesMax)
			}
		}
		if inst.MeasuredPeakMiB > 0 {
			row.SuggestedMiB = suggestedReservation(inst, row.Kind)
			if inst.MeasuredSuggestedMiB > 0 {
				row.SuggestedMiB = inst.MeasuredSuggestedMiB
			}
		}
		if set := sets[inst.ModelSetID]; set.Kind == generation.KindVideo {
			row.Limit, row.LimitMeasured = generation.VideoLimit(inst, set)
			room, haveRoom := s.genRoomMiB(inst)
			row.VideoJSON = videoMeasureJSON(set, inst, room, haveRoom)
		}
		if set := sets[inst.ModelSetID]; set.Kind == generation.KindAudioCpp {
			row.SoundJSON = soundTryJSON(set)
		}
		if set := sets[inst.ModelSetID]; set.Kind == generation.KindVUpscale {
			row.VUpscaleJSON = vupscaleMeasureJSON(set, inst)
		}
		if row.Kind.PerJob() {
			row.RigState = rigState(inst, row.Status)
			if row.Status.State == process.StateFailed {
				// The last job failed, not the instance: the next one can
				// work. The job and the log say what happened.
				row.Status.State, row.Status.Error = process.StateStopped, ""
			}
		}
		if row.Kind == generation.KindTrellis {
			row.Resolution, row.ResolutionMeasured = generation.TrellisLimit(inst)
			row.MeasureResolution = trellisMeasureResolution(inst)
			row.TryJSON3D = model3DTryJSON(inst)
		}
		if !row.Kind.UsesBuild() {
			// The Build column names the image instead.
			row.BuildLabel = imageShortName(inst.Image)
		} else if b := s.resolveBackendBuild(string(row.Kind), inst.BuildID); b != nil {
			row.BuildLabel = b.ID
			// audiocpp_server runs with --no-ui: its own page would skip
			// toolchest's fixes. The Try it dialog takes its place. The
			// page of trellis-server would skip toolchest's queue and the
			// checks of the picture. A per-job kind has no server, so no page.
			if row.Kind != generation.KindAudioCpp && row.Kind != generation.KindTrellis && !row.Kind.PerJob() {
				row.WebUIURL, row.WebUINote = s.genWebUILink(b, inst, row.Status.State == process.StateRunning)
			}
			row.VUpscaleLimited = row.Kind == generation.KindVUpscale && generation.VUpscaleTakesMaxVRAM(*b)
			if row.Kind == generation.KindVUpscale && !generation.BuildHasDGL(*b) {
				row.BuildNote = "Build " + b.ID + " has no DGL. Video upscaler sets need stable-diffusion.cpp " + generation.VUpscaleMinBuild + " or newer."
			}
			if p := generation.MingBuildProblem(sets[inst.ModelSetID].Recipe, *b); p != "" {
				row.BuildNote = p + "."
			}
		}
		snap := s.genQueue.Snapshot(inst.GPU)
		if snap.Running != nil {
			row.GPUJobsRunning = 1
		}
		row.GPUJobsWaiting, row.GPUHeldBy = len(snap.Waiting), snap.HeldBy
		rows = append(rows, row)
	}
	return rows
}

// videoMeasureJSON is what the Measure dialog offers a video instance:
// its set's presets, frame rate and limits, how long measuring the largest
// took, and, from the instance's measurements inside the budget it runs
// in (the whole room when it has none), what each preset needs (sizeNeed).
func videoMeasureJSON(set generation.ModelSet, inst generation.Instance, room int, haveRoom bool) string {
	presets := generation.VideoPresets(set)
	needs := make([]sizeNeed, len(presets))
	points := 0
	for _, p := range inst.MeasurePoints {
		if p.BudgetMiB == inst.BudgetMiB {
			points++
		}
	}
	for i, p := range presets {
		needs[i] = presetNeed(inst.MeasurePoints, p, inst.BudgetMiB, room, haveRoom)
	}
	info := map[string]any{
		"presets":   presets,
		"needs":     needs,
		"points":    points,
		"fps":       set.DefaultFPS,
		"maxFrames": set.MaxFrames,
		"maxSide":   max(set.MaxWidth, set.MaxHeight),
		"budgetGiB": float64(inst.BudgetMiB) / 1024,
	}
	if haveRoom {
		info["roomGiB"] = float64(room) / 1024
	}
	if e, ok := generation.LookupCatalog(set.CatalogID); ok {
		info["fullMeasureTime"] = e.FullMeasureTime
	}
	b, _ := json.Marshal(info)
	return string(b)
}

// sizeNeed is what one video size needs, for the Measure dialog: GiB, the
// measured or predicted peak (0 when neither is known); Measured, whether
// it was measured; Fit, judged against the room: "fits", "close" (to the
// limit), "maybe" (predicted past it: may not fit) or "over" (will not
// fit: measured past it, or larger than a size that was); empty when
// nothing is known.
type sizeNeed struct {
	GiB      float64 `json:"gib,omitempty"`
	Measured bool    `json:"measured,omitempty"`
	Fit      string  `json:"fit,omitempty"`
}

// predictCloseMiB is how near the room a predicted peak counts as close to
// the limit: near it, sd.cpp may decode in smaller pieces to fit, so the
// line through two measurements no longer holds.
const predictCloseMiB = 2048

// presetNeed is what size needs, from the instance's measurements inside
// budget (0 for the whole room): the measured peak when it was measured at
// that size, else a prediction. It is judged against the room, which the
// reservation may take even inside a smaller budget.
func presetNeed(points []generation.MeasurePoint, size generation.VideoSize, budget, room int, haveRoom bool) sizeNeed {
	var need sizeNeed
	peak, over := 0, false
	for _, p := range points {
		if p.BudgetMiB == budget && p.Frames == size.Frames && p.Width == size.Width && p.Height == size.Height {
			peak, over, need.Measured = p.PeakMiB, p.Over, true
		}
	}
	if !need.Measured {
		var ok bool
		if peak, over, ok = generation.PredictPeak(points, size, budget); !ok && !over {
			return sizeNeed{}
		}
	}
	need.GiB = float64(peak) / 1024
	switch {
	case !haveRoom && !over:
	case over || (need.Measured && peak > room+measureOverheadMiB):
		need.Fit = "over"
	case peak > room+measureOverheadMiB:
		// The line through two sizes ran 2.5 GiB high for LTX-2.3 at
		// Full (28.8 against 26.3 GiB; R9700, 2026-10-29): its decode
		// stops growing with the frames. A prediction alone never says a
		// size will not fit.
		need.Fit = "maybe"
	case peak > room-predictCloseMiB:
		need.Fit = "close"
	default:
		need.Fit = "fits"
	}
	return need
}

func (s *Server) handleGenInstances(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	data := genInstancesData{Rows: s.genInstanceRows(store), EvictOn: s.genEvictOn()}
	if !isHTMX(r) {
		respondJSON(w, data)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "gen_instances_table", data)
}

// handleGenInstanceForm is the form for a new instance. With ?set=<id> it
// is for that set only (the Models page's New instance dialog): the set is
// fixed and only builds of its backend are offered.
func (s *Server) handleGenInstanceForm(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	data := s.genFormChoices(store)
	if id := r.URL.Query().Get("set"); id != "" {
		set, err := store.ModelSet(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		data = s.genFormChoicesFor(data, set)
	}
	respondHTML(w)
	s.renderPartial(w, "gen_instance_form", data)
}

// handleGenInstanceEditForm is the form for changing a stopped instance,
// filled with its current values. It is shown in a dialog, so the
// instance table can keep refreshing underneath.
func (s *Server) handleGenInstanceEditForm(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	inst, ok := s.genInstance(w, r, store)
	if !ok {
		return
	}
	if err := s.genCannotEdit(inst); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	data := s.genFormChoices(store)
	data.Editing, data.EditID, data.EditName = true, inst.ID, inst.Name
	data.EditSet, data.EditBuild, data.EditGPU = inst.ModelSetID, inst.BuildID, inst.GPU
	data.EditArgs, data.EditAutoStart = strings.Join(inst.ExtraArgs, " "), inst.AutoStart
	data.EditPort, data.EditTextGPU = inst.Port, inst.TextModelGPU
	if set, err := store.ModelSet(inst.ModelSetID); err == nil {
		data.TextModelShown, data.PerJob = set.TextModelOnCPU(), set.Kind.PerJob()
		if !set.Kind.UsesBuild() {
			data.Image = generation.AceMusicInstanceImage(inst.Image, s.monitor.GPUVendor())
		}
	}
	respondHTML(w)
	s.renderPartial(w, "gen_instance_form", data)
}

// genFormChoices is what the create and edit forms offer: the downloaded
// sets, the successful builds that can run on this machine's GPUs, and the
// GPUs.
func (s *Server) genFormChoices(store *generation.Store) genFormData {
	data := genFormData{Builds: map[generation.BackendKind][]builder.BuildResult{}}
	cfg := s.cfgCopy()
	start, count := cfg.GenPorts(s.inContainer())
	data.PortStart, data.PortEnd = start, start+count-1
	needBuild := false
	for _, m := range store.ModelSets() {
		if m.Complete {
			data.Sets = append(data.Sets, m)
			needBuild = needBuild || m.Kind.UsesBuild()
		}
	}
	// Video and upscaler sets run on sd builds, so the sd list covers them
	// too.
	haveBuild := false
	for _, kind := range []generation.BackendKind{generation.KindSD, generation.KindAce, generation.KindAudioCpp, generation.KindTrellis, generation.KindSkinTokens} {
		data.Builds[kind] = s.genBuildsFor(kind)
		haveBuild = haveBuild || len(data.Builds[kind]) > 0
	}
	for _, g := range s.monitor.Current().GPU {
		data.GPUs = append(data.GPUs, genGPUChoice{Index: g.Index, Name: g.Name, Link: g.PCIe})
	}
	// The create form opens with the first set selected.
	if len(data.Sets) > 0 {
		data.TextModelShown, data.PerJob = data.Sets[0].TextModelOnCPU(), data.Sets[0].Kind.PerJob()
	}
	if len(data.Sets) == 0 {
		data.Missing = append(data.Missing, "a fully downloaded model set (Models page, Generation models)")
	}
	if needBuild && !haveBuild {
		data.Missing = append(data.Missing, "a successful stable-diffusion.cpp, acestep.cpp, audio.cpp, trellis.cpp or skin-tokens.cpp build (Builds page)")
	}
	return data
}

// genFormChoicesFor narrows the new-instance choices to one set: the set
// itself and the builds of its backend.
func (s *Server) genFormChoicesFor(data genFormData, set generation.ModelSet) genFormData {
	data.ForSet = &set
	data.Sets, data.Missing = []generation.ModelSet{set}, nil
	data.TextModelShown, data.PerJob = set.TextModelOnCPU(), set.Kind.PerJob()
	kind := set.Kind
	if kind == generation.KindVideo || kind == generation.KindUpscale || kind == generation.KindVUpscale {
		kind = generation.KindSD
	}
	data.Builds = map[generation.BackendKind][]builder.BuildResult{kind: data.Builds[kind]}
	if !set.Kind.UsesBuild() {
		data.Builds = map[generation.BackendKind][]builder.BuildResult{}
		data.Image = generation.AceMusicImageFor(s.monitor.GPUVendor())
	}
	if !set.Complete {
		data.Missing = append(data.Missing, "all of "+set.Name+"'s files (the download is not finished)")
	}
	if set.Kind.UsesBuild() && len(data.Builds[kind]) == 0 {
		data.Missing = append(data.Missing, "a successful "+kindProject(set.Kind)+" build for this machine's GPUs (Builds page)")
	}
	return data
}

// genBuildsFor lists the successful builds of the backend that runs kind,
// newest first, leaving out builds this machine's GPUs cannot run (a CUDA
// build on AMD GPUs, or a ROCm build on NVIDIA GPUs).
func (s *Server) genBuildsFor(kind generation.BackendKind) []builder.BuildResult {
	p, ok := builder.ProjectForKind(string(kind))
	if !ok {
		return nil
	}
	vendor := s.monitor.GPUVendor()
	var out []builder.BuildResult
	for _, b := range s.builder.SuccessfulBuildsRankedFor(p.ID) {
		if backend, err := generation.BuildBackend(b); err == nil && generation.CheckGPUVendor(backend, vendor) != nil {
			continue
		}
		out = append(out, b)
	}
	return out
}

// genInstanceFromForm reads the instance fields the create and edit forms
// share, checking them against the store, builds and GPUs.
func (s *Server) genInstanceFromForm(r *http.Request, store *generation.Store, inst *generation.Instance) error {
	if err := r.ParseForm(); err != nil {
		return fmt.Errorf("invalid form: %w", err)
	}
	set, err := store.ModelSet(r.FormValue("model_set"))
	if err != nil {
		return fmt.Errorf("choose a model set: %w", err)
	}
	if !set.Complete {
		return fmt.Errorf("model set %s is not fully downloaded yet", set.Name)
	}
	buildID := r.FormValue("build")
	if set.Kind.UsesBuild() {
		if err := s.checkInstanceBuild(set, buildID); err != nil {
			return err
		}
	} else {
		// ACE Music runs from an image, not a build.
		buildID = ""
		if err := checkImageVendor(s.monitor.GPUVendor()); err != nil {
			return err
		}
	}
	gpu, err := strconv.Atoi(r.FormValue("gpu"))
	if err != nil || gpu < 0 {
		return errors.New("choose a GPU")
	}
	if gpus := s.monitor.Current().GPU; len(gpus) > 0 && gpu >= len(gpus) {
		return fmt.Errorf("this machine has no GPU %d", gpu)
	}
	args, err := generation.ValidateExtraArgs(r.FormValue("extra_args"))
	if err != nil {
		return err
	}
	if set.Kind.PerJob() && len(args) > 0 {
		return errors.New("a rigging instance takes no launch arguments")
	}
	if err := generation.CheckLoraArgs(set, args); err != nil {
		return err
	}
	// The text model choice only means something when the set puts the
	// text model on the CPU.
	textGPU := r.FormValue("text_model") == "gpu" && set.TextModelOnCPU()
	// Running it differently invalidates any VRAM measurement, and the
	// last measurement's note or error with it. A move to a GPU of the
	// same model keeps it: the peak is what the backend needs, which does
	// not depend on the slot.
	gpuChanged := inst.GPU != gpu && !sameGPUModel(s.monitor.Current().GPU, inst.GPU, gpu)
	if inst.ModelSetID != set.ID || !slicesEqual(inst.ExtraArgs, args) || inst.BuildID != buildID || gpuChanged || inst.TextModelGPU != textGPU {
		inst.ReservedMiB, inst.MeasuredPeakMiB, inst.MeasuredAt, inst.MeasureEstimated = 0, 0, time.Time{}, false
		inst.MeasuredSuggestedMiB, inst.MeasuredFrames, inst.MeasuredWidth, inst.MeasuredHeight = 0, 0, 0, 0
		inst.MeasuredWindow, inst.MeasuredResolution = 0, 0
		inst.MeasuredDecodeFallback, inst.LastVideo = false, generation.LastVideo{}
		inst.MeasuredArgs, inst.MeasuredRAMMiB, inst.MeasuredFiles = nil, 0, nil
		inst.BudgetMiB, inst.MeasurePoints = 0, nil
		s.genMeasure.clear(inst.ID)
	}
	inst.ModelSetID, inst.BuildID, inst.GPU, inst.ExtraArgs = set.ID, buildID, gpu, args
	inst.TextModelGPU = textGPU
	if set.Kind == generation.KindAceMusic {
		inst.Image = generation.AceMusicInstanceImage(inst.Image, s.monitor.GPUVendor())
		// A first estimate, so the instance can start before Measure.
		if inst.ReservedMiB == 0 {
			inst.ReservedMiB = generation.AceMusicReservationMiB
		}
	} else {
		inst.Image = ""
	}
	inst.AutoStart = r.FormValue("auto_start") == "on" && !set.Kind.PerJob()
	return nil
}

// checkInstanceBuild checks the build an instance form chose for a set
// that runs a build: there must be one, a chosen one must be what runs,
// and it must suit this machine's GPUs.
func (s *Server) checkInstanceBuild(set generation.ModelSet, buildID string) error {
	build := s.resolveBackendBuild(string(set.Kind), buildID)
	if build == nil {
		return fmt.Errorf("there is no successful %s build to run %s; build one on the Builds page", kindProject(set.Kind), set.Name)
	}
	// resolveBackendBuild falls back to the newest build when the chosen
	// one cannot run the set; refuse that here instead of saving a build
	// that is then quietly not used.
	if buildID != "" && build.ID != buildID {
		return fmt.Errorf("build %s is not a successful %s build, so it cannot run %s; choose another build or Automatic", buildID, kindProject(set.Kind), set.Name)
	}
	backend, err := generation.BuildBackend(*build)
	if err != nil {
		return err
	}
	return generation.CheckGPUVendor(backend, s.monitor.GPUVendor())
}

// checkImageVendor refuses a machine whose GPUs no ACE Music image can
// use: there are images for ROCm and CUDA only.
func checkImageVendor(vendor string) error {
	if vendor != "rocm" && vendor != "nvidia" {
		return errors.New("ACE Music runs on AMD and NVIDIA GPUs only (its container images are built for ROCm and CUDA)")
	}
	return nil
}

// imageShortName is an image reference without its registry and owner,
// e.g. "acemusic-rocm:v0.1.2", for a table cell.
func imageShortName(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

// sameGPUModel reports whether GPUs a and b are the same model with the
// same memory: same name, total VRAM and gfx target. It is false when
// either one is not in gpus, as then there is nothing to compare.
func sameGPUModel(gpus []monitor.GPUInfo, a, b int) bool {
	if a < 0 || b < 0 || a >= len(gpus) || b >= len(gpus) {
		return false
	}
	ga, gb := gpus[a], gpus[b]
	return ga.Name != "" && ga.Name == gb.Name && ga.VRAMTotalMiB == gb.VRAMTotalMiB && ga.Arch == gb.Arch &&
		ga.IsIGPU == gb.IsIGPU && ga.SharesRAM == gb.SharesRAM
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func kindProject(kind generation.BackendKind) string {
	if p, ok := builder.ProjectForKind(string(kind)); ok {
		return p.ID
	}
	return string(kind)
}

func (s *Server) handleGenCreateInstance(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	inst := generation.Instance{Enabled: true}
	if err := s.genInstanceFromForm(r, store, &inst); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		name = s.freeInstanceName(store, inst.ModelSetID)
	}
	inst.Name, inst.ID = name, generation.Slug(name)
	if inst.ID == "" {
		http.Error(w, "the instance needs a name", http.StatusBadRequest)
		return
	}
	if code, err := s.genPortFromForm(r, &inst); err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	if err := store.AddInstance(inst); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, generation.ErrIDTaken) {
			code = http.StatusConflict
		}
		http.Error(w, err.Error(), code)
		return
	}
	s.genInstancesChanged(w, r)
}

// genPortFromForm is portFromForm for a generation instance, whose set
// genInstanceFromForm has read. An instance of a per-job kind has no port.
func (s *Server) genPortFromForm(r *http.Request, inst *generation.Instance) (int, error) {
	if s.genPerJob(*inst) {
		inst.Port = 0
		return 0, nil
	}
	return s.portFromForm(r, &inst.Port, inst.ID, "")
}

// freeInstanceName is the set's ID, or the set's ID with -2, -3 and so on
// when that is taken.
func (s *Server) freeInstanceName(store *generation.Store, base string) string {
	name := base
	for n := 2; ; n++ {
		if _, err := store.Instance(generation.Slug(name)); errors.Is(err, generation.ErrNotFound) {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
}

// handleGenEditInstance changes a stopped instance's set, build, GPU,
// port, auto-start or extra arguments.
func (s *Server) handleGenEditInstance(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	if !parseForm(w, r) { // not under the lock: the client can be slow
		return
	}
	// No rigging run may start between the check and the save.
	unlock := s.lockRigStarts()
	defer unlock()
	inst, ok := s.genInstance(w, r, store)
	if !ok {
		return
	}
	if err := s.genCannotEdit(inst); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err := s.genInstanceFromForm(r, store, &inst); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if code, err := s.genPortFromForm(r, &inst); err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	if err := store.UpdateInstance(inst); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	unlock()
	s.genInstancesChanged(w, r)
}

// genCannotEdit says why an instance cannot be changed now, or nil.
func (s *Server) genCannotEdit(inst generation.Instance) error {
	if err := s.rigBusy(inst); err != nil {
		return err
	}
	if s.genMgr.IsActive(inst.ID) || s.genMgr.IsMeasuring(inst.ID) {
		return errors.New("stop the instance before editing it")
	}
	return nil
}

// genInstance reads the {id} instance, writing a 404 when it is unknown.
func (s *Server) genInstance(w http.ResponseWriter, r *http.Request, store *generation.Store) (generation.Instance, bool) {
	return urlInstance(w, r, store.Instance)
}

// startGenInstance starts an enabled instance that has a VRAM
// reservation, after checking the reservation still fits. Every start
// goes through here (the button, auto-start, the restart after a
// measurement), which is what keeps an enabled instance startable.
func (s *Server) startGenInstance(id string) error {
	store := s.gen
	inst, err := store.Instance(id)
	if err != nil {
		return err
	}
	if !inst.Enabled {
		return fmt.Errorf("instance %s is disabled; enable it first", inst.Name)
	}
	set, err := store.ModelSet(inst.ModelSetID)
	if err != nil {
		return err
	}
	if set.Kind.PerJob() {
		return generation.ErrRigNoStart
	}
	if err := s.genCannotStart(inst); err != nil {
		return err
	}
	if err := s.genFitCheck(inst, inst.ReservedMiB); err != nil {
		return err
	}
	return s.launchGenInstance(inst, set, generation.LaunchOptions{})
}

// launchGenInstance runs an instance with no checks of its own, except that
// llama-toolchest is not shutting down and that the instance does not run
// already: LaunchSpec makes the instance's folders anew, which would take
// them from under a running server.
func (s *Server) launchGenInstance(inst generation.Instance, set generation.ModelSet, opts generation.LaunchOptions) error {
	if s.closing.Load() {
		return errors.New("llama-toolchest is shutting down")
	}
	if s.genMgr.IsActive(inst.ID) {
		return fmt.Errorf("instance %s is already %s", inst.Name, s.genMgr.Status(inst.ID).State)
	}
	if set.Kind == generation.KindAceMusic {
		return s.launchAceMusic(inst, set)
	}
	build := s.resolveBackendBuild(string(set.Kind), inst.BuildID)
	if build == nil {
		return fmt.Errorf("there is no successful %s build to run %s", kindProject(set.Kind), inst.Name)
	}
	if opts.GPUs == nil && s.monitor != nil {
		opts.GPUs = s.monitor.Current().GPU
	}
	cfg, err := generation.LaunchSpec(inst, set, *build, genListenHost, s.cfg.DataDir, opts)
	if err != nil {
		return err
	}
	cfg.OnReady, cfg.OnExit = s.genNotesHooks(inst, set.Kind, build.ID)
	if opts.OnExit != nil {
		notes := cfg.OnExit
		cfg.OnExit = func(info process.ExitInfo) {
			if notes != nil {
				notes(info)
			}
			opts.OnExit(info)
		}
	}
	return s.genMgr.Start(inst.ID, set.Kind, cfg)
}

func (s *Server) handleGenInstanceAction(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	inst, ok := s.genInstance(w, r, store)
	if !ok {
		return
	}
	var err error
	action := chi.URLParam(r, "action")
	perJob := s.genPerJob(inst)
	if perJob && (action == "start" || action == "stop" || action == "restart") {
		http.Error(w, generation.ErrRigNoStart.Error(), http.StatusBadRequest)
		return
	}
	switch action {
	case "start":
		err = s.startGenFromUI(r.Context(), inst)
	case "stop":
		err = s.genMgr.Stop(inst.ID)
	case "restart":
		if err = s.genMgr.Stop(inst.ID); err == nil {
			err = s.startGenFromUI(r.Context(), inst)
		}
	case "enable":
		// Its reservation starts to count now, so it has to fit; with
		// eviction on it counts only once the instance runs, unless the
		// instance is kept running.
		if s.genEvictOn() && !inst.KeepRunning {
			inst.Enabled = true
			err = store.UpdateInstance(inst)
		} else if err = s.genFitCheck(inst, inst.ReservedMiB); err == nil {
			inst.Enabled = true
			err = store.UpdateInstance(inst)
		}
	case "disable":
		if perJob {
			err = s.disableRig(inst.ID)
		} else if err = s.genMgr.Stop(inst.ID); err == nil {
			inst.Enabled = false
			err = store.UpdateInstance(inst)
		}
	case "keep-running":
		// Its reservation now counts even while it is stopped, so an
		// enabled instance has to fit. A running one already counts.
		if inst.Enabled && !s.genMgr.IsActive(inst.ID) {
			err = s.genFitCheck(inst, inst.ReservedMiB)
		}
		if err == nil {
			inst.KeepRunning = true
			err = store.UpdateInstance(inst)
		}
	case "allow-stop":
		inst.KeepRunning = false
		err = store.UpdateInstance(inst)
	default:
		http.Error(w, "unknown action", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.genInstancesChanged(w, r)
}

func (s *Server) handleGenDeleteInstance(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	// No rigging run may start between the check and the deletion.
	unlock := s.lockRigStarts()
	defer unlock()
	inst, ok := s.genInstance(w, r, store)
	if !ok {
		return
	}
	if err := s.rigBusy(inst); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	// Read first: the set can be deleted as soon as no instance uses it.
	set, _ := store.ModelSet(inst.ModelSetID)
	if deleteStoppedInstance(w, s.genMgr.Instances, inst.ID, store.DeleteInstance) {
		if set.Kind == generation.KindTrellis || set.Kind.PerJob() {
			// Its temporary folder can hold the last picture or model.
			// The rest is links to model files, which stay.
			if err := os.RemoveAll(generation.InstanceDir(s.cfgCopy().DataDir, inst.ID)); err != nil {
				slog.Warn("remove a 3D instance's folder", "instance", inst.ID, "error", err)
			}
		}
		if inst.Image != "" {
			// An ACE Music instance's songs and kernel caches.
			if err := os.RemoveAll(generation.AceMusicDataDir(s.cfgCopy().DataDir, inst.ID)); err != nil {
				slog.Warn("remove an ACE Music instance's folder", "instance", inst.ID, "error", err)
			}
			// The instance folder above it, when nothing else is left in
			// it (os.Remove refuses a folder that is not empty).
			os.Remove(generation.InstanceDir(s.cfgCopy().DataDir, inst.ID))
		}
		unlock()
		s.genInstancesChanged(w, r)
	}
}

func (s *Server) handleGenInstanceLogs(w http.ResponseWriter, r *http.Request) {
	if s.genStore(w) == nil {
		return
	}
	streamInstanceLogs(w, r, s.genMgr.Instances)
}

// genInstancesChanged answers a change: the refreshed table for htmx, the
// instance list as JSON otherwise.
func (s *Server) genInstancesChanged(w http.ResponseWriter, r *http.Request) {
	instancesChanged(w, r, "genInstancesChanged", s.handleGenInstances)
}

// autoStartGenInstances starts every enabled auto-start instance. It does
// not depend on the router's own auto-start setting; when the router is
// auto-starting too, it waits until the router is running or has failed.
func (s *Server) autoStartGenInstances(afterRouter bool) {
	// Under cfgMu: this runs in the background, also right after Settings
	// switched generation on, while a further save can change it.
	if !s.genEnabled() {
		return
	}
	// Model files moved at startup must be in place before anything runs.
	s.genMove.wait()
	var ids []string
	for _, inst := range s.gen.Instances() {
		if inst.Enabled && inst.AutoStart {
			ids = append(ids, inst.ID)
		}
	}
	s.autoStartInstances("generation", afterRouter, ids, s.startGenInstance)
}

// genServed reports whether a generation instance can take work: it is
// enabled and has a VRAM reservation. A stopped one starts on its first
// request. genListed says whether clients can see it.
func genServed(inst generation.Instance) bool {
	return inst.Enabled && inst.ReservedMiB > 0
}

// genListed reports whether clients see a generation instance, in
// /v1/models and in Available Models: one that is served, except a rigging
// instance, which has no API yet.
func (s *Server) genListed(inst generation.Instance) bool {
	return genServed(inst) && !s.genPerJob(inst)
}

// genPerJob reports whether an instance's set is of a kind that runs once
// per job and is no server (BackendKind.PerJob).
func (s *Server) genPerJob(inst generation.Instance) bool {
	set, err := s.gen.ModelSet(inst.ModelSetID)
	return err == nil && set.Kind.PerJob()
}
