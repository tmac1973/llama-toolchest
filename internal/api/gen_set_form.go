package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tmac1973/llama-toolchest/internal/fsutil"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

// maxSuggestedFiles caps the file list the custom set form suggests.
const maxSuggestedFiles = 5000

// genSetSlotField is one file field of the custom set form.
type genSetSlotField struct {
	Slot, Label string
	Required    bool
	// OneOf names the group the slot belongs to, e.g. "vae, tae", when at
	// least one of the group must be given.
	OneOf string
	Value string
	// Hint is the field's placeholder.
	Hint string
	// List is the datalist that suggests files for the field.
	List string
}

// genRecipeGroup is one <optgroup> of the custom set form's recipe
// select.
type genRecipeGroup struct {
	Label   string
	Options []genRecipeOption
}

// genRecipeOption is one recipe in the select. A disabled option is a
// recipe toolchest cannot run; its Text ends with the reason.
type genRecipeOption struct {
	ID, Text, Reason string
	Disabled         bool
}

// recipeOptionText is "<upstream name> (<id>)", or the ID alone when the
// recipe has no name.
func recipeOptionText(r *generation.Recipe) string {
	if r.Name == "" || r.Name == r.ID {
		return r.ID
	}
	return r.Name + " (" + r.ID + ")"
}

