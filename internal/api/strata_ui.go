package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// The Server page's Strata tab (#1046): the button for the first image, the
// instance table, and the add and edit dialog with its save progress. The
// dialog's script is web/static/strata-form.js.

// --- the instance table ---

// strataSectionView is the Strata tab's list.
type strataSectionView struct {
	managedSection
	// Get is set while no image is on this machine: the tab then has the
	// button for it, or the progress of the pull.
	Get *strataImageJSON
	// Looking is set during the first scan of the model files, and ScanError
	// says why a scan failed.
	Looking   bool
	ScanError string
	// NoModels is set when Strata can start none of the model files.
	NoModels bool
	Rows     []strataRow
	// Old are the images that no instance uses, nil when there are none.
	Old *strataOldImages
}

// strataRow is one instance in the table.
type strataRow struct {
	strata.Instance
	managedRow
	// Context is what the running server says, or what the settings say. 0
	// lets Strata choose.
	Context int
	// Draft is "on" or "off", "" when it is not known, and DraftTip why it
	// is off.
	Draft, DraftTip string
	// VRAMMiB is what the whole GPUs show used while the instance runs.
	VRAMMiB int
	// Tested is the version that this toolchest was tested with, when the
	// instance is older and Update is another one; "" when not.
	Tested string
	// These are the questions before the change to Update, to Tested and back
	// to PrevLabel; "" asks nothing.
	UpdateAsk, TestedAsk, RollBackAsk string
	shared                            instanceRow
}

// Shared is what the row has in common with the other engines' rows.
func (r strataRow) Shared() instanceRow { return r.shared }

// GPU is the number of each GPU, in the order of GPUName.
func (r strataRow) GPU() string {
	var out []string
	for _, gpu := range slices.Sorted(slices.Values(r.GPUs)) {
		out = append(out, strconv.Itoa(gpu))
	}
	return strings.Join(out, ", ")
}

// MainText says which one of several GPUs is the Main card.
func (r strataRow) MainText() string {
	if len(r.GPUs) < 2 {
		return ""
	}
	return fmt.Sprintf("The Main card is GPU %d. It holds the last layers and the draft model.", r.GPUs[len(r.GPUs)-1])
}

// ContextShort is Context as "64K".
func (r strataRow) ContextShort() string { return contextKShort(int64(r.Context)) }

func (r strataRow) VRAMGiB() float64 { return float64(r.VRAMMiB) / 1024 }

// CopyButton copies the name clients send.
func (r strataRow) CopyButton() copyButtonData {
	return copyButtonData{Title: "Copy model name", Copy: r.Model.Name}
}

func (s *Server) strataSection(ctx context.Context) strataSectionView {
	v := strataSectionView{managedSection: s.strataEngine.section(ctx)}
	insts := s.strata.Instances()
	for _, inst := range insts {
		v.Rows = append(v.Rows, s.strataRowOf(ctx, inst, insts))
	}
	if v.Problem != "" {
		return v
	}
	image, err := s.strataImageStatus(ctx)
	if old, oldErr := s.strataOldImages(ctx); len(old.Images) > 0 {
		v.Old = &old
	} else {
		err = cmp.Or(err, oldErr)
	}
	switch {
	case err != nil:
		v.Problem = capitalize(err.Error())
		return v
	case image.Installed == "" || image.Pulling:
		v.Get = &image
		return v
	}
	lib, err := s.strataLibrary.json()
	if lib.neverSeen(err) && !lib.Scanning {
		// The image came another way, such as with a save.
		s.scanStrataLibrary()
		lib.Scanning = true
	}
	switch {
	case lib.Scanning:
		v.Looking = len(lib.Builds) == 0
	case err != nil:
		v.ScanError = err.Error()
	default:
		v.NoModels = !slices.ContainsFunc(lib.Builds, func(b strata.Build) bool { return b.CanStart })
	}
	return v
}

