package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"go.yaml.in/yaml/v3"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/syncmap"
)

// The Server page's Radiance section (#746): the instance table, the add
// and edit dialog with its config check, and the row actions.

// radianceRepo is the Docker Hub repository of Radiance's images.
const radianceRepo = "stilldeadcode/radiance"

// --- the instance table ---

// radianceSectionView is the Radiance card's body.
type radianceSectionView struct {
	// EngineErr says why no engine socket answered; InContainer picks
	// the advice that goes with it.
	EngineErr   string
	InContainer bool
	// PlacementErr says why instances cannot run here (an old engine, a
	// host install).
	PlacementErr string
	// ReadOnly says why radiance.json is not saved; changes are refused
	// then, and the instances it read are still shown and run.
	ReadOnly string
	Rows     []radianceRow
}

// radianceRow is one instance in the table.
type radianceRow struct {
	radiance.Instance
	GPUList []genGPUChoice
	// ImageLabel is the image's tag for Hub images, else the whole
	// reference.
	ImageLabel string
	Updates    radianceUpdateOffer
	Status     radiance.Status
	Fleet      []radianceFleetModel
	FleetErr   string
	// Models are the instance's entries with their context and fit.
	Models []radianceModelView
	// Wakes is set while the instance is stopped and a request would
	// start it (idle stop on, not stopped with the Stop button).
	Wakes bool
}

// radianceModelView is one model entry in the instance table.
type radianceModelView struct {
	Name string
	// Context is the entry's context in tokens (0: Radiance's default),
	// and Fit what Radiance last said about it.
	Context int64
	Fit     radianceFitNote
}

// ContextShort is Context as "256K".
func (m radianceModelView) ContextShort() string { return contextKShort(m.Context) }

// CopyButton copies the name clients send.
func (m radianceModelView) CopyButton() copyButtonData {
	return copyButtonData{Title: "Copy model name", Copy: m.Name}
}

// PluginsLabel is the name of the instance's plugin set, "" for none.
func (r radianceRow) PluginsLabel() string { return radiance.PluginSetLabel(r.Plugins) }

// RollbackTo says what Roll back goes back to: the image before the last
// change, or the build of it, and the plugin set when that or the instance
// now has one.
func (r radianceRow) RollbackTo() string {
	image := r.PrevImage
	if r.PrevImage == r.Image && r.PrevImageDigest != r.ImageDigest {
		image = "the build of " + radianceBuildName(r.Image) + " from before"
		if r.PrevImageDigest != "" {
			image += " (" + shortDigest(r.PrevImageDigest) + ")"
		}
	}
	switch {
	case r.PrevPlugins != "":
		return image + " with " + radiance.PluginSetLabel(r.PrevPlugins)
	case r.Plugins != "":
		return image + " without a plugin set"
	}
	return image
}

// BuildLabel is the build of the image that the instance stays on, "" when
// it runs the one under the tag.
func (r radianceRow) BuildLabel() string { return shortDigest(r.ImageDigest) }

// shortDigest is a digest with 12 of its digits, as the container engines
// show one.
func shortDigest(digest string) string { return digest[:min(len(digest), len("sha256:")+12)] }

// Active reports whether the instance is starting or running.
func (r radianceRow) Active() bool {
	return activeState(r.Status.Status)
}

// Shared is what the row has in common with the other engines' rows.
func (r radianceRow) Shared() instanceRow {
	return instanceRow{Engine: "radiance", Kind: "Radiance", ID: r.ID,
		URL: "/api/radiance/instances/" + r.ID, Target: "#radiance-instances",
		AutoStart: r.AutoStart, Locked: r.Locked, IdleStopMin: r.IdleStopMin,
		Status: r.Status.Status, Wakes: r.Wakes,
		StartTip:    "Start Radiance. It uses each of its GPUs whole, so they must be empty.",
		StartingTip: "Getting the image and starting Radiance. The first pull of an image can take several minutes.",
	}
}

// radianceFleetModel is one model in a running instance's /admin/fleet.
type radianceFleetModel struct {
	ID    string `json:"id"`
	State string `json:"state"`
	// Doing is what a model that is not serving is busy with: loading,
	// restoring, unloading...
	Doing    string `json:"doing"`
	InFlight int    `json:"in_flight"`
	Waiting  int    `json:"waiting"`
	// ChargeBytes is the VRAM it holds on each of its cards.
	ChargeBytes int64 `json:"charge_bytes_per_card"`
}

// VRAMGiB is ChargeBytes in GiB.
func (m radianceFleetModel) VRAMGiB() float64 { return models.BytesToGiB(m.ChargeBytes) }

// DoingNote is Doing when it says more than State. While a model loads,
// Radiance reports "loading" in both, and the table showed it twice.
func (m radianceFleetModel) DoingNote() string {
	if strings.EqualFold(m.Doing, m.State) {
		return ""
	}
	return m.Doing
}