// genRecipeGroups groups the active recipes of a kind for the select:
// the catalog's recipes, the other usable ones, and the ones toolchest
// cannot run (disabled, with the reason). Empty groups are left out.
func genRecipeGroups(kind generation.BackendKind) []genRecipeGroup {
	if kind == generation.KindVUpscale {
		return []genRecipeGroup{{Label: "Scripts", Options: []genRecipeOption{
			{ID: "relayvsr", Text: "RelayVSR (×2 or ×4 files)"},
			{ID: "seedvr2", Text: "SeedVR2 (3B or 7B)"},
		}}}
	}
	book := generation.ActiveRecipes()
	usable := func(label string, ids []string) genRecipeGroup {
		g := genRecipeGroup{Label: label}
		for _, id := range ids {
			if r, ok := book.Get(id); ok {
				g.Options = append(g.Options, genRecipeOption{ID: id, Text: recipeOptionText(r)})
			}
		}
		return g
	}
	off := genRecipeGroup{Label: "Not available in llama-toolchest"}
	for _, r := range book.Unavailable(kind) {
		off.Options = append(off.Options, genRecipeOption{ID: r.ID, Text: recipeOptionText(r) + " — " + r.Unavailable,
			Reason: r.Unavailable, Disabled: true})
	}
	var out []genRecipeGroup
	for _, g := range []genRecipeGroup{usable("Used by the catalog", book.CatalogIDs(kind)), usable("Other recipes", book.OtherIDs(kind)), off} {
		if len(g.Options) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// genSetForm is what the gen_set_form and gen_set_form_fields partials
// render: the custom set form, with the values typed so far.
type genSetForm struct {
	Name    string
	Kind    generation.BackendKind
	Recipe  string
	Recipes []string
	// RecipeGroups are the recipe select's option groups.
	RecipeGroups []genRecipeGroup
	// RecipeDescription is the chosen recipe's upstream description.
	RecipeDescription string
	// FixedFPS is the only frame rate the chosen video recipe makes, or 0.
	FixedFPS int
	Slots    []genSetSlotField
	// LaunchArgs is the set's extra backend flags, as typed.
	LaunchArgs                     string
	Width, Height, Frames, FPS     string
	MaxFrames, MaxWidth, MaxHeight string
	Scale                          string
	// ScaleOptions are the scales a video upscaler set's script can make.
	ScaleOptions []int
	StemTasks    bool
	ModelsDir    string
	// Tab is the tab the form's dialog is on: "models", or "catalog"
	// (Download Models), where a save answers with a note, not the set
	// list.
	Tab string
	// CopiedFrom names the set or catalog entry the form was filled from;
	// empty for a new set.
	CopiedFrom string
	// CopyDownloads is true when a copy's file fields hold Hugging Face
	// links for files that are not on this machine.
	CopyDownloads bool
	// EditID is the custom set the form edits; empty when it adds one.
	EditID string
	// VideoSizes (JSON) and License are copied from the source and sent
	// back unchanged in hidden fields.
	VideoSizes, License string
	// RecipeSlots are the slots of the set a copy or edit was filled
	// from, comma-separated, sent back in a hidden field. They give the
	// file fields when the active recipe list cannot use the recipe.
	RecipeSlots string
	// UnknownRecipe is set when the form keeps a recipe the active list
	// cannot use (a copy or edit of such a set); RecipeWarning says why.
	UnknownRecipe bool
	RecipeWarning string
	// FromSet is set when the form was filled from a set or catalog
	// entry (a copy or edit); such a form is never prefilled.
	FromSet bool
	// The Prefill fields hold what the form last filled in from the
	// recipe's defaults, sent back in hidden fields. A field that still
	// holds its prefill value (or is empty) takes the next recipe's
	// value; one the user changed is kept.
	PrefillArgs, PrefillWidth, PrefillHeight, PrefillFrames, PrefillFPS string
}

// ArgsFromRecipe reports whether the launch-argument field holds what the
// form filled in from the recipe.
func (f genSetForm) ArgsFromRecipe() bool {
	return f.PrefillArgs != "" && f.LaunchArgs == f.PrefillArgs
}

// prefill fills the launch arguments and test sizes of a new set from
// its recipe's defaults: each field that is empty or still holds what was
// filled in before. A field the user changed is kept, and is not filled
// again on a later recipe change. A kind without recipes clears what was
// filled.
func (f *genSetForm) prefill() {
	var args, width, height, frames, fps string
	if r, ok := generation.ActiveRecipes().Get(f.Recipe); ok && f.Recipe != "" && !f.UnknownRecipe {
		args = generation.JoinArgs(r.LaunchDefaults())
		width, height, frames, fps = r.SizeDefaults()
	}
	fill := func(field, prev *string, val string) {
		if *field == "" || *field == *prev {
			*field, *prev = val, val
		} else {
			*prev = ""
		}
	}
	fill(&f.LaunchArgs, &f.PrefillArgs, args)
	fill(&f.Width, &f.PrefillWidth, width)
	fill(&f.Height, &f.PrefillHeight, height)
	fill(&f.Frames, &f.PrefillFrames, frames)
	fill(&f.FPS, &f.PrefillFPS, fps)
}

// genSetFormFromRequest reads the custom set form's values from a request,
// so the form can be drawn again for another backend or recipe with what
// the user typed kept. A missing or unknown kind is an image set; a recipe
// that does not fit the kind becomes the kind's first.
func (s *Server) genSetFormFromRequest(r *http.Request) genSetForm {
	return s.genSetFormFrom(r.FormValue)
}

// genSetFormFrom is genSetFormFromRequest for values from anywhere: get
// returns a form field's value.
func (s *Server) genSetFormFrom(get func(string) string) genSetForm {
	f := genSetForm{
		Name:       get("name"),
		Kind:       generation.BackendKind(get("kind")),
		Recipe:     get("recipe"),
		LaunchArgs: get("launch_args"),
		Width:      get("width"), Height: get("height"),
		Frames: get("frames"), FPS: get("fps"),
		MaxFrames: get("max_frames"), MaxWidth: get("max_width"), MaxHeight: get("max_height"),
		Scale:       get("scale"),
		StemTasks:   get("stem_tasks") == "1",
		ModelsDir:   s.cfg.ModelsPath(),
		Tab:         get("tab"),
		VideoSizes:  get("video_sizes"),
		License:     get("license"),
		EditID:      get("edit_id"),
		RecipeSlots: get("recipe_slots"),
		FromSet:     get("from_set") == "1",
		PrefillArgs: get("prefill_args"), PrefillWidth: get("prefill_width"), PrefillHeight: get("prefill_height"),
		PrefillFrames: get("prefill_frames"), PrefillFPS: get("prefill_fps"),
	}
	if f.Tab != "catalog" {
		f.Tab = "models"
	}
	switch f.Kind {
	case generation.KindSD:
		f.Recipes = generation.Recipes()
	case generation.KindVideo:
		f.Recipes = generation.VideoRecipeIDs()
	case generation.KindVUpscale:
		f.Recipes = generation.VUpscaleScripts
	case generation.KindAce, generation.KindUpscale:
	case generation.KindAudioCpp, generation.KindTrellis, generation.KindSkinTokens:
		// These sets come only from the catalog; the form makes an image
		// set instead.
		f.Kind, f.Recipes = generation.KindSD, generation.Recipes()
	default:
		f.Kind, f.Recipes = generation.KindSD, generation.Recipes()
	}
	var slots generation.RecipeSlotSet
	switch {
	case len(f.Recipes) == 0:
		f.Recipe = ""
	case slices.Contains(f.Recipes, f.Recipe):
	case f.Recipe != "" && f.RecipeSlots != "" && generation.RecipeWarning(f.Kind, f.Recipe) != "":
		// A copy or edit of a set whose recipe the active list cannot use
		// keeps the recipe and the set's own slots, with a warning. Saving
		// it is refused until a build knows the recipe.
		f.UnknownRecipe = true
		f.RecipeWarning = generation.RecipeWarning(f.Kind, f.Recipe)
		slots.Required = strings.Split(f.RecipeSlots, ",")
	default:
		f.Recipe = f.Recipes[0]
	}

	if len(f.Recipes) > 0 {
		f.RecipeGroups = genRecipeGroups(f.Kind)
	}
	if f.Kind == generation.KindVUpscale {
		f.ScaleOptions = generation.VUpscaleScales(f.Recipe)
		if n, err := strconv.Atoi(f.Scale); err != nil || !slices.Contains(f.ScaleOptions, n) {
			f.Scale = strconv.Itoa(f.ScaleOptions[0])
		}
	}
	if !f.FromSet && f.EditID == "" {
		f.prefill()
	}
	if !f.UnknownRecipe {
		slots = generation.KindSlots(f.Kind, f.Recipe)
		if r, ok := generation.ActiveRecipes().Get(f.Recipe); ok {
			f.RecipeDescription = r.Description
			f.FixedFPS = r.FixedFPS
		}
	}
	for _, slot := range slots.Slots() {
		field := genSetSlotField{Slot: slot, Label: generation.SlotLabel(f.Recipe, slot),
			Required: slices.Contains(slots.Required, slot), Value: strings.TrimSpace(get("slot_" + slot)),
			Hint: "A file in the models folder, or a Hugging Face file link", List: "gen-model-file-list"}
		if g := slots.Group(slot); g != nil {
			field.OneOf = strings.Join(g, ", ")
		}
		if slot == "tokenizer" {
			field.Hint, field.List = "/path/to/tokenizer.json", "gen-tokenizer-file-list"
		}
		f.Slots = append(f.Slots, field)
	}
	return f
}

// handleGenSetForm serves the custom set form (the dialog body). With
// copy=<set id> or copy_catalog=<entry id> it is filled in from that set
// or catalog entry; with edit=<set id> it edits that custom set.
func (s *Server) handleGenSetForm(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	f := s.genSetFormFromRequest(r)
	var code int
	var err error
	switch {
	case r.FormValue("edit") != "":
		f, code, err = s.genSetEditForm(r, store)
	case r.FormValue("copy") != "" || r.FormValue("copy_catalog") != "":
		f, code, err = s.genSetCopyForm(r, store)
	}
	if err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "gen_set_form", f)
}

// genSetCopyForm fills the custom set form from the set (copy) or catalog
// entry (copy_catalog) the request names, with a free name for the copy.
func (s *Server) genSetCopyForm(r *http.Request, store *generation.Store) (genSetForm, int, error) {
	copyID, catalogID := r.FormValue("copy"), r.FormValue("copy_catalog")
	if copyID != "" && catalogID != "" {
		return genSetForm{}, http.StatusBadRequest, errors.New("copy a set or a catalog entry, not both")
	}
	var set generation.ModelSet
	entry, fromCatalog := generation.CatalogEntry{}, false
	if copyID != "" {
		var err error
		if set, err = store.ModelSet(copyID); err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, generation.ErrNotFound) {
				code = http.StatusNotFound
			}
			return genSetForm{}, code, err
		}
		if set.CatalogID != "" {
			entry, fromCatalog = generation.LookupCatalog(set.CatalogID)
		}
	} else {
		var ok bool
		if entry, ok = generation.LookupCatalog(catalogID); !ok {
			return genSetForm{}, http.StatusNotFound, errors.New("unknown catalog set")
		}
		fromCatalog = true
		set = generation.ModelSet{Name: entry.Name, Kind: entry.Kind, Recipe: entry.Recipe, Components: entry.Components}
	}

	f, err := s.genSetFilledForm(set, entry, fromCatalog, false, s.freeSetName(store, set.Name+" custom"), r.FormValue("tab"))
	if err != nil {
		return genSetForm{}, http.StatusInternalServerError, err
	}
	f.CopiedFrom = set.Name
	return f, 0, nil
}