func (s *Server) strataRowOf(ctx context.Context, inst strata.Instance, all []strata.Instance) strataRow {
	e := s.strataEngine
	common, listed := e.row(ctx, inst)
	row := strataRow{Instance: inst, managedRow: common, Context: strataContextSize(inst, listed), shared: common.instanceRow(strataInfo, e.kind.View(inst))}
	row.APIKey = ""
	s.offerVersions(&row)
	row.shared.StartTip = "Start Strata. It uses the whole GPU, so nothing else may hold it. Idle LLMs on it unload."
	if len(inst.GPUs) > 1 {
		row.shared.StartTip = "Start Strata. It uses each of its GPUs whole, so nothing else may hold one of them. Idle LLMs on them unload."
	}
	row.shared.StartingTip = "Strata loads the model from the disk. It does not say how much is done. A large model can take several minutes."
	row.shared.StartingText = "Loading the model"
	if at := common.Status.StartedAt; !at.IsZero() {
		row.shared.StartingText += " " + shortDuration(time.Since(at))
	}
	if !common.Active() {
		row.shared.DeleteNote = s.strataDeleteNote(inst, all)
	} else if common.Status.HealthOK || listed != nil {
		for _, gpu := range inst.GPUs {
			row.VRAMMiB += s.gpuUsedMiB(gpu)
		}
	}
	if on, known := s.strataDraft(inst); known {
		switch {
		case on:
			row.Draft, row.DraftTip = "on", "A small model guesses the next tokens. This makes Strata write faster."
		case inst.Model.NoDraft:
			row.Draft, row.DraftTip = "off", "You turned it off in the settings of this instance. Strata writes more slowly without it."
		default:
			row.Draft, row.DraftTip = "off", strataNoDraft(inst.Model)
		}
	}
	return row
}

// strataContextSize is the context of an instance: what its running server
// lists, else what its settings say. 0 means that Strata chooses.
func strataContextSize(inst strata.Instance, listed map[string]endpoints.RemoteModel) int {
	size := inst.Model.Context
	for _, m := range listed { // Strata lists one model, under a name of its own
		size = cmp.Or(m.MaxModelLen, size)
	}
	return size
}

// strataDeleteNote says how much space a delete of the instance frees.
func (s *Server) strataDeleteNote(inst strata.Instance, all []strata.Instance) string {
	name := inst.Model.Prepared
	var users []string
	for _, o := range all {
		if o.ID != inst.ID && name != "" && o.Model.Prepared == name {
			users = append(users, o.ID)
		}
	}
	if len(users) == 1 {
		return "Its prepared files stay, because " + users[0] + " uses them too."
	}
	if len(users) > 1 {
		return "Its prepared files stay, because " + joinAnd(users) + " use them too."
	}
	cfg := s.cfgCopy()
	size := strata.PreparedBytes(cfg.ModelsPath(), name)
	if size == 0 {
		return ""
	}
	return "This also deletes its prepared files, which frees " + evaluate.FormatBytes(size) + "."
}

// --- the dialog ---

// strataNewContext is the context of a new instance, in tokens.
const strataNewContext = 65536

// strataContexts are the contexts that the dialog offers.
var strataContexts = []int{32768, strataNewContext, 131072, 262144}

// strataFormView feeds the strata_form partial.
type strataFormView struct {
	managedForm
	Inst   strata.Instance
	Models strataModelField
	// MainCards are the choices of the Main card, the best one first.
	MainCards []strataMainCard
	// Contexts are the choices of the context, and the others are the texts
	// of their fields.
	Contexts      []strataContext
	Parallel, Env string
	// Output are the lines of a save that failed.
	Output []string
}

// Several reports whether the instance has more than one GPU.
func (v strataFormView) Several() bool { return len(v.Inst.GPUs) > 1 }

// strataMainCard is one choice of the Main card. On is set when the instance
// has this GPU, and Main when it is its Main card.
type strataMainCard struct {
	Index    int
	Name     string
	On, Main bool
}

// strataContext is one choice of the context, in tokens.
type strataContext struct {
	Tokens  int
	Checked bool
}

// Label is the context as "64K".
func (c strataContext) Label() string {
	switch {
	case c.Tokens == 0:
		return "Strata chooses"
	case c.Tokens%1024 != 0:
		return fmt.Sprintf("%d tokens", c.Tokens)
	}
	return contextKShort(int64(c.Tokens))
}

