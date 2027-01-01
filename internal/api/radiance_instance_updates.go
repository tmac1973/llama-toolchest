package api

import (
	"bytes"
	"cmp"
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

// The updates of a Radiance instance (#746, #1076, #1110): to a newer image,
// and for one with radiance-ktq, to the build that fits it. A build fits one
// Radiance release, so the two move together. An image other than the stock
// one has no releases that are known here: for it, an update is a new build
// under the same tag. Nothing changes until the user asks for it.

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
	// NewDigest is another build of the instance's image, under the same
	// tag; only for an image other than the stock one.
	NewDigest string
}

// radianceMove is what an update moves an instance to.
type radianceMove struct {
	// Digest is the build of Image, "" for the one under its tag.
	Image, Digest, Plugins string
	// From is the build that the instance runs by its tag now, for Roll
	// back; "" when it has an ImageDigest, or when that is not known.
	From string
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
	if !radianceStockImage(inst.Image) || len(builds) == 0 {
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
	version := s.radianceImageVersion(ctx, inst.ImageRef())
	if version == "" {
		return radianceUpdateOffer{}, conflictf("The Radiance version of %s is not known, so the plugin build that fits is not known.", inst.Image)
	}
	builds, err := s.ktqBuildList(ctx, wait)
	if err != nil {
		return radianceUpdateOffer{}, err
	}
	return radianceUpdates(inst, version, tags, builds), nil
}

// radianceNewBuild is the build that the registry has now under the tag of
// an instance's image, for an image other than the stock one. It waits at
// most wait for the registry. The error says why there is nothing to update
// to: a radianceConflict, or that of the registry.
func (s *Server) radianceNewBuild(ctx context.Context, inst radiance.Instance, wait time.Duration) (radianceMove, error) {
	none := func(format string, a ...any) (radianceMove, error) { return radianceMove{}, conflictf(format, a...) }
	local := func() (radianceMove, error) {
		return none("%s is a local build. There is no registry to ask for a newer one.", inst.Image)
	}
	name, tag := containerapi.SplitRef(containerapi.QualifyRef(inst.Image))
	switch {
	case containerapi.IsDigest(tag):
		return none("The image is fixed to one build by its digest.")
	case containerapi.IsLocalRef(inst.Image):
		return local()
	case s.engine == nil:
		return none(radianceEngineNeeded)
	}
	to := radianceMove{Image: inst.Image, Plugins: inst.Plugins}
	have := []string{inst.ImageDigest}
	if inst.ImageDigest == "" {
		info, err := s.engine.InspectImage(ctx, inst.Image)
		switch {
		case containerapi.IsNotFound(err):
			return none("The image %s is not on the disk yet. Starting the instance gets its newest build.", inst.Image)
		case err != nil:
			return radianceMove{}, fmt.Errorf("look for image %s: %w", inst.Image, err)
		case len(info.RepoDigests) == 0:
			return local()
		}
		have = have[:0]
		for _, ref := range info.RepoDigests {
			repo, digest := containerapi.SplitRef(containerapi.QualifyRef(ref))
			have = append(have, digest)
			if repo == name && to.From == "" && containerapi.IsDigest(digest) {
				to.From = digest
			}
		}
	}
	digest, err := s.radianceDigests.get(ctx, inst.Image, wait)
	if err != nil {
		return radianceMove{}, fmt.Errorf("the registry could not be asked for a new build of %s: %w", inst.Image, err)
	}
	if slices.Contains(have, digest) {
		return none("Radiance instance %s already runs the newest build of %s.", inst.ID, inst.Image)
	}
	to.Digest = digest
	return to, nil
}

// radianceBuildName is a build of an image in texts: "latest", its tag.
func radianceBuildName(image string) string {
	_, tag := radianceSplitImage(image)
	return tag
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
	if r.Updates.NewDigest != "" {
		out = append(out, button("update", "new build of "+radianceBuildName(r.Image), "The registry has a newer build under this tag.",
			"the new build of "+r.Image, "the image", "it", "the build it uses now"))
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
// build. One with another image than the stock one moves to the build that
// its tag has now. This is the same check and save as an edit that changes
// only these, so a running instance restarts and Roll back goes back. The
// dialog shows the progress; a failed check opens the form with the error.
// Without htmx it runs to the end and answers with the instance.
func (s *Server) handleRadianceUpdateImage(w http.ResponseWriter, r *http.Request) {
	old, ok := s.radianceToUpdate(w, r)
	if !ok {
		return
	}
	if !radianceStockImage(old.Image) {
		to, err := s.radianceNewBuild(r.Context(), old, radianceDigestWait)
		if err != nil {
			writeUpdateError(w, r, err)
			return
		}
		s.updateRadiance(w, r, old, to)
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
	to := radianceMove{Image: radianceImageWithTag(old.Image, offer.ImageTag), Plugins: old.Plugins}
	if offer.Set != nil {
		to.Plugins = offer.Set.SetName()
	}
	s.updateRadiance(w, r, old, to)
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
		s.updateRadiance(w, r, old, radianceMove{Image: old.Image, Digest: old.ImageDigest, Plugins: offer.NewBuild.SetName()})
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
func (s *Server) updateRadiance(w http.ResponseWriter, r *http.Request, old radiance.Instance, to radianceMove) {
	job := &radianceSaveJob{Update: &to}
	inst := radianceMoved(old, to)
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
func radianceMoved(inst radiance.Instance, to radianceMove) radiance.Instance {
	inst.PrevImage, inst.PrevImageDigest, inst.PrevPlugins = inst.Image, cmp.Or(inst.ImageDigest, to.From), inst.Plugins
	inst.Image, inst.ImageDigest, inst.Plugins = to.Image, to.Digest, to.Plugins
	return inst
}

// radianceEdited reports whether now differs from old in what an update
// has checked: the image, the plugins, the environment or the config.
func radianceEdited(old, now radiance.Instance, p radiance.Placement) bool {
	was, _ := p.Config(old)
	is, _ := p.Config(now)
	return old.ImageRef() != now.ImageRef() || old.Plugins != now.Plugins || !slices.Equal(old.Env, now.Env) || !bytes.Equal(was, is)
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
	return b, ok && job.Update != nil && !radiance.HasPluginSet(cfg.ModelsPath(), inst.Plugins)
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
