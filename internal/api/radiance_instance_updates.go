package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// The updates of a Radiance instance (#746, #1076): to a newer image, and
// for one with radiance-ktq, to the build that fits it. A build fits one
// Radiance release, so the two move together. Nothing changes until the
// user asks for it.

// radianceUpdateOffer is what an instance can be updated to.
type radianceUpdateOffer struct {
	// ImageTag is a newer Hub image, "" for none. Set is the radiance-ktq
	// build to take with it, nil for an instance that does not use one.
	ImageTag string
	Set      *radiance.KTQBuild
	// Waiting is the newest Radiance release when radiance-ktq has no build
	// for it, "" otherwise.
	Waiting string
	// NewBuild is a newer build for the release that the instance runs.
	NewBuild *radiance.KTQBuild
}

// radianceUpdates works out the updates of an instance. version is the
// Radiance release of its image, tags are those of Docker Hub, and builds
// those of radiance-ktq, newest first; only an instance with radiance-ktq
// needs version and builds. It is never offered an image alone.
func radianceUpdates(inst radiance.Instance, version string, tags []containerapi.Tag, builds []radiance.KTQBuild) (o radianceUpdateOffer) {
	set, ok := radiance.KTQSetBuild(inst.Plugins)
	if !ok {
		_, o.ImageTag = radianceImageInfo(inst.Image, tags)
		return o
	}
	if version == "" {
		return o
	}
	newest := func(release string) *radiance.KTQBuild {
		for _, b := range builds {
			if b.RadianceVersion == release {
				return &b
			}
		}
		return nil
	}
	if b := newest(version); b != nil && (set.RadianceVersion != version || radiance.CompareVersions(b.Build, set.Build) > 0) {
		o.NewBuild = b
	}
	if repo, _ := radianceSplitImage(inst.Image); repo != radianceRepo || len(builds) == 0 {
		return o
	}
	var newer []string
	for _, t := range tags {
		if radianceVersionText.MatchString(t.Name) && radiance.CompareVersions(t.Name, version) > 0 {
			newer = append(newer, t.Name)
		}
	}
	slices.SortFunc(newer, func(a, b string) int { return radiance.CompareVersions(b, a) })
	for i, tag := range newer {
		if b := newest(tag); b != nil {
			o.ImageTag, o.Set = tag, b
			break
		}
		if i == 0 {
			o.Waiting = tag
		}
	}
	return o
}

// WaitingText says why the newest release is not offered.
func (o radianceUpdateOffer) WaitingText() string {
	return fmt.Sprintf("Radiance %s is out. radiance-ktq has no build for it yet.", o.Waiting)
}

// radianceUpdatesOf is radianceUpdates with what it needs of the image and
// of radiance-ktq's site, which is asked only for an instance that uses
// radiance-ktq. It waits at most wait for the site. The error says why the
// build that fits is not known: a radianceConflict, or that of the site.
func (s *Server) radianceUpdatesOf(ctx context.Context, inst radiance.Instance, tags []containerapi.Tag, wait time.Duration) (radianceUpdateOffer, error) {
	if _, ok := radiance.KTQSetBuild(inst.Plugins); !ok {
		return radianceUpdates(inst, "", tags, nil), nil
	}
	version := s.radianceImageVersion(ctx, inst.Image)
	if version == "" {
		return radianceUpdateOffer{}, conflictf("The Radiance version of %s is not known, so the plugin build that fits is not known.", inst.Image)
	}
	builds, err := s.ktqBuildList(ctx, wait)
	if err != nil {
		return radianceUpdateOffer{}, err
	}
	return radianceUpdates(inst, version, tags, builds), nil
}

// --- the table ---

// radianceUpdateButton is one update in the table: what it is, and its
// button.
type radianceUpdateButton struct {
	URL           string
	Text, TextTip string
	Tip, Confirm  string
}