// KVFormats are the KV cache formats that the field suggests.
func (v strataFormView) KVFormats() []string { return []string{"int8", "k8v4", "q4_0", "fp16"} }

// More reports whether one of the settings below More is set.
func (v strataFormView) More() bool {
	return v.Inst.Model.KV != "" || v.Inst.SetupArgs != "" || len(v.Inst.Env) > 0
}

// UsualContext is the context that the dialog fills in for the chosen model.
// While the user has not chosen another one, it changes with the model.
func (v strataFormView) UsualContext() int {
	if c := v.Models.Chosen(); c != nil {
		return c.Context()
	}
	return strataNewContext
}

// MaxParallel is the most requests at once.
func (v strataFormView) MaxParallel() int { return strata.MaxParallel }

// strataModelField is the model field of the dialog (strata_model_field). A
// scan replaces it alone.
type strataModelField struct {
	// OriginalID is the stored instance that the dialog changes.
	OriginalID string
	// Ready are the models that Strata can start, and Missing those that
	// need more files. Own is the instance's model when it is in neither.
	Own            *strataModelChoice
	Ready, Missing []strataModelChoice
	// Unknown are the model files that Strata cannot start.
	Unknown []strata.UnknownModel
	// NoImage is set when no image is here to look at the files, Looking
	// during the first scan, and Error is why the last one failed.
	NoImage, Looking bool
	Error            string
}

// strataModelChoice is a model in the list.
type strataModelChoice struct {
	strata.Build
	// Key names the model in the form, and Name is a name for clients that
	// is free.
	Key, Name string
	Checked   bool
	// Title is the build's own, with the file when two have the same.
	Title string
	// Prepared says what the files take that Strata makes from the model.
	Prepared string
	// Absent is set when the instance's files are not what the last scan
	// found.
	Absent bool
	// Needs are the files that are not there.
	Needs []strataMissing
}

// strataKey names a model in the form: the build and its first file.
func strataKey(family, build string, files []strata.File) string {
	if len(files) == 0 {
		return ""
	}
	return family + "/" + build + ":" + files[0].Path
}

// File is the model's first file.
func (c strataModelChoice) File() string { return c.Files[0].Path }

// Size is what the files take.
func (c strataModelChoice) Size() (size int64) {
	for _, f := range c.Files {
		size += f.Size
	}
	return size
}

// ReadsImages reports whether the file is there that reads images.
func (c strataModelChoice) ReadsImages() bool {
	return slices.ContainsFunc(c.Files, func(f strata.File) bool { return f.Role == strata.RoleImage })
}

// needsFiles reports whether Strata cannot start a build without more files.
func needsFiles(b strata.Build) bool {
	return slices.ContainsFunc(b.Missing, func(f strata.MissingFile) bool { return !f.Optional })
}

// strataContextFor is the context for a model: the one that a tested build
// was tested with, or the usual one.
func strataContextFor(b strata.Build) int {
	c, _ := strata.CuratedFor(b.Family, b.Build, b.Files)
	return cmp.Or(c.Context, strataNewContext)
}

// Context is what the dialog fills in when the user chooses the model.
func (c strataModelChoice) Context() int { return strataContextFor(c.Build) }

// All are the models in the order of the list.
func (v strataModelField) All() []strataModelChoice {
	out := slices.Concat(v.Ready, v.Missing)
	if v.Own != nil {
		out = slices.Insert(out, 0, *v.Own)
	}
	return out
}

// Chosen is the chosen model, nil when there is none.
func (v strataModelField) Chosen() *strataModelChoice {
	for _, c := range v.All() {
		if c.Checked {
			return &c
		}
	}
	return nil
}

// UnknownText says how many files are not in the list.
func (v strataModelField) UnknownText() string {
	switch len(v.Unknown) {
	case 0:
		return ""
	case 1:
		return "Strata cannot use 1 other model on this machine."
	}
	return fmt.Sprintf("Strata cannot use %d other models on this machine.", len(v.Unknown))
}