// genSetEditForm fills the custom set form with a custom set's own values,
// to edit it (edit=<set id>). Catalog sets cannot be edited.
func (s *Server) genSetEditForm(r *http.Request, store *generation.Store) (genSetForm, int, error) {
	set, code, err := editableSet(store, r.FormValue("edit"))
	if err != nil {
		return genSetForm{}, code, err
	}
	f, err := s.genSetFilledForm(set, generation.CatalogEntry{}, false, true, set.Name, "models")
	if err != nil {
		return genSetForm{}, http.StatusInternalServerError, err
	}
	f.EditID = set.ID
	return f, 0, nil
}

// editableSet returns the custom set with the ID, or an error and its HTTP
// status: not found, or a catalog set, which follows its catalog entry and
// is copied, not edited.
func editableSet(store *generation.Store, id string) (generation.ModelSet, int, error) {
	set, err := store.ModelSet(id)
	if errors.Is(err, generation.ErrNotFound) {
		return set, http.StatusNotFound, err
	}
	if err != nil {
		return set, http.StatusInternalServerError, err
	}
	if set.CatalogID != "" {
		return set, http.StatusBadRequest, errors.New("catalog sets cannot be edited. Copy the set to change it")
	}
	return set, 0, nil
}

// genSetFilledForm is the custom set form filled from set: from entry for
// a catalog set or entry (fromCatalog), as a catalog set runs with its
// entry's current values, otherwise from the set's own. Each file that is
// on this machine fills its slot with its path; a downloadable one that is
// not fills it with its Hugging Face link, so adding the copy downloads
// it. A LoRA slot takes local files only, so a missing LoRA leaves its
// slot empty, with the file's name as the hint. For an edit (edit), a
// downloaded file fills its slot with its link, on disk or not, so saving
// the edit keeps it a file toolchest downloads.
func (s *Server) genSetFilledForm(set generation.ModelSet, entry generation.CatalogEntry, fromCatalog, edit bool, name, tab string) (genSetForm, error) {
	// The source's values: the catalog entry's for a catalog set or entry,
	// otherwise the custom set's own.
	src := set
	src.LaunchArgs = set.RunArgs()
	src.Scale, src.VideoSizes = set.UpscaleScale(), set.VideoSizes
	stems := set.Kind == generation.KindAce && set.HasStemTasks()
	if fromCatalog {
		src.LaunchArgs = entry.LaunchArgs
		src.DefaultWidth, src.DefaultHeight, src.DefaultFrames, src.DefaultFPS = entry.DefaultWidth, entry.DefaultHeight, entry.DefaultFrames, entry.DefaultFPS
		src.MaxFrames, src.MaxWidth, src.MaxHeight = entry.MaxFrames, entry.MaxWidth, entry.MaxHeight
		src.Scale, src.VideoSizes, src.License = entry.Scale, entry.VideoSizes, entry.License
		stems = entry.StemTasks
	}

	vals := url.Values{
		"name":        {name},
		"kind":        {string(set.Kind)},
		"recipe":      {set.Recipe},
		"launch_args": {generation.JoinArgs(src.LaunchArgs)},
		"tab":         {tab},
		"license":     {src.License},
		"from_set":    {"1"},
	}
	for k, n := range map[string]int{"width": src.DefaultWidth, "height": src.DefaultHeight, "frames": src.DefaultFrames, "fps": src.DefaultFPS,
		"max_frames": src.MaxFrames, "max_width": src.MaxWidth, "max_height": src.MaxHeight, "scale": src.Scale} {
		if n > 0 {
			vals.Set(k, strconv.Itoa(n))
		}
	}
	if stems {
		vals.Set("stem_tasks", "1")
	}
	if set.Kind == generation.KindVideo && len(src.VideoSizes) > 0 {
		b, err := json.Marshal(src.VideoSizes)
		if err != nil {
			return genSetForm{}, err
		}
		vals.Set("video_sizes", string(b))
	}
	var slots []string
	for _, c := range set.Components {
		slots = append(slots, c.Slot)
	}
	vals.Set("recipe_slots", strings.Join(slots, ","))
	hints := map[string]string{}
	links := false
	for _, c := range set.Components {
		_, lora := generation.LoraSlots[c.Slot]
		if edit && c.Repo != "" {
			vals.Set("slot_"+c.Slot, generation.HFLink(c.Repo, c.Revision, c.File))
			continue
		}
		path := c.Path
		if path == "" && c.Repo != "" {
			switch p := huggingface.FilePath(generation.ModelsDir(s.cfg), c.Repo, c.File); {
			case fsutil.IsFile(p):
				path = p
			case lora:
				// LoRA slots take local files only: the field stays empty,
				// with the file's name as the hint.
				hints[c.Slot] = filepath.Base(c.File)
			default:
				// A catalog component has no revision, so its link names
				// main; a custom set's component keeps its pinned commit.
				vals.Set("slot_"+c.Slot, generation.HFLink(c.Repo, c.Revision, c.File))
				links = true
			}
		}
		if path != "" {
			vals.Set("slot_"+c.Slot, path)
		}
	}

	f := s.genSetFormFrom(vals.Get)
	for i, field := range f.Slots {
		if h := hints[field.Slot]; h != "" {
			f.Slots[i].Hint = h
		}
	}
	f.CopyDownloads = links
	return f, nil
}