// UpdateButtons are the updates that the row offers.
func (r radianceRow) UpdateButtons() []radianceUpdateButton {
	button := func(action, text, textTip, to, get, them, back string) radianceUpdateButton {
		restart := ""
		if r.Active() {
			restart = " Then the instance restarts, and its models unload."
		}
		return radianceUpdateButton{
			URL: "/api/radiance/instances/" + r.ID + "/" + action, Text: text, TextTip: textTip,
			Tip: fmt.Sprintf("Get %s and move the instance to %s. Roll back goes back to what it uses now.", to, them),
			Confirm: fmt.Sprintf("Update %s to %s? llama-toolchest gets %s and checks the config with %s first.%s Roll back goes back to %s.",
				r.ID, to, get, them, restart, back),
		}
	}
	var out []radianceUpdateButton
	switch o := r.Updates; {
	case o.Set != nil:
		out = append(out, button("update", fmt.Sprintf("update available: %s with plugins %s", o.ImageTag, o.Set.Build),
			"Docker Hub has a newer Radiance image, and radiance-ktq has a build for it.",
			fmt.Sprintf("Radiance %s with radiance-ktq %s", o.ImageTag, o.Set.Build), "the image and the plugins", "them",
			r.ImageLabel+" with "+r.PluginsLabel()))
	case o.ImageTag != "":
		out = append(out, button("update", "update available: "+o.ImageTag, "Docker Hub has a newer Radiance image.",
			"Radiance "+o.ImageTag, "the image", "it", r.ImageLabel))
	}
	if b := r.Updates.NewBuild; b != nil {
		out = append(out, button("update-plugins", "plugin update: "+b.Build, "radiance-ktq has a newer build for the Radiance release of this instance.",
			"radiance-ktq "+b.Build, "the plugins", "them", r.PluginsLabel()))
	}
	return out
}

// --- the update ---

// handleRadianceUpdateImage moves an instance to the newest Hub image, and
// one with radiance-ktq to the newest image that has a build, with that
// build: the same check and save as an edit that changes only these, so a
// running instance restarts and Roll back goes back. The dialog shows the
// progress; a failed check opens the form with the error. Without htmx it
// runs to the end and answers with the instance.
func (s *Server) handleRadianceUpdateImage(w http.ResponseWriter, r *http.Request) {
	old, ok := s.radianceToUpdate(w, r)
	if !ok {
		return
	}
	tags, err := s.radianceTags(r.Context())
	if err != nil {
		answerError(w, r, http.StatusBadGateway, fmt.Errorf("the image tags on Docker Hub could not be read: %w", err))
		return
	}
	offer, err := s.radianceUpdatesOf(r.Context(), old, tags, radianceTagsWait)
	switch {
	case err != nil:
		writeUpdateError(w, r, err)
		return
	case offer.ImageTag == "" && offer.Waiting != "":
		writeInstanceError(w, r, conflictf("%s", offer.WaitingText()))
		return
	case offer.ImageTag == "":
		writeInstanceError(w, r, conflictf("Radiance instance %s already runs the newest image.", old.ID))
		return
	}
	plugins := old.Plugins
	if offer.Set != nil {
		plugins = offer.Set.SetName()
	}
	s.updateRadiance(w, r, old, radianceImageWithTag(old.Image, offer.ImageTag), plugins)
}

// handleRadianceUpdatePlugins moves an instance with radiance-ktq to the
// newest build for the Radiance release that it runs. The image stays.
func (s *Server) handleRadianceUpdatePlugins(w http.ResponseWriter, r *http.Request) {
	old, ok := s.radianceToUpdate(w, r)
	if !ok {
		return
	}
	if _, ok := radiance.KTQSetBuild(old.Plugins); !ok {
		writeInstanceError(w, r, conflictf("Radiance instance %s does not use radiance-ktq.", old.ID))
		return
	}
	offer, err := s.radianceUpdatesOf(r.Context(), old, nil, radianceTagsWait)
	switch {
	case err != nil:
		writeUpdateError(w, r, err)
	case offer.NewBuild == nil:
		writeInstanceError(w, r, conflictf("There is no newer build of radiance-ktq for the Radiance release of instance %s.", old.ID))
	default:
		s.updateRadiance(w, r, old, old.Image, offer.NewBuild.SetName())
	}
}