// strataModels is the model field with the model of key chosen. own is the
// model of the instance in the dialog, which stays in the list when the scan
// has not found it.
func (s *Server) strataModels(key, originalID string, own strata.Model) strataModelField {
	lib, err := s.strataLibrary.json()
	v := strataModelField{OriginalID: originalID, Unknown: slices.Clone(lib.Unknown),
		NoImage: errors.Is(err, errNoStrataImage), Looking: lib.Scanning && len(lib.Builds) == 0}
	if err != nil && !v.NoImage && !lib.Scanning {
		v.Error = err.Error()
	}
	titles := map[string]int{}
	for _, b := range lib.Builds {
		titles[b.Title]++
	}
	found := false
	for _, b := range lib.Builds {
		if !b.CanStart && !needsFiles(b) {
			v.Unknown = append(v.Unknown, strata.UnknownModel{Path: b.Files[0].Path, Reason: "Strata cannot start " + b.Title + ", and does not say why."})
			continue
		}
		c := s.strataChoice(b, originalID)
		c.Checked = c.Key == key
		found = found || c.Checked
		if titles[b.Title] > 1 {
			c.Title += " (" + path.Dir(c.File()) + ")"
		}
		if b.CanStart {
			v.Ready = append(v.Ready, c)
		} else {
			v.Missing = append(v.Missing, c)
		}
	}
	if !found && key != "" && key == strataKey(own.Family, own.Build, own.Files) {
		c := s.strataChoice(strata.Build{Family: own.Family, Build: own.Build, Custom: own.Custom,
			Title: strings.TrimSpace(own.Family + " " + own.Build), CanStart: true, Files: own.Files}, originalID)
		c.Checked, c.Absent = true, err == nil && !lib.Scanning
		v.Own = &c
	}
	return v
}

func (s *Server) strataChoice(b strata.Build, originalID string) strataModelChoice {
	c := strataModelChoice{Build: b, Title: b.Title, Key: strataKey(b.Family, b.Build, b.Files),
		Name: s.strataFreeName(b, originalID), Prepared: s.strataPreparedText(b, originalID), Needs: s.strataNeeds(b)}
	return c
}

// strataNeeds is strataMissingRows with the state of the downloads.
func (s *Server) strataNeeds(b strata.Build) []strataMissing {
	needs := strataMissingRows(b)
	for _, need := range needs {
		if need.Get != nil {
			// The scan has looked for the files at other places already.
			*need.Get = s.strataDownloadView(need.Get.Target, nil)
		}
	}
	return needs
}

// strataFreeName is a name for clients that nothing else has: Strata's name
// for the model, with more words when that one is taken.
func (s *Server) strataFreeName(b strata.Build, originalID string) string {
	short := strings.ToLower(b.Family)
	long := short + "-" + strings.ToLower(b.Build)
	for _, name := range []string{short, long, long + "-strata"} {
		if endpoints.ValidModelName(name) && s.modelNameOwner(name, s.strataEngine.key(originalID)) == "" {
			return name
		}
	}
	return ""
}

// strataPreparedText says what the prepared files of a build take on the
// disk, or which instance has them already.
func (s *Server) strataPreparedText(b strata.Build, originalID string) string {
	cfg := s.cfgCopy()
	key, err := strata.PreparedKey(cfg.ModelsPath(), strata.Model{Family: b.Family, Build: b.Build, Files: b.Files})
	if err == nil {
		for _, inst := range s.strata.Instances() {
			switch {
			case !strata.PreparedFor(inst.Model.Prepared, key):
			case inst.ID == originalID:
				return "This instance has the prepared files of this model."
			default:
				return "The instance " + inst.ID + " has the prepared files of this model already. This one uses them too."
			}
		}
	}
	size := b.NeedBytes()
	if size == 0 {
		return "Strata writes prepared files, once for this model."
	}
	return "Strata writes about " + evaluate.FormatBytes(size) + " of prepared files, once for this model."
}