// freeSetName is base, or base with " 2", " 3" and so on, whose ID no set
// has yet.
func (s *Server) freeSetName(store *generation.Store, base string) string {
	name := base
	for n := 2; ; n++ {
		if _, err := store.ModelSet(generation.Slug(name)); errors.Is(err, generation.ErrNotFound) {
			return name
		}
		name = fmt.Sprintf("%s %d", base, n)
	}
}

// handleGenSetFormFields serves the part of the custom set form that
// changes with the backend and recipe: the selects, the file fields and
// the kind's own fields.
func (s *Server) handleGenSetFormFields(w http.ResponseWriter, r *http.Request) {
	if s.genStore(w) == nil {
		return
	}
	respondHTML(w)
	s.renderPartial(w, "gen_set_form_fields", s.genSetFormFromRequest(r))
}

// handleGenModelFiles lists the files the custom set form suggests: the
// model files and tokenizer files under the models folder. htmx gets the
// two datalists; other clients get JSON.
func (s *Server) handleGenModelFiles(w http.ResponseWriter, r *http.Request) {
	if s.genStore(w) == nil {
		return
	}
	models, tokenizers, truncated := generation.ListModelFiles(s.cfg.ModelsPath(), maxSuggestedFiles)
	if !isHTMX(r) {
		respondJSON(w, map[string]any{"models": models, "tokenizers": tokenizers, "truncated": truncated})
		return
	}
	respondHTML(w)
	var b strings.Builder
	for _, list := range []struct {
		id    string
		paths []string
	}{{"gen-model-file-list", models}, {"gen-tokenizer-file-list", tokenizers}} {
		fmt.Fprintf(&b, `<datalist id="%s">`, list.id)
		for _, p := range list.paths {
			fmt.Fprintf(&b, `<option value="%s">`, html.EscapeString(p))
		}
		b.WriteString("</datalist>")
	}
	w.Write([]byte(b.String()))
}