// radianceToUpdate is the instance of an update's address. It answers the
// request itself when there is none.
func (s *Server) radianceToUpdate(w http.ResponseWriter, r *http.Request) (radiance.Instance, bool) {
	if !s.radianceAPIReady(w, r) {
		return radiance.Instance{}, false
	}
	inst, err := s.radiance.Instance(chi.URLParam(r, "id"))
	if err != nil {
		writeInstanceError(w, r, err)
	}
	return inst, err == nil
}

// writeUpdateError answers with an error of radianceUpdatesOf.
func writeUpdateError(w http.ResponseWriter, r *http.Request, err error) {
	code := http.StatusBadGateway
	if errors.As(err, new(*radianceConflict)) {
		code = http.StatusConflict
	}
	answerError(w, r, code, err)
}

// updateRadiance moves an instance to an image and a plugin set.
func (s *Server) updateRadiance(w http.ResponseWriter, r *http.Request, old radiance.Instance, image, plugins string) {
	job := &radianceSaveJob{IsUpdate: true}
	inst := radianceMoved(old, image, plugins)
	check := inst
	if _, get := s.ktqToGet(job, inst); get {
		check.Plugins = "" // not on the disk yet
	}
	p, err := s.radiancePlacement(r.Context())
	if err == nil {
		err = s.checkRadianceInstance(check, old.ID)
	}
	switch {
	case err != nil:
		writeInstanceError(w, r, err)
	case isHTMX(r):
		s.startRadianceSave(w, r, job, inst, old, true, p)
	default:
		s.answerRadianceSave(w, r, job, inst, old, p)
	}
}

// radianceMoved is the instance on another image and plugin set, with
// those it has now as the ones to roll back to.
func radianceMoved(inst radiance.Instance, image, plugins string) radiance.Instance {
	inst.PrevImage, inst.PrevPlugins = inst.Image, inst.Plugins
	inst.Image, inst.Plugins = image, plugins
	return inst
}

// radianceEdited reports whether now differs from old in what an update
// has checked: the image, the plugins, the environment or the config.
func radianceEdited(old, now radiance.Instance, p radiance.Placement) bool {
	was, _ := p.Config(old)
	is, _ := p.Config(now)
	return old.Image != now.Image || old.Plugins != now.Plugins || !slices.Equal(old.Env, now.Env) || !bytes.Equal(was, is)
}

// --- the plugins of an update ---

const (
	// ktqWaitEvery is how often an update looks at its download, and
	// ktqWaitMax how long it waits for it.
	ktqWaitEvery = 500 * time.Millisecond
	ktqWaitMax   = 30 * time.Minute
)

// ktqToGet is the radiance-ktq build that an update has to download; false
// when it is on the disk, or when the save is not an update. Any other
// save refuses a set that is not there.
func (s *Server) ktqToGet(job *radianceSaveJob, inst radiance.Instance) (radiance.KTQBuild, bool) {
	b, ok := radiance.KTQSetBuild(inst.Plugins)
	cfg := s.cfgCopy()
	return b, ok && job.IsUpdate && !radiance.HasPluginSet(cfg.ModelsPath(), inst.Plugins)
}

// getKTQSet downloads a build and waits until it is a plugin set. report
// gets the progress. When ctx ends, the download goes on.
func (s *Server) getKTQSet(ctx context.Context, b radiance.KTQBuild, report func(line string)) error {
	err := s.startKTQDownload(ctx, b.Tag)
	tick := time.NewTicker(ktqWaitEvery)
	defer tick.Stop()
	for err == nil {
		switch v := s.ktqDownloadView(b); v.State {
		case downloadDone:
			return nil
		case downloadRunning:
			report(fmt.Sprintf("%d%% of %s", v.Percent, evaluate.FormatBytes(v.SizeBytes)))
		case downloadUnpacking:
			report("Unpacking…")
		case downloadFailed:
			err = errors.New(v.Error)
		default:
			err = errors.New("the download was stopped")
		}
		if err != nil {
			break
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			err = errors.New("the download takes too long. It goes on; update again when it is done")
		}
	}
	return fmt.Errorf("The plugin set %s was not added: %w", radiance.PluginSetLabel(b.SetName()), err)
}