func (s *Server) strataFormData(inst strata.Instance, originalID string) strataFormView {
	if len(inst.GPUs) == 0 {
		inst.GPUs = s.strataFreeGPU()
	}
	inst.Image = cmp.Or(inst.Image, s.strataEngine.kind.DefaultImage(inst))
	m := inst.Model
	v := strataFormView{managedForm: s.strataEngine.form(inst, originalID), Inst: inst,
		Models:   s.strataModels(strataKey(m.Family, m.Build, m.Files), originalID, m),
		Parallel: strconv.Itoa(inst.Parallel()), Env: strings.Join(inst.Env, "\n")}
	v.Inst.APIKey = ""
	v.MainCards = s.strataMainCards(v.GPUs, inst.GPUs)
	for _, n := range strataContexts {
		v.Contexts = append(v.Contexts, strataContext{Tokens: n, Checked: n == m.Context})
	}
	if !slices.Contains(strataContexts, m.Context) {
		v.Contexts = append(v.Contexts, strataContext{Tokens: m.Context, Checked: true})
	}
	return v
}

// strataFreeGPU is the GPU of a new instance: the first one that nothing
// holds, or else the first one that can run Strata.
func (s *Server) strataFreeGPU() []int {
	choices := s.strataEngine.gpuChoices(nil, "")
	if len(choices) == 0 {
		return nil
	}
	i := max(0, slices.IndexFunc(choices, func(c managedGPUChoice) bool { return c.Holds == "" }))
	return []int{choices[i].Index}
}

// strataMainCards are the GPUs of the dialog in the order in which it proposes
// them as the Main card. A GPU that this host does not have comes last. gpus
// are those of the instance.
func (s *Server) strataMainCards(choices []managedGPUChoice, gpus []int) (out []strataMainCard) {
	best, rank := strata.ByMain(s.gpuReadings()), map[int]int{}
	for i, g := range best {
		rank[g.Index] = i - len(best) // below 0, which is that of a missing GPU
	}
	for _, c := range choices {
		out = append(out, strataMainCard{Index: c.Index, Name: c.Name, On: c.Checked,
			Main: len(gpus) > 1 && gpus[len(gpus)-1] == c.Index})
	}
	slices.SortStableFunc(out, func(a, b strataMainCard) int { return cmp.Compare(rank[a.Index], rank[b.Index]) })
	return out
}

// handleStrataForm is the Add dialog, or with ?id= the Edit dialog. ?file= is
// the model file that is chosen in it.
func (s *Server) handleStrataForm(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	inst := strata.Instance{Model: strata.Model{Context: strataNewContext}}
	id := r.URL.Query().Get("id")
	if id != "" {
		var err error
		if inst, err = s.strata.Instance(id); err != nil {
			writeInstanceError(w, r, err)
			return
		}
	}
	if lib, err := s.strataLibrary.json(); lib.neverSeen(err) {
		// The image can be here now. Without one, this scan ends at once.
		select {
		case <-s.scanStrataLibrary():
		case <-time.After(strataSizeWait):
		}
	}
	if file := r.URL.Query().Get("file"); file != "" {
		if b, ok := s.strataBuildAt(file); ok {
			inst.Model = strata.Model{Name: s.strataFreeName(b, id), Family: b.Family, Build: b.Build, Custom: b.Custom, Files: b.Files,
				Vision: strata.VisionGPU, Context: strataContextFor(b)}
			if !inst.Model.ReadsImages() {
				inst.Model.Vision = strata.VisionOff
			}
		}
	}
	respondHTML(w)
	s.renderPartial(w, "strata_form", s.strataFormData(inst, id))
}

// handleStrataFormImage is the image field of the dialog for other GPUs,
// which can need another build of the image.
func (s *Server) handleStrataFormImage(w http.ResponseWriter, r *http.Request) {
	if !s.strataEngine.apiReady(w, r) {
		return
	}
	f := newFormReader(r)
	inst := strata.Instance{GPUs: f.gpus(), Image: f.image()}
	if has := strata.ImageFlavor(inst.Image); inst.Image == "" || has != "" && has != s.strataFlavor(inst) {
		inst.Image = s.strataEngine.kind.DefaultImage(strata.Instance{GPUs: inst.GPUs})
	}
	respondHTML(w)
	s.renderPartial(w, "strata_image_field", s.strataEngine.form(inst, ""))
}