// setFromForm builds a custom set from the custom set form, with every
// check an add makes: the slots fit the recipe, the files exist and are
// model files, the LoRAs share one folder, the flags are allowed, and the
// video ceiling and upscale factor make sense. The files come from the
// slot_<slot> fields, or, for scripts written before them, from the files
// field's "slot = /path" lines. On an error it also returns the HTTP
// status to send. existing is the set an edit changes, or nil for an add.
func (s *Server) setFromForm(r *http.Request, existing *generation.ModelSet) (generation.ModelSet, int, error) {
	bad := func(err error) (generation.ModelSet, int, error) {
		return generation.ModelSet{}, http.StatusBadRequest, err
	}
	name := strings.TrimSpace(r.FormValue("name"))
	kind := generation.BackendKind(r.FormValue("kind"))
	recipe := r.FormValue("recipe")
	if kind == generation.KindAce || kind == generation.KindUpscale {
		recipe = ""
	}
	set := generation.ModelSet{
		ID: generation.Slug(name), Name: name, Kind: kind, Recipe: recipe, Created: time.Now(), Complete: true,
	}
	// An edit keeps the set's identity: its ID is what API clients use, and
	// another backend or recipe would be another set.
	if existing != nil {
		name, kind, recipe = existing.Name, existing.Kind, existing.Recipe
		set.ID, set.Name, set.Kind, set.Recipe, set.Created = existing.ID, name, kind, recipe, existing.Created
	}
	if set.ID == "" {
		return bad(errors.New("the set needs a name"))
	}
	if kind == generation.KindAudioCpp {
		// The catalog entry names the audio.cpp model family, which a
		// custom set would not have.
		return bad(errors.New("audio.cpp sets come only from the catalog (Download Models); they cannot be made or changed in this form"))
	}
	if kind == generation.KindTrellis {
		// Its files are fixed: the ones trellis-server looks for, at the
		// revision they were tested with.
		return bad(errors.New("TRELLIS.2 sets come only from the catalog (Download Models); they cannot be made or changed in this form"))
	}
	if kind == generation.KindSkinTokens {
		// Its files are fixed: skintokens-cli checks that the three belong
		// together.
		return bad(errors.New("SkinTokens sets come only from the catalog (Download Models); they cannot be made or changed in this form"))
	}
	if kind == generation.KindAceMusic {
		// Its files are fixed: the part of the repo the image's service
		// loads, at the revision it was tested with.
		return bad(errors.New("ACE Music sets come only from the catalog (Download Models); they cannot be made or changed in this form"))
	}
	switch kind {
	case generation.KindSD:
		set.DefaultWidth, set.DefaultHeight = formInt(r, "width", 1024), formInt(r, "height", 1024)
	case generation.KindVideo:
		// The ceiling is optional: without it, Max fields stay zero and
		// only the measured size holds requests back.
		set.DefaultWidth, set.DefaultHeight = formInt(r, "width", 832), formInt(r, "height", 480)
		set.DefaultFrames, set.DefaultFPS = formInt(r, "frames", 33), formInt(r, "fps", 24)
		// A model with a fixed frame rate (Wan2.2 S2V: 16) makes only that.
		if rec, ok := generation.ActiveRecipes().Get(set.Recipe); ok && rec.FixedFPS > 0 {
			set.DefaultFPS = rec.FixedFPS
		}
		set.MaxFrames = formInt(r, "max_frames", 0)
		set.MaxWidth, set.MaxHeight = formInt(r, "max_width", 0), formInt(r, "max_height", 0)
		if err := checkVideoCeiling(set); err != nil {
			return bad(err)
		}
		sizes, err := formVideoSizes(r, set)
		if err != nil {
			return bad(err)
		}
		set.VideoSizes = sizes
	case generation.KindUpscale:
		set.Scale = formInt(r, "scale", 4)
		if set.Scale > 8 {
			return bad(errors.New("the upscale factor must be between 1 and 8"))
		}
	case generation.KindVUpscale:
		set.Scale = formInt(r, "scale", 0)
		if scales := generation.VUpscaleScales(recipe); !slices.Contains(scales, set.Scale) {
			return bad(fmt.Errorf("the scale of a %s set must be one of %v", recipe, scales))
		}
	}

	comps, err := formComponents(r)
	if err != nil {
		return bad(err)
	}
	if err := generation.ValidateComponents(kind, recipe, comps); err != nil {
		return bad(err)
	}
	if kind == generation.KindVUpscale && recipe == "relayvsr" {
		if err := checkRelayVSRScale(comps, set.Scale); err != nil {
			return bad(err)
		}
	}
	// Local files are checked now. Linked files are pinned and sized, and
	// one already at its download path is taken; the rest download after
	// the save and are checked when each one is done (genFileDone).
	var local []generation.Component
	for _, c := range comps {
		if c.Repo == "" {
			local = append(local, c)
		}
	}
	if err := generation.CheckFiles(local, s.cfg.ModelsPath(), s.inContainer()); err != nil {
		return bad(err)
	}
	var known []generation.Component
	if existing != nil {
		known = existing.Components
	}
	comps, err = s.resolveHFComponents(r.Context(), comps, known)
	if err != nil {
		return bad(err)
	}
	if err := s.checkDownloadSpace(downloadBytes(comps)); err != nil {
		return generation.ModelSet{}, http.StatusInsufficientStorage, err
	}
	for _, c := range comps {
		if c.Path == "" {
			set.Complete = false
			continue
		}
		if err := generation.CheckFileFormat(c.Slot, c.Path); err != nil {
			return bad(err)
		}
	}
	set.Components = comps
	if _, err := generation.LoraDir(set); err != nil {
		return bad(err)
	}
	args, err := generation.ValidateExtraArgs(r.FormValue("launch_args"))
	if err != nil {
		return bad(err)
	}
	if err := generation.CheckLoraArgs(set, args); err != nil {
		return bad(err)
	}
	set.LaunchArgs = args
	if kind == generation.KindSD || kind == generation.KindVideo {
		set.Capabilities = generation.RecipeCapabilities(recipe, set.Components)
	}
	if kind == generation.KindAce {
		stems := r.FormValue("stem_tasks") == "1"
		set.StemTasks = &stems
	}
	set.License = strings.TrimSpace(r.FormValue("license"))
	return set, 0, nil
}