func (s *Server) radianceSection(ctx context.Context) radianceSectionView {
	v := radianceSectionView{InContainer: s.inContainer()}
	if s.radiance == nil {
		return v
	}
	v.ReadOnly = s.radiance.ReadOnlyReason()
	if s.engine == nil {
		v.EngineErr = "No container engine answered."
		if s.engineErr != nil {
			v.EngineErr = capitalize(s.engineErr.Error()) + "."
		}
	} else if _, err := s.radiancePlacement(ctx); err != nil {
		v.PlacementErr = err.Error()
	}
	gpuNames := map[int]string{}
	for _, g := range s.gpuReadings() {
		gpuNames[g.Index] = g.Name
	}
	tags, _ := s.radianceTagsWithin(ctx, 0)
	for _, inst := range s.radiance.Instances() {
		row := radianceRow{Instance: inst, Status: s.radianceStatus(inst.ID)}
		row.APIKey = ""
		row.Wakes = !row.Active() && s.wakeable(s.radianceWhole(inst))
		for _, g := range inst.GPUs {
			row.GPUList = append(row.GPUList, genGPUChoice{Index: g, Name: gpuNames[g]})
		}
		row.ImageLabel, _ = radianceImageInfo(inst.Image, tags)
		row.Updates, _ = s.radianceUpdatesOf(ctx, inst, tags, 0)
		if !radianceStockImage(inst.Image) {
			if to, err := s.radianceNewBuild(ctx, inst, 0); err == nil {
				row.Updates.NewDigest = to.Digest
			}
		}
		if row.Status.State == process.StateRunning {
			row.Fleet, row.FleetErr = s.radianceFleet(ctx, inst)
			if row.FleetErr == "" {
				s.radianceReadFits(ctx, inst)
			}
		}
		for _, m := range inst.Models {
			row.Models = append(row.Models, radianceModelView{Name: m.Name, Context: int64(m.MaxModelLen), Fit: radianceNote(m, s.radianceFits.get(inst, m))})
		}
		v.Rows = append(v.Rows, row)
	}
	return v
}

// radianceImageInfo is an image's label, and a newer Hub tag when tags
// list one updated after the image's own. Images not on the Hub (local
// builds) never have one.
func radianceImageInfo(image string, tags []containerapi.Tag) (label, update string) {
	repo, tag := radianceSplitImage(image)
	if repo != radianceRepo {
		return image, ""
	}
	var mine *containerapi.Tag
	for i := range tags {
		if tags[i].Name == tag {
			mine = &tags[i]
		}
	}
	if mine != nil && len(tags) > 0 && tags[0].Name != tag && tags[0].Updated.After(mine.Updated) {
		update = tags[0].Name
	}
	if containerapi.IsDigest(tag) {
		tag = shortDigest(tag)
	}
	return tag, update
}

// radianceSplitImage splits "docker.io/stilldeadcode/radiance:2.4.1" into
// the repository without the registry and the tag, or the digest.
func radianceSplitImage(image string) (repo, tag string) {
	repo, tag = containerapi.SplitRef(strings.TrimPrefix(strings.TrimPrefix(image, "docker.io/"), "index.docker.io/"))
	if tag == "" {
		tag = "latest"
	}
	return repo, tag
}

// radianceStockImage reports whether an image is one of Radiance's own on
// Docker Hub, with any tag.
func radianceStockImage(image string) bool {
	repo, _ := radianceSplitImage(image)
	return repo == radianceRepo
}

// radianceTagsWait is how long a dialog or an update waits for the list of
// the published images.
const radianceTagsWait = 4 * time.Second

// radianceDigestWait is how long an update waits for the registry of an
// image, which answers or fails before that.
const radianceDigestWait = 15 * time.Second

// radianceTags lists Radiance's Hub tags, newest first.
func (s *Server) radianceTags(ctx context.Context) ([]containerapi.Tag, error) {
	return s.radianceTagsWithin(ctx, radianceTagsWait)
}

// radianceTagsWithin is radianceTags with the time that it waits at most
// for a new list, when the one it has is old.
func (s *Server) radianceTagsWithin(ctx context.Context, wait time.Duration) ([]containerapi.Tag, error) {
	if s.radianceTagsFn != nil {
		return s.radianceTagsFn(ctx)
	}
	return s.radianceTagState.get(ctx, wait, func(ctx context.Context) ([]containerapi.Tag, error) {
		return containerapi.HubTags(ctx, radianceRepo)
	})
}