// renderStrataModels answers with the model field, for a dialog that has the
// fields model and original_id.
func (s *Server) renderStrataModels(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("original_id")
	var own strata.Model
	if inst, err := s.strata.Instance(id); err == nil {
		own = inst.Model
	}
	respondHTML(w)
	s.renderPartial(w, "strata_model_field", s.strataModels(r.FormValue("model"), id, own))
}

// strataFromForm reads an instance from the dialog. old is the stored one,
// or the zero value for a new one. The instance has what could be read also
// when there is an error.
func (s *Server) strataFromForm(r *http.Request, old strata.Instance) (strata.Instance, error) {
	f := newFormReader(r)
	m, ok := s.strataChosen(f.text("model"), old.Model)
	if !ok {
		f.keep(errors.New("choose a model"))
	}
	m.Name, m.KV, m.NoDraft = f.text("model_name"), f.text("kv"), !f.on("draft")
	m.Context, m.Parallel = f.number("context", "context"), f.number("parallel", "requests at the same time")
	m.Vision = cmp.Or(f.text("vision"), strata.VisionOff)
	if !m.ReadsImages() {
		m.Vision = strata.VisionOff
	}
	inst := strata.Instance{
		ID: f.text("id"), GPUs: s.strataFormGPUs(f), Image: f.image(), Port: f.number("port", "port"),
		AutoStart: f.on("auto_start"), IdleStopMin: f.idleStop(), SetupArgs: f.text("setup_args"), Model: m,
	}
	for _, line := range strings.Split(f.text("env"), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			inst.Env = append(inst.Env, line)
		}
	}
	return inst, f.err
}

// strataFormGPUs are the GPUs of the dialog, the Main card last. Without a
// Main card, it is the one that the dialog proposes.
func (s *Server) strataFormGPUs(f *formReader) []int {
	gpus := f.gpus()
	if len(gpus) < 2 {
		return gpus
	}
	main := f.number("main_gpu", "Main card")
	if f.text("main_gpu") == "" || !slices.Contains(gpus, main) {
		for _, gpu := range strata.ByMain(s.gpuReadings()) {
			if main = gpu.Index; slices.Contains(gpus, main) {
				break
			}
		}
	}
	return strata.OrderGPUs(gpus, main)
}

// strataChosen is the model that the dialog names with key, without its
// settings: from the last scan, or from the instance's own model.
func (s *Server) strataChosen(key string, own strata.Model) (m strata.Model, ok bool) {
	if key == "" {
		return m, false
	}
	if key == strataKey(own.Family, own.Build, own.Files) {
		m, ok = strata.Model{Family: own.Family, Build: own.Build, Custom: own.Custom, Files: own.Files}, true
	}
	lib, _ := s.strataLibrary.json()
	for _, b := range lib.Builds {
		if strataKey(b.Family, b.Build, b.Files) != key {
			continue
		}
		// An instance gets a file that came after it, such as a draft model.
		more := slices.ContainsFunc(b.Files, func(f strata.File) bool {
			return !slices.ContainsFunc(m.Files, func(o strata.File) bool { return o.Path == f.Path })
		})
		if more {
			m = strata.Model{Family: b.Family, Build: b.Build, Custom: b.Custom, Files: b.Files}
		}
		return m, true
	}
	return m, ok
}

// saveStrataFromForm checks the dialog, then saves in the background and
// answers with the progress. A refusal shows the dialog again with it, and
// with all that was typed. old is the stored instance, or the zero value
// for a new one.
func (s *Server) saveStrataFromForm(w http.ResponseWriter, r *http.Request, old strata.Instance) {
	inst, err := s.strataFromForm(r, old)
	if err == nil {
		// The save does this again. Here it refuses at once, without a
		// view of the progress first.
		_, err = s.strataEngine.complete(inst, old)
	}
	if err != nil {
		v := s.strataFormData(inst, old.ID)
		v.refused(r, err)
		v.Parallel = r.FormValue("parallel")
		respondHTML(w)
		s.renderPartial(w, "strata_form", v)
		return
	}
	s.strataEngine.followSave(w, &managedSave[strata.Instance]{Phase: managedSaveApply, Asked: inst, OriginalID: old.ID}, old)
}