// handleGenUpdateSet saves an edit of a custom set: its files, flags,
// sizes, limits, upscale factor and base DiT. The name, ID, backend and
// recipe stay. It is refused while an instance of the set runs or
// measures; afterwards the instances show their measurement as out of date
// when the files or flags changed, and keep their reservations.
func (s *Server) handleGenUpdateSet(w http.ResponseWriter, r *http.Request) {
	store := s.genStore(w)
	if store == nil {
		return
	}
	if !parseForm(w, r) {
		return
	}
	code, err := s.updateSet(r, store)
	if err != nil {
		http.Error(w, err.Error(), code)
		return
	}
	s.handleGenModels(w, r)
}

// updateSet does handleGenUpdateSet's checks and save under genSetMu. On
// an error it also returns the HTTP status to send.
//
// The form is read and its links resolved before the lock is taken, as
// that asks Hugging Face; the checks run again under the lock.
func (s *Server) updateSet(r *http.Request, store *generation.Store) (int, error) {
	id := chi.URLParam(r, "id")
	check := func() (generation.ModelSet, int, error) {
		existing, code, err := editableSet(store, id)
		if err != nil {
			return existing, code, err
		}
		for _, inst := range store.Instances() {
			if inst.ModelSetID == existing.ID && (s.genMgr.IsActive(inst.ID) || s.genMgr.IsMeasuring(inst.ID)) {
				return existing, http.StatusConflict, fmt.Errorf("stop %s first: a set cannot change while its instance runs", inst.Name)
			}
		}
		if s.setDownloading(existing.ID) {
			return existing, http.StatusConflict, fmt.Errorf("%s is still downloading. Wait for the download to finish, or delete the set", existing.Name)
		}
		return existing, 0, nil
	}
	existing, code, err := check()
	if err != nil {
		return code, err
	}
	set, code, err := s.setFromForm(r, &existing)
	if err != nil {
		return code, err
	}
	s.genSetMu.Lock()
	if _, code, err := check(); err != nil {
		s.genSetMu.Unlock()
		return code, err
	}
	err = store.UpdateModelSet(set)
	s.genSetMu.Unlock()
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if err := s.startSetDownloads(set); err != nil {
		return http.StatusInternalServerError, err
	}
	return 0, nil
}