// radianceFleet reads a running instance's models from /admin/fleet.
func (s *Server) radianceFleet(ctx context.Context, inst radiance.Instance) ([]radianceFleetModel, string) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resp, err := s.radianceGet(ctx, inst, "/admin/fleet")
	if err != nil {
		return nil, "Radiance did not answer."
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Sprintf("Radiance answered HTTP %d.", resp.StatusCode)
	}
	var out struct {
		Models []radianceFleetModel `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, "Radiance's answer could not be read."
	}
	return out.Models, ""
}

func (s *Server) renderRadianceSection(w http.ResponseWriter, r *http.Request) {
	respondHTML(w)
	s.renderPartial(w, "radiance_section", s.radianceSection(r.Context()))
}

// radianceChanged answers an htmx change with the section and tells the
// page to refresh it.
func (s *Server) radianceChanged(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("HX-Trigger", "radianceInstancesChanged")
	s.renderRadianceSection(w, r)
}

// --- the dialog ---

// radianceFormView feeds the radiance_form partial.
type radianceFormView struct {
	Editing    bool
	OriginalID string
	Inst       radiance.Instance
	GPUs       []radianceGPUChoice
	// Tags are the Hub tags; ImageTag is the chosen one, or "other" with
	// OtherImage.
	Tags       []containerapi.Tag
	TagsErr    string
	ImageTag   string
	OtherImage string
	// PluginSets are the plugin sets on the disk, and PluginsMissing the
	// label of the instance's own when it is not one of them.
	PluginSets     []radiance.PluginSet
	PluginsMissing string
	// MaxTP is the number of GPUs on this host.
	MaxTP   int
	Files   []radiance.ModelFile
	Entries []radianceEntryView
	// Error is a refusal or a failed check, shown at the top.
	Error string
	// HostInstall shows the Port field: on a host install each instance
	// has its own port, from PortStart–PortEnd.
	HostInstall        bool
	PortStart, PortEnd int
}

// radianceGPUChoice is one GPU checkbox. Busy names what holds it; Note
// names the idle router models a start unloads.
type radianceGPUChoice struct {
	Index   int
	Name    string
	Checked bool
	Busy    string
	Note    string
}

// radianceEntryView is one model entry row. FileKnown is false when its
// file is not among Files (typed by hand, or not downloaded yet).
type radianceEntryView struct {
	radiance.ModelEntry
	FileKnown bool
	// Fit is what Radiance last said about the entry's context.
	Fit radianceFitNote
}

// ContextK is the context field's value: K tokens, "" for the default.
func (e radianceEntryView) ContextK() string { return contextK(int64(e.MaxModelLen)) }

// TPChoices are the tp values the row's select offers: 1 to MaxTP.
func (v radianceFormView) TPChoices() []int {
	out := make([]int, max(v.MaxTP, 1))
	for i := range out {
		out[i] = i + 1
	}
	return out
}

func (s *Server) radianceFormData(ctx context.Context, inst radiance.Instance, editing bool) radianceFormView {
	v := radianceFormView{Editing: editing, OriginalID: inst.ID, Inst: inst}
	v.Inst.APIKey = ""
	v.Inst.Env = maskEnvLines(inst.Env)
	for _, g := range radianceGPUChoices(s.gpuReadings()) {
		c := radianceGPUChoice{Index: g.Index, Name: g.Name, Checked: slices.Contains(inst.GPUs, g.Index)}
		if busy := s.gpuOccupants(g.Index, "", inst.ID, "", true); len(busy) > 0 {
			c.Busy = "In use by " + strings.Join(busy, ", ") + "."
		} else if idle := s.idleModelNames(g.Index); len(idle) > 0 {
			c.Note = "Starting the instance unloads the idle models on this GPU: " + strings.Join(idle, ", ") + "."
		}
		v.GPUs = append(v.GPUs, c)
	}
	v.MaxTP = len(v.GPUs)
	tags, err := s.radianceTags(ctx)
	if err != nil {
		v.TagsErr = "Docker Hub's tag list could not be read: " + err.Error()
	}
	v.Tags = tags
	switch repo, tag := radianceSplitImage(inst.Image); {
	case inst.Image == "" && len(tags) > 0:
		v.ImageTag = tags[0].Name
	case inst.Image != "" && repo == radianceRepo && slices.ContainsFunc(tags, func(t containerapi.Tag) bool { return t.Name == tag }):
		v.ImageTag = tag
	default:
		v.ImageTag, v.OtherImage = "other", inst.Image
	}
	cfg := s.cfgCopy()
	if !s.inContainer() {
		start, count := cfg.GenPorts(false)
		v.HostInstall, v.PortStart, v.PortEnd = true, start, start+count-1
	}
	v.PluginSets = radiance.ListPluginSets(cfg.ModelsPath())
	if !slices.ContainsFunc(v.PluginSets, func(p radiance.PluginSet) bool { return p.Name == inst.Plugins }) {
		v.PluginsMissing = radiance.PluginSetLabel(inst.Plugins)
	}
	v.Files = radiance.ListModelFiles(cfg.ModelsPath())
	for _, m := range inst.Models {
		v.Entries = append(v.Entries, radianceEntryView{ModelEntry: m, FileKnown: v.hasFile(m.File), Fit: radianceNote(m, s.radianceFits.get(inst, m))})
	}
	return v
}

// idleModelNames names the idle router models on gpu, which the start of a
// Radiance or Basalt instance unloads.
func (s *Server) idleModelNames(gpu int) []string {
	var names []string
	for _, m := range s.radianceIdleLLMs([]int{gpu}) {
		name := m.id
		if reg, err := s.registry.Get(m.id); err == nil && reg != nil {
			name = reg.PublicName()
		}
		names = append(names, name)
	}
	return names
}

// radianceEntryRow is what the radiance_entry_row partial gets: the form
// (for its file and tp choices) and the entry.
type radianceEntryRow struct {
	View  radianceFormView
	Entry radianceEntryView
}

// Row is an entry row of the form.
func (v radianceFormView) Row(e radianceEntryView) radianceEntryRow {
	return radianceEntryRow{View: v, Entry: e}
}

// BlankRow is the row Add model adds: tp 1, no file chosen.
func (v radianceFormView) BlankRow() radianceEntryRow {
	e := radianceEntryView{ModelEntry: radiance.ModelEntry{TP: 1}, FileKnown: len(v.Files) > 0}
	if len(v.Files) > 0 {
		e.File = v.Files[0].Path
	}
	return v.Row(e)
}

func (v radianceFormView) hasFile(f string) bool {
	return slices.ContainsFunc(v.Files, func(m radiance.ModelFile) bool { return m.Path == f })
}

func convertJobModelEntry(job radconvert.Job) radiance.ModelEntry {
	var extraLines []string
	hasMaxNumSeqs := job.ServeHints != nil && strings.Contains(job.ServeHints.ExtraYAML, "max-num-seqs:")
	if !hasMaxNumSeqs {
		extraLines = append(extraLines, "max-num-seqs: 8")
	}
	if job.Target.KVCacheDType != "" {
		extraLines = append(extraLines, "kv-cache-dtype: "+job.Target.KVCacheDType)
	}
	if job.PlannedHostPoolMiB > 0 {
		extraLines = append(extraLines, fmt.Sprintf("host-pool-mib: %d", job.PlannedHostPoolMiB))
	}
	if job.ServeHints != nil {
		if job.ServeHints.Temperature != nil {
			extraLines = append(extraLines, fmt.Sprintf("temp: %g", *job.ServeHints.Temperature))
		}
		if job.ServeHints.TopP != nil {
			extraLines = append(extraLines, fmt.Sprintf("top-p: %g", *job.ServeHints.TopP))
		}
		if job.ServeHints.TopK != nil {
			extraLines = append(extraLines, fmt.Sprintf("top-k: %d", *job.ServeHints.TopK))
		}
		if job.ServeHints.MinP != nil {
			extraLines = append(extraLines, fmt.Sprintf("min-p: %g", *job.ServeHints.MinP))
		}
		if strings.TrimSpace(job.ServeHints.ExtraYAML) != "" {
			extraLines = append(extraLines, strings.TrimSpace(job.ServeHints.ExtraYAML))
		}
	}
	tp := job.Target.TP
	if tp <= 0 {
		tp = 1
	}
	return radiance.ModelEntry{
		Name:        job.OutputSlug,
		File:        job.OutputRelPath,
		TP:          tp,
		MaxModelLen: int(job.Target.TargetContextTokens),
		ExtraYAML:   strings.Join(extraLines, "\n"),
	}
}

// handleRadianceForm is the Add dialog, or with ?id= the Edit dialog.
// When ?convert_job= is given without ?id=, it pre-fills a new instance; when
// both ?id= and ?convert_job= are given, it opens the existing instance for
// editing with the converted model appended as a new row.
func (s *Server) handleRadianceForm(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	inst := radiance.Instance{}
	editing := false
	if id := r.URL.Query().Get("id"); id != "" {
		var err error
		if inst, err = s.radiance.Instance(id); err != nil {
			writeInstanceError(w, r, err)
			return
		}
		editing = true
	}
	if convID := r.URL.Query().Get("convert_job"); convID != "" && s.radConvert != nil {
		if job, err := s.radConvert.Job(convID); err == nil && job.OutputRelPath != "" {
			entry := convertJobModelEntry(job)
			if editing {
				already := false
				usedNames := map[string]bool{}
				for _, m := range inst.Models {
					usedNames[m.Name] = true
					if m.File == entry.File {
						already = true
					}
				}
				if !already {
					if usedNames[entry.Name] {
						base := entry.Name
						for n := 2; ; n++ {
							cand := fmt.Sprintf("%s-%d", base, n)
							if !usedNames[cand] {
								entry.Name = cand
								break
							}
						}
					}
					inst.Models = append(slices.Clone(inst.Models), entry)
				}
			} else {
				inst.Image = job.Image
				gpus := slices.Clone(job.GPUs)
				if entry.TP > 0 && len(gpus) > entry.TP {
					gpus = gpus[:entry.TP]
				}
				inst.GPUs = gpus
				inst.Models = []radiance.ModelEntry{entry}
			}
		}
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_form", s.radianceFormData(r.Context(), inst, editing))
}

// radianceFormImage is the image that the dialog's fields name.
func radianceFormImage(r *http.Request) string {
	if tag := r.FormValue("image_tag"); tag != "" && tag != "other" {
		return radianceRepo + ":" + tag
	}
	return strings.TrimSpace(r.FormValue("image_other"))
}

// radianceFromForm reads an instance from the dialog. Rows are read in
// order: every row sends each field once.
func radianceFromForm(r *http.Request) (radiance.Instance, error) {
	if err := r.ParseForm(); err != nil {
		return radiance.Instance{}, err
	}
	inst := radiance.Instance{
		ID:           strings.TrimSpace(r.FormValue("id")),
		Plugins:      strings.TrimSpace(r.FormValue("plugins")),
		AllowIOURing: r.FormValue("allow_io_uring") == "on",
		AutoStart:    r.FormValue("auto_start") == "on",
		ExtraYAML:    strings.TrimSpace(r.FormValue("extra_yaml")),
		Env:          radiance.ParseEnv(r.FormValue("env")),
	}
	idle, err := idleStopFromForm(r.FormValue("idle_stop_min"))
	if err != nil {
		return inst, err
	}
	inst.IdleStopMin = idle
	for _, g := range r.Form["gpu"] {
		n, err := strconv.Atoi(g)
		if err != nil {
			return inst, fmt.Errorf("GPU %q is not a number", g)
		}
		inst.GPUs = append(inst.GPUs, n)
	}
	inst.Image = radianceFormImage(r)
	names := r.Form["model_name"]
	field := func(name string, i int) string {
		if vals := r.Form[name]; i < len(vals) {
			return strings.TrimSpace(vals[i])
		}
		return ""
	}
	for i := range names {
		m := radiance.ModelEntry{
			Name:      field("model_name", i),
			File:      field("model_file", i),
			ExtraYAML: field("model_yaml", i),
		}
		if m.File == "other" || m.File == "" {
			m.File = field("model_file_other", i)
		}
		if m.Name == "" && m.File == "" {
			continue // an empty row
		}
		m.TP, _ = strconv.Atoi(field("model_tp", i))
		n, err := parseContextK(field("model_context_k", i))
		if err != nil {
			return inst, fmt.Errorf("model %s: %w", m.Name, err)
		}
		m.MaxModelLen = n
		inst.Models = append(inst.Models, m)
	}
	return inst, nil
}

// radianceSaveJob is a dialog save or an update in progress: the image
// pull, for an update the download of its plugins, the config check, then
// the save and what follows it.
type radianceSaveJob struct {
	// Update is set before the save starts, for a move to another image or
	// radiance-ktq build that changes nothing else of the instance; nil for
	// a save of the dialog.
	Update *radianceMove

	mu sync.Mutex
	// Phase is "image", "plugins", "check", "reload" or "done"; Line is the
	// last line of the pull, or the progress of the plugins.
	Phase string
	Line  string
	Image string
	// Plugins is the label of the instance's plugin set.
	Plugins string
	// Form is the dialog to show again when the save fails, with Err.
	Form radianceFormView
	Err  error
	// Saved instance; Message says what was done after the save;
	// AskRestart asks to restart a running instance to apply it.
	ID         string
	Message    string
	AskRestart bool
	done       time.Time
}

// ended is when the save ended, the zero time while it runs.
func (j *radianceSaveJob) ended() time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.done
}

// saveJobs are the saves of a dialog (Radiance's or Basalt's) that run in
// the background, by the token that the dialog asks with.
type saveJobs[J interface{ ended() time.Time }] struct {
	jobs syncmap.Map[string, J]
}

// add stores job under a new token, dropping jobs that ended more than
// 10 minutes ago.
func (j *saveJobs[J]) add(job J) string {
	j.jobs.DeleteFunc(func(_ string, old J) bool {
		end := old.ended()
		return !end.IsZero() && time.Since(end) > 10*time.Minute
	})
	token := randomHex(8)
	j.jobs.Set(token, job)
	return token
}

func (j *saveJobs[J]) get(token string) (J, bool) { return j.jobs.Get(token) }

// view is the save's progress for the dialog. The caller holds mu, or is
// the only one that has the job.
func (j *radianceSaveJob) view(token string) instanceSaveView {
	size := "" // not known for other images
	if radianceStockImage(j.Image) {
		size = "about 1 GB"
	}
	return instanceSaveView{Engine: "radiance", Token: token, Phase: j.Phase, Line: j.Line,
		Image: j.Image, ImageSize: size, Plugins: j.Plugins, CheckText: "Checking the config…",
		ID: j.ID, Message: j.Message, AskRestart: j.AskRestart}
}

// handleRadianceSaveForm checks the dialog, then starts the save job and
// answers with its progress. A refusal shows the dialog again with it.
func (s *Server) handleRadianceSaveForm(w http.ResponseWriter, r *http.Request, editing bool) {
	inst, err := radianceFromForm(r)
	var old radiance.Instance
	oldID := ""
	if editing {
		oldID = chi.URLParam(r, "id")
		if inst.ID == "" {
			inst.ID = oldID
		}
		var lookupErr error
		if old, lookupErr = s.radiance.Instance(oldID); lookupErr != nil {
			writeInstanceError(w, r, lookupErr)
			return
		}
		carryStoredFields(&inst, old)
	}
	fail := func(err error) {
		v := s.radianceFormData(r.Context(), inst, editing)
		if editing {
			v.OriginalID = oldID
		}
		v.Error = capitalize(err.Error())
		respondHTML(w)
		s.renderPartial(w, "radiance_form", v)
	}
	if err == nil {
		err = s.radiancePort(&inst, r.FormValue("port"), cmp.Or(oldID, inst.ID))
	}
	if err != nil {
		fail(err)
		return
	}
	if err := radiance.Validate(inst); err != nil {
		fail(err)
		return
	}
	if !editing {
		if err := radiance.CheckNewID(inst.ID); err != nil {
			fail(err)
			return
		}
		if _, err := s.radiance.Instance(inst.ID); err == nil {
			fail(fmt.Errorf("an instance named %q exists already", inst.ID))
			return
		}
	} else if err := s.checkRadianceRename(oldID, inst.ID); err != nil {
		fail(err)
		return
	}
	if err := s.checkRadianceInstance(inst, oldID); err != nil {
		fail(err)
		return
	}
	p, err := s.radiancePlacement(r.Context())
	if err != nil {
		fail(err)
		return
	}
	s.startRadianceSave(w, r, &radianceSaveJob{}, inst, old, editing, p)
}

// startRadianceSave starts a new save job and answers with its progress.
func (s *Server) startRadianceSave(w http.ResponseWriter, r *http.Request, job *radianceSaveJob, inst, old radiance.Instance, editing bool, p radiance.Placement) {
	job.Phase, job.Image, job.ID, job.Plugins = "check", inst.Image, inst.ID, radiance.PluginSetLabel(inst.Plugins)
	if _, get := s.ktqToGet(job, inst); get {
		job.Phase = "plugins"
	}
	if ok, err := s.engine.ImageExists(r.Context(), inst.ImageRef()); err == nil && !ok {
		job.Phase = "image"
	}
	view := job.view(s.radianceSaves.add(job))
	go s.runRadianceSave(job, inst, old, editing, p)
	respondHTML(w)
	s.renderPartial(w, "radiance_save", view)
}

// radianceImageWithTag is image with its tag or digest replaced, keeping the
// repository as written ("docker.io/stilldeadcode/radiance:2.4.1" stays
// on docker.io).
func radianceImageWithTag(image, tag string) string {
	name, _ := containerapi.SplitRef(image)
	return name + ":" + tag
}

// answerRadianceSave runs a save of a stored instance to its end for the
// API, and answers with the instance and what was done.
func (s *Server) answerRadianceSave(w http.ResponseWriter, r *http.Request, job *radianceSaveJob, inst, old radiance.Instance, p radiance.Placement) {
	s.runRadianceSave(job, inst, old, true, p)
	if job.Err != nil {
		writeInstanceError(w, r, job.Err)
		return
	}
	saved, err := s.radiance.Instance(inst.ID)
	if err != nil {
		writeInstanceError(w, r, err)
		return
	}
	view := s.radianceInstanceView(saved)
	view.Message = job.Message
	if job.AskRestart {
		view.Message = "Saved. Restart the instance to apply the change."
	}
	respondJSON(w, view)
}

// runRadianceSave pulls the image and gets the plugins of an update, checks
// that the plugins can load the models and that Radiance takes the config,
// saves, and applies the change to a running instance: a new image or plugin
// set replaces the container, a change that needs a restart is asked about,
// anything else reloads.
func (s *Server) runRadianceSave(job *radianceSaveJob, inst, old radiance.Instance, editing bool, p radiance.Placement) {
	ctx := context.Background()
	renamed := editing && inst.ID != old.ID
	set := func(f func()) {
		job.mu.Lock()
		f()
		job.mu.Unlock()
	}
	fail := func(err error) {
		shown := inst
		if job.Update != nil {
			// A save from the dialog must not take back what was changed since
			// the update began.
			if now, err := s.radiance.Instance(old.ID); err == nil {
				shown = radianceMoved(now, *job.Update)
			}
		}
		v := s.radianceFormData(ctx, shown, editing)
		if editing {
			v.OriginalID = old.ID
		}
		v.Error = capitalize(err.Error())
		set(func() { job.Phase, job.Form, job.Err, job.done = "done", v, err, time.Now() })
	}
	err := radiance.EnsureImage(ctx, s.engine, inst.ImageRef(), func(line string) {
		set(func() { job.Line = line })
	})
	if err != nil {
		fail(err)
		return
	}
	if b, get := s.ktqToGet(job, inst); get {
		set(func() { job.Phase, job.Line = "plugins", "" })
		wait, cancel := context.WithTimeout(ctx, ktqWaitMax)
		err := s.getKTQSet(wait, b, func(line string) { set(func() { job.Line = line }) })
		cancel()
		if err != nil {
			fail(err)
			return
		}
	}
	set(func() { job.Phase = "check" })
	if err = s.radianceMgr.CheckPlugins(ctx, inst, p); err == nil {
		err = s.radianceMgr.Check(ctx, inst, p)
	}
	if err != nil {
		if renamed {
			_ = os.Remove(radiance.ConfigDir(p.DataDir, inst.ID))
		}
		fail(err)
		return
	}
	if job.Update != nil {
		// The pull and the download can take minutes, in which the user can
		// lock or edit the instance.
		now, err := s.radiance.Instance(old.ID)
		if err == nil && radianceEdited(old, now, p) {
			err = conflictf("Radiance instance %s was changed during the update, so it was not updated. Try again.", old.ID)
		}
		if err != nil {
			fail(err)
			return
		}
		inst, old = radianceMoved(now, *job.Update), now
	}
	wasActive := editing && s.radianceActive(old.ID)
	if renamed && wasActive {
		if err := s.radianceMgr.Stop(old.ID); err != nil {
			_ = os.Remove(radiance.ConfigDir(p.DataDir, inst.ID))
			fail(fmt.Errorf("stop %s before renaming: %w", old.ID, err))
			return
		}
	}
	var saved radiance.Instance
	if renamed {
		saved, err = s.radiance.Rename(old.ID, inst)
	} else if editing {
		saved, err = s.radiance.Update(inst)
	} else {
		saved, err = s.radiance.Add(inst)
	}
	if err != nil {
		if renamed {
			_ = os.Remove(radiance.ConfigDir(p.DataDir, inst.ID))
		}
		fail(err)
		return
	}
	if renamed {
		if err := radiance.RemoveConfigDir(p.DataDir, old.ID); err != nil {
			slog.Warn("remove Radiance config folder", "instance", old.ID, "error", err)
		}
		s.radianceFits.rename(old.ID, saved.ID, saved)
		stopped := s.wholeUse.stoppedByUser(radianceKey(old.ID))
		s.discardRadiance(old.ID)
		s.forgetRadiance(old.ID)
		s.wholeUse.setUserStopped(radianceKey(saved.ID), stopped)
	}
	s.endpointProber.ForgetModels(radianceKey(saved.ID), radianceChangedModels(old, saved), radianceReplacedModels(old, saved))
	msg, ask := "Saved.", false
	if renamed {
		if wasActive {
			if err := s.radianceMgr.StartAsync(saved, p, s.gpuReadings()); err != nil {
				msg = fmt.Sprintf("Saved and renamed %s to %s, but it did not start: %s", old.ID, saved.ID, err.Error())
			} else {
				msg = fmt.Sprintf("Saved. Renamed %s to %s and restarted.", old.ID, saved.ID)
			}
		} else {
			msg = fmt.Sprintf("Saved. Renamed %s to %s.", old.ID, saved.ID)
		}
	} else if editing && wasActive {
		switch {
		case saved.ImageRef() != old.ImageRef() || saved.Plugins != old.Plugins:
			if err := s.radianceMgr.RestartAsync(saved, p, s.gpuReadings()); err != nil {
				msg = "Saved, but the instance did not restart: " + err.Error()
			} else {
				msg = radianceRestartText(old, saved)
			}
		case radianceNeedsRestart(old, saved):
			msg, ask = "Saved.", true
		default:
			oldCfg, _ := p.Config(old)
			newCfg, _ := p.Config(saved)
			if string(oldCfg) != string(newCfg) {
				set(func() { job.Phase = "reload" })
				if err := s.radianceMgr.Reload(ctx, saved, p); err != nil {
					msg = "Saved, but Radiance did not reload its config: " + err.Error() + " Restart the instance to apply it."
				} else {
					msg = "Saved. Radiance reloaded its config."
				}
			}
		}
	}
	set(func() { job.Phase, job.Message, job.AskRestart, job.done = "done", msg, ask, time.Now() })
}

// radianceRestartText says how a running instance restarts after a save
// that changed its image, its plugin set or both.
func radianceRestartText(old, now radiance.Instance) string {
	text := "Saved. The instance restarts"
	switch {
	case now.Image != old.Image:
		text += " on " + now.Image
	case now.ImageDigest != old.ImageDigest:
		text += " on the new build of " + radianceBuildName(now.Image)
	}
	switch {
	case now.Plugins == old.Plugins:
	case now.Plugins == "":
		text += " without a plugin set"
	default:
		text += " with the plugin set " + radiance.PluginSetLabel(now.Plugins)
	}
	return text + "."
}

// radianceChangedModels names the models of old whose context Radiance
// may now list differently: those whose entry changed or is gone, or all
// of them when the instance's GPUs or top-level YAML changed (memory
// settings change how much cache each model gets). The prober drops what
// it remembers of them, so a model that is cold after the save does not
// keep its old context in /v1/models.
func radianceChangedModels(old, now radiance.Instance) []string {
	all := !slices.Equal(old.GPUs, now.GPUs) || old.ExtraYAML != now.ExtraYAML
	return radianceOldModels(old, now, func(was, is radiance.ModelEntry) bool { return all || is != was })
}

// radianceReplacedModels names the models of old whose file changed or
// that are gone from now. The prober drops all it remembers of them, the
// capabilities too: another file can be another kind of model.
func radianceReplacedModels(old, now radiance.Instance) []string {
	return radianceOldModels(old, now, func(was, is radiance.ModelEntry) bool { return is.File != was.File })
}

// radianceOldModels names the models of old that are gone from now, or
// whose entry in now is changed by the test changed.
func radianceOldModels(old, now radiance.Instance, changed func(was, is radiance.ModelEntry) bool) []string {
	var names []string
	for _, m := range old.Models {
		i := slices.IndexFunc(now.Models, func(n radiance.ModelEntry) bool { return n.Name == m.Name })
		if i < 0 || changed(m, now.Models[i]) {
			names = append(names, m.Name)
		}
	}
	return names
}

// radianceNeedsRestart reports whether a running instance must restart
// to apply a change, rather than reload: its GPUs, port, io_uring, its
// environment (a new container), its kernel order, or one of the
// radianceStartKeys. Changes of the image or the plugin set replace the
// container anyway.
func radianceNeedsRestart(old, now radiance.Instance) bool {
	if !slices.Equal(old.GPUs, now.GPUs) || old.Port != now.Port || old.AllowIOURing != now.AllowIOURing || !slices.Equal(old.Env, now.Env) {
		return true
	}
	return old.ConfigKernels() != now.ConfigKernels() || !slices.Equal(radianceStartSettings(old.ExtraYAML), radianceStartSettings(now.ExtraYAML))
}

// radianceStartKeys are the settings of an instance's YAML, by block, that
// Radiance reads only when it starts. It refuses a reload that changes one
// (the check before a reload in its core/fleet/fleet.cpp).
var radianceStartKeys = [][2]string{
	{"scheduler", "keepalive"},
	{"memory", "host-mib"}, {"memory", "host-floor-mib"}, {"memory", "card-headroom-mib"}, {"memory", "queue-reserve"},
}

// radianceStartSettings are the values of radianceStartKeys in an instance's
// YAML, as text; "" for one that is not set.
func radianceStartSettings(text string) []string {
	out := make([]string, len(radianceStartKeys))
	var top map[string]any
	if yaml.Unmarshal([]byte(text), &top) != nil {
		return out
	}
	for i, k := range radianceStartKeys {
		block, _ := top[k[0]].(map[string]any)
		if v, ok := block[k[1]]; ok {
			out[i] = fmt.Sprint(v)
		}
	}
	return out
}

// handleRadianceSaveStatus is the save job's progress, polled by the
// dialog. When the check failed it is the dialog again, with the error.
func (s *Server) handleRadianceSaveStatus(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	job, ok := s.radianceSaves.get(token)
	if !ok {
		http.Error(w, "this save is no longer known; open the dialog again", http.StatusNotFound)
		return
	}
	job.mu.Lock()
	v := job.view(token)
	form, failed := job.Form, job.Err != nil
	job.mu.Unlock()
	respondHTML(w)
	switch {
	case failed:
		s.renderPartial(w, "radiance_form", form)
	case v.Phase == "done" && !v.AskRestart:
		w.Header().Set("HX-Trigger", "radianceInstancesChanged, radianceFormDone")
		s.renderPartial(w, "radiance_save", v)
	case v.Phase == "done":
		w.Header().Set("HX-Trigger", "radianceInstancesChanged")
		s.renderPartial(w, "radiance_save", v)
	default:
		s.renderPartial(w, "radiance_save", v)
	}
}

// --- warnings ---

// radianceWarnings are the dialog's notes. Showing them blocks nothing; a
// save refuses a missing plugin itself.
func (s *Server) radianceWarnings(ctx context.Context, inst radiance.Instance) []string {
	out := s.radiancePluginProblems(ctx, inst)
	if _, note := s.radianceSupported(); note != "" {
		out = append(out, note)
	}
	needMiB := radiance.FreeHostMiB
	for _, m := range inst.Models {
		needMiB += hostPoolMiB(m.ExtraYAML)
	}
	if total := s.hostRAMMiB(); total > 0 && needMiB > total {
		out = append(out, fmt.Sprintf("Radiance may not have enough host RAM: about %d GiB needed, %d GiB in this machine.",
			(needMiB+1023)/1024, total/1024))
	}
	if len(inst.GPUs) > 1 && len(inst.Models) > 0 && !slices.ContainsFunc(inst.Models, func(m radiance.ModelEntry) bool { return m.TP > 1 }) {
		out = append(out, "Each model uses only one of the GPUs. Set tp to use more.")
	}
	return append(out, s.radianceContextWarnings(inst)...)
}

// radiancePluginProblems says which models of the dialog a save would
// refuse because no plugin of the image loads them, and what is wrong with
// a kernel order, which a save does not refuse. It says nothing while the
// form is not complete, or before the image is pulled.
func (s *Server) radiancePluginProblems(ctx context.Context, inst radiance.Instance) []string {
	if !s.radianceEnabled() || s.radianceMgr == nil || s.engine == nil || radiance.Validate(inst) != nil {
		return nil
	}
	if ok, err := s.engine.ImageExists(ctx, inst.ImageRef()); err != nil || !ok {
		return nil
	}
	p, err := s.radiancePlacement(ctx)
	if err != nil {
		return nil
	}
	return append(s.radianceMgr.PluginProblems(ctx, inst, p), s.radianceMgr.KernelNotes(ctx, inst, p)...)
}

// hostPoolMiB is the host-pool-mib value of a model entry's YAML; 0 when
// it is not set.
func hostPoolMiB(text string) int { return yamlInt(text, "host-pool-mib") }

// yamlInt is a top-level integer of a YAML block; 0 when it is not set.
func yamlInt(text, key string) int {
	var m map[string]any
	if yaml.Unmarshal([]byte(text), &m) != nil {
		return 0
	}
	if n, ok := m[key].(int); ok {
		return n
	}
	return 0
}

// hostRAMMiB is this machine's RAM; 0 when unknown.
func (s *Server) hostRAMMiB() int { return s.machine().RAMTotalMiB }

// handleRadianceWarnings answers the dialog's changes with its notes.
func (s *Server) handleRadianceWarnings(w http.ResponseWriter, r *http.Request) {
	inst, _ := radianceFromForm(r)
	respondHTML(w)
	s.renderPartial(w, "radiance_warnings", s.radianceWarnings(r.Context(), inst))
}

// mergeSettingsLimit is how long each field of a merge can be.
const mergeSettingsLimit = 64 << 10

// handleRadianceMergeSettings adds a model card's instance settings
// (card_yaml) to the Instance YAML of the dialog (extra_yaml) and answers
// the new text. Values that the user has set stay, and the answer lists
// them. It stores nothing.
func (s *Server) handleRadianceMergeSettings(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	for _, f := range [][2]string{{"extra_yaml", "the Instance YAML"}, {"env", "the Environment"}, {"card_yaml", "the card's settings"}} {
		if len(r.Form.Get(f[0])) > mergeSettingsLimit {
			answerError(w, r, http.StatusBadRequest, fmt.Errorf("%s may not be longer than %d KiB", f[1], mergeSettingsLimit>>10))
			return
		}
	}
	merged, added, kept, err := radiance.MergeInstanceYAML(r.Form.Get("extra_yaml"), radiance.ParseEnv(r.Form.Get("env")), r.Form.Get("card_yaml"))
	if err != nil {
		answerError(w, r, http.StatusBadRequest, err)
		return
	}
	respondJSON(w, struct {
		YAML  string                 `json:"yaml"`
		Added []string               `json:"added"`
		Kept  []radiance.KeptSetting `json:"kept"`
	}{merged, append([]string{}, added...), append([]radiance.KeptSetting{}, kept...)})
}

// --- logs and the GPU map ---

// handleRadianceInstanceLogs streams an instance's log lines.
func (s *Server) handleRadianceInstanceLogs(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := s.radiance.Instance(id); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	streamInstanceLogs(w, r, s.radianceMgr)
}

// radianceReservationAllocations adds the Radiance instances that hold
// their GPUs (active or locked) to the GPU map, each as its whole GPUs, striped as reserved.
func (s *Server) radianceReservationAllocations(firstColor int) []models.GPUAllocation {
	if !s.radianceEnabled() {
		return nil
	}
	var out []models.GPUAllocation
	for _, inst := range s.radiance.Instances() {
		if !s.radianceHolds(inst) {
			continue
		}
		if a, ok := s.wholeGPUAllocation(radianceKey(inst.ID), wholeGPUName(inst.ID, "Radiance"), inst.GPUs, firstColor+len(out)); ok {
			out = append(out, a)
		}
	}
	if jobID, gpus := s.radConvertActiveGPUs(); jobID != "" {
		if a, ok := s.wholeGPUAllocation("radconvert:"+jobID, wholeGPUName("convert", "Radiance Convert"), gpus, firstColor+len(out)); ok {
			out = append(out, a)
		}
	}
	return out
}

var errRadianceNoPrev = errors.New("there is no earlier image to roll back to")