// formVideoSizes reads the Measure sizes a copied video set keeps (the
// video_sizes field, JSON). The first is the test size, so it takes the
// form's test size, which the user may have changed; none may be larger
// than the set's ceiling. No field gives none: Measure then offers only
// the test size.
func formVideoSizes(r *http.Request, set generation.ModelSet) ([]generation.VideoSize, error) {
	raw := strings.TrimSpace(r.FormValue("video_sizes"))
	if raw == "" {
		return nil, nil
	}
	var sizes []generation.VideoSize
	if err := json.Unmarshal([]byte(raw), &sizes); err != nil {
		return nil, fmt.Errorf("video_sizes: %w", err)
	}
	if len(sizes) == 0 {
		return nil, nil
	}
	sizes[0].Frames, sizes[0].Width, sizes[0].Height = set.DefaultFrames, set.DefaultWidth, set.DefaultHeight
	for _, v := range sizes {
		check := set
		check.DefaultFrames, check.DefaultWidth, check.DefaultHeight = v.Frames, v.Width, v.Height
		if v.Frames <= 0 || v.Width <= 0 || v.Height <= 0 {
			return nil, fmt.Errorf("video size %q has no frames or size", v.Label)
		}
		if err := checkVideoCeiling(check); err != nil {
			return nil, fmt.Errorf("video size %s: %w", v.Label, err)
		}
	}
	return sizes, nil
}

// formComponents reads a set's files from the form: one slot_<slot> field
// per file, or the older files field with one "slot = /path" line per
// file. Not both. A value that is a Hugging Face file link becomes a
// component to download (Repo, File, Revision, no Path).
func formComponents(r *http.Request) ([]generation.Component, error) {
	var comps []generation.Component
	var linkErr error
	add := func(slot, value string) {
		// A Hugging Face file link is a file to download; Add set pins
		// and sizes it (resolveHFComponents).
		if repo, rev, file, ok := generation.ParseHFLink(value); ok {
			if _, lora := generation.LoraSlots[slot]; lora && linkErr == nil {
				linkErr = fmt.Errorf("%s: LoRA files must be local files", slot)
			}
			comps = append(comps, generation.Component{Slot: slot, Repo: repo, File: file, Revision: rev})
			return
		}
		c := generation.Component{Slot: slot, Path: value}
		if info, err := os.Stat(c.Path); err == nil {
			c.Bytes = info.Size()
		}
		comps = append(comps, c)
	}
	for key, values := range r.Form {
		slot, ok := strings.CutPrefix(key, "slot_")
		if !ok || len(values) == 0 || strings.TrimSpace(values[0]) == "" {
			continue
		}
		add(slot, strings.TrimSpace(values[0]))
	}
	files := strings.TrimSpace(r.FormValue("files"))
	if files != "" && len(comps) > 0 {
		return nil, errors.New("send the files as slot_<name> fields or as the files list, not both")
	}
	for _, line := range strings.Split(files, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		slot, path, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%q: write each file as slot = /path/to/file", line)
		}
		add(strings.TrimSpace(slot), strings.TrimSpace(path))
	}
	if linkErr != nil {
		return nil, linkErr
	}
	slices.SortFunc(comps, func(a, b generation.Component) int { return strings.Compare(a.Slot, b.Slot) })
	return comps, nil
}

// checkRelayVSRScale refuses a RelayVSR set whose DiT file name says it is
// for another scale than the one chosen: ×2 and ×4 files are different
// models. A name that does not say passes.
func checkRelayVSRScale(comps []generation.Component, scale int) error {
	for _, c := range comps {
		if c.Slot != "dit" {
			continue
		}
		name := c.Path
		if c.File != "" {
			name = c.File
		}
		if n := generation.RelayVSRFileScale(name); n != 0 && n != scale {
			return fmt.Errorf("the RelayVSR files are for ×%d; set the scale to %d", n, n)
		}
	}
	return nil
}
