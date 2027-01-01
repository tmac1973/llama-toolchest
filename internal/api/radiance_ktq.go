package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// The download of radiance-ktq (#1076), the plugin set for models in the
// KTQ and EXL3 formats. Nothing is downloaded until the user asks for a
// build.

// sourceKTQ is the downloader's name for radiance-ktq's releases.
const sourceKTQ = "radiance-ktq"

// ktqNoGPU is the refusal on a machine without a GPU of the builds.
const ktqNoGPU = "radiance-ktq has no build for this machine's GPUs."

// registerKTQSource teaches the downloader where radiance-ktq's files are.
func (s *Server) registerKTQSource() {
	s.downloader.RegisterProvider(sourceKTQ, huggingface.Provider{
		// Not used: every download names its release. A source must have it.
		URL:         func(_, file string) string { return s.ktq.FileURL("latest", file) },
		RevisionURL: func(_, tag, file string) string { return s.ktq.FileURL(tag, file) },
	})
}

// radPluginsDir is where the plugin sets are.
func (s *Server) radPluginsDir() string {
	cfg := s.cfgCopy()
	return filepath.Join(cfg.ModelsPath(), models.RadPluginsDirName)
}

// ktqArchiveDir is where the archives are downloaded. Its name starts with
// a dot, so it is not in the list of sets.
func (s *Server) ktqArchiveDir() string { return filepath.Join(s.radPluginsDir(), ".download") }

// ktqArchive is a build's archive for the download helpers.
func ktqArchive(tag, file string, size int64) wantedFile {
	return wantedFile{Repo: radiance.KTQRepo, Revision: tag, RepoFile: modelsource.RepoFile{Path: file, Size: size}}
}

// ktqBuildList lists the published builds, newest first. It waits at most
// wait for the site when its list is old. Without an error there is at
// least one.
func (s *Server) ktqBuildList(ctx context.Context, wait time.Duration) ([]radiance.KTQBuild, error) {
	list, err := s.ktqBuilds.get(ctx, wait, s.ktq.Builds)
	if err == nil && len(list) == 0 {
		err = errors.New("it has no builds")
	}
	if err != nil {
		return nil, ktqUnread(err)
	}
	return list, nil
}

// ktqUnread is an error of radiance-ktq's site for the user.
func ktqUnread(err error) error {
	return fmt.Errorf("The list of radiance-ktq's builds could not be read: %w", err)
}

// ktqManifest reads the manifest of a build. The one that was read last
// does unless fresh is set: a publisher can replace a release's files.
func (s *Server) ktqManifest(ctx context.Context, tag string, fresh bool) (radiance.KTQManifest, error) {
	if m, ok := s.ktqManifests.Get(tag); ok && !fresh {
		return m, nil
	}
	m, err := s.ktq.Manifest(ctx, tag)
	if err == nil {
		s.ktqManifests.Set(tag, m)
	}
	return m, err
}

// radianceArchs are the architectures of the GPUs that instances can use.
func (s *Server) radianceArchs() []string {
	var out []string
	for _, g := range radianceGPUChoices(s.gpuReadings()) {
		out = append(out, g.Arch)
	}
	return out
}

var radianceVersionText = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// radianceImageVersion is the Radiance release in an image: its label when
// the image is on the disk, else the tag of an image of Docker Hub; ""
// when it is not known.
func (s *Server) radianceImageVersion(ctx context.Context, image string) string {
	if s.engine != nil {
		if info, err := s.engine.InspectImage(ctx, image); err == nil {
			if v := info.Config.Labels["org.opencontainers.image.version"]; radianceVersionText.MatchString(v) {
				return v
			}
		}
	}
	if repo, tag := radianceSplitImage(image); repo == radianceRepo && radianceVersionText.MatchString(tag) {
		return tag
	}
	return ""
}

// --- the download ---

// startKTQDownload downloads a build and makes it a plugin set. It does
// nothing when the set is on the disk or on its way. A refusal for the
// disk space is a noSpaceError, and one for the GPUs a radianceConflict.
func (s *Server) startKTQDownload(ctx context.Context, tag string) error {
	b, ok := radiance.ParseKTQTag(tag)
	if !ok {
		return radiance.ErrKTQUnknown
	}
	there := func() bool {
		switch s.ktqDownloadView(b).State {
		case downloadDone, downloadRunning, downloadUnpacking:
			return true
		}
		return false
	}
	if there() {
		return nil
	}
	m, err := s.ktqManifest(ctx, tag, true)
	if err != nil {
		return err
	}
	if !m.Supports(s.radianceArchs()) {
		return conflictf(ktqNoGPU)
	}

	s.ktqStartMu.Lock()
	defer s.ktqStartMu.Unlock()
	if there() {
		return nil
	}
	root, f := s.ktqArchiveDir(), ktqArchive(tag, m.File, m.SizeBytes)
	// The plugins take about three times the archive.
	if err := s.checkDownloadSpace(missingBytes(root, []wantedFile{f}) + 3*m.SizeBytes); err != nil {
		return noSpaceError{err}
	}
	s.ktqErrs.Delete(tag)
	s.downloader.ExpectSize(f.dest(root), m.SizeBytes)
	s.downloader.ExpectSHA256(f.dest(root), m.SHA256)
	id, err := s.downloader.StartToAt(sourceKTQ, f.Repo, tag, f.Path, root, m.SizeBytes,
		func(archive string, _ int64) { s.unpackKTQ(b, archive) },
		encodeDownloadOwner(downloadOwner{Kind: ownerRadiancePlugins, Tag: tag}))
	if err != nil && id == "" {
		return err
	}
	slog.Info("radiance-ktq download started", "build", tag, "bytes", m.SizeBytes)
	return nil
}

// unpackKTQ makes a downloaded build a plugin set. The downloader says
// that the download runs until this ends.
func (s *Server) unpackKTQ(b radiance.KTQBuild, archive string) {
	unpack := radiance.UnpackPlugins
	if s.ktqUnpackFn != nil {
		unpack = s.ktqUnpackFn
	}
	if err := unpack(archive, s.radPluginsDir(), b.SetName()); err != nil {
		slog.Warn("radiance-ktq could not be unpacked", "build", b.Tag, "error", err)
		s.ktqErrs.Set(b.Tag, "The plugins could not be unpacked: "+err.Error())
		return
	}
	slog.Info("radiance plugin set added", "set", b.SetName())
}

// ktqDLView is the state of a build: on the disk, on its way, or offered.
type ktqDLView struct {
	radiance.KTQBuild
	// State is one of the download states (model_download.go).
	State   string
	Percent int
	Error   string
	OnDisk  int64
}

// Label names the build in the dialog.
func (v ktqDLView) Label() string {
	return "radiance-ktq " + v.Build + " for Radiance " + v.RadianceVersion
}

// Download is the state for the model_download partial.
func (v ktqDLView) Download() modelDownload {
	vals, _ := hxVals("tag", v.Tag) // fails only for a key without a value
	return modelDownload{Engine: "radiance", State: v.State, Percent: v.Percent, Error: v.Error,
		SizeBytes: v.SizeBytes, OnDisk: v.OnDisk, ShowSize: true,
		PostURL: "/api/radiance/plugins/download", StatusURL: "/api/radiance/plugins/status?tag=" + url.QueryEscape(v.Tag), Vals: vals,
		Tip:     "Plugins for models in the KTQ (also HEPH) and EXL3 formats, from git.stilldeadco.de/ktquant/radiance-ktq.",
		DoneTip: "The plugin set is in the rad-plugins folder of the models folder.",
	}
}

// ktqDownloadView works out the state of a build from its download and the
// disk.
func (s *Server) ktqDownloadView(b radiance.KTQBuild) ktqDLView {
	v := ktqDLView{KTQBuild: b, State: downloadMissing}
	// A build that was started has its manifest, also while the list
	// cannot be read.
	if m, ok := s.ktqManifests.Get(b.Tag); ok {
		v.File, v.SizeBytes = m.File, m.SizeBytes
	} else if v.File == "" {
		list, _ := s.ktqBuildList(context.Background(), 0)
		if i := slices.IndexFunc(list, func(k radiance.KTQBuild) bool { return k.Tag == b.Tag }); i >= 0 {
			v.KTQBuild = list[i]
		}
	}
	var st huggingface.DownloadStatus
	if v.File != "" {
		// Running goes first: it stays true until the plugins are unpacked,
		// so a download that has ended here is on the disk, or failed.
		id := huggingface.StartToID(radiance.KTQRepo, v.File)
		running := s.downloader.Running(id)
		st, _ = s.downloader.Status(id)
		switch {
		case st.Status == "downloading":
			v.State, v.Percent = downloadRunning, percentOnDisk(st.BytesDownloaded, v.SizeBytes)
			return v
		case running && st.Status == "complete":
			v.State, v.Percent = downloadUnpacking, 100
			return v
		}
	}
	cfg := s.cfgCopy()
	unpackErr, _ := s.ktqErrs.Get(b.Tag)
	switch {
	case radiance.HasPluginSet(cfg.ModelsPath(), b.SetName()):
		v.State, v.Percent = downloadDone, 100
	case unpackErr != "":
		v.State, v.Error = downloadFailed, unpackErr
	case st.Status == "failed":
		v.State, v.Error = downloadFailed, st.Error
	case v.File != "":
		if n := partBytes(s.ktqArchiveDir(), ktqArchive(b.Tag, v.File, v.SizeBytes)); n > 0 {
			v.State, v.OnDisk, v.Percent = downloadUnfinished, n, percentOnDisk(n, v.SizeBytes)
		}
	}
	return v
}

// --- what the dialog offers ---

// ktqOffer is what radiance-ktq has for an image (the partial
// radiance_ktq_offer).
type ktqOffer struct {
	// Version is the image's Radiance release, "" when it is not known.
	Version string
	// Builds are those for this release, newest first.
	Builds []ktqDLView
	// Note says why there are none. Hidden is set when the dialog does not
	// show it, because this machine has no use for radiance-ktq.
	Note   string
	Hidden bool
}

// Newest is the newest build, nil when it is on the disk already.
func (o ktqOffer) Newest() *ktqDLView {
	if len(o.Builds) == 0 || o.Builds[0].State == downloadDone {
		return nil
	}
	return &o.Builds[0]
}

// Others are the older builds that are not on the disk.
func (o ktqOffer) Others() []ktqDLView {
	if len(o.Builds) == 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(o.Builds[1:]), func(v ktqDLView) bool { return v.State == downloadDone })
}

// OthersOpen opens the list of the older builds while one of them is on
// its way, or needs the user.
func (o ktqOffer) OthersOpen() bool {
	return slices.ContainsFunc(o.Others(), func(v ktqDLView) bool { return v.State != downloadMissing })
}

// ktqOfferFor works out what radiance-ktq has for an image. An error is
// that of the site.
func (s *Server) ktqOfferFor(ctx context.Context, image string) (ktqOffer, error) {
	o := ktqOffer{Version: s.radianceImageVersion(ctx, image)}
	builds, err := s.ktqBuildList(ctx, radianceTagsWait)
	var fits []radiance.KTQBuild
	for _, b := range builds {
		if b.RadianceVersion == o.Version {
			fits = append(fits, b)
		}
	}
	var m radiance.KTQManifest
	if err == nil {
		// The GPUs are those of the newest build that could be used. A build
		// whose manifest has a layout of its own does not hide the others.
		for _, b := range append(slices.Clone(fits), builds...) {
			if m, err = s.ktqManifest(ctx, b.Tag, false); !errors.Is(err, radiance.ErrKTQManifest) {
				break
			}
		}
		if err != nil {
			err = ktqUnread(err)
		}
	}
	if err != nil {
		o.Note = err.Error()
		// radiance-ktq is for RDNA4, so its site does not matter to others.
		o.Hidden = !slices.ContainsFunc(s.radianceArchs(), func(a string) bool { return slices.Contains(radianceRDNA4, a) })
		return o, err
	}
	switch {
	case !m.Supports(s.radianceArchs()):
		o.Note, o.Hidden = ktqNoGPU, true
		return o, nil
	case o.Version == "":
		o.Note = "llama-toolchest does not know the Radiance version of this image. Pull it first, or unpack a plugin set by hand."
	case len(fits) == 0:
		o.Note = fmt.Sprintf("radiance-ktq has no build for Radiance %s. The newest one is for %s.", o.Version, builds[0].RadianceVersion)
	}
	for _, b := range fits {
		o.Builds = append(o.Builds, s.ktqDownloadView(b))
	}
	return o, nil
}

// --- the routes ---

// ktqBuildJSON is a build's state in the API.
type ktqBuildJSON struct {
	Tag             string     `json:"tag"`
	Set             string     `json:"set"`
	RadianceVersion string     `json:"radiance_version"`
	Build           string     `json:"build"`
	SizeBytes       int64      `json:"size_bytes,omitempty"`
	Published       *time.Time `json:"published,omitempty"`
	State           string     `json:"state"`
	Percent         int        `json:"percent"`
	Error           string     `json:"error,omitempty"`
}

// JSON is the build's state in the API.
func (v ktqDLView) JSON() ktqBuildJSON {
	out := ktqBuildJSON{Tag: v.Tag, Set: v.SetName(), RadianceVersion: v.RadianceVersion, Build: v.Build,
		SizeBytes: v.SizeBytes, State: v.State, Percent: v.Percent, Error: v.Error}
	if !v.Published.IsZero() {
		out.Published = &v.Published
	}
	return out
}

// handleKTQBuilds lists radiance-ktq's builds for an image (?image=); for
// htmx, the offer in the instance dialog, with the dialog's image fields.
func (s *Server) handleKTQBuilds(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	image := strings.TrimSpace(r.FormValue("image"))
	if isHTMX(r) && image == "" {
		image = radianceFormImage(r)
	}
	if image == "" {
		if isHTMX(r) { // the dialog's Other image, not typed yet
			respondHTML(w)
			return
		}
		answerError(w, r, http.StatusBadRequest, errors.New("name an image"))
		return
	}
	offer, err := s.ktqOfferFor(r.Context(), image)
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "radiance_ktq_offer", offer)
		return
	}
	if err != nil {
		answerError(w, r, http.StatusBadGateway, err)
		return
	}
	out := struct {
		RadianceVersion string         `json:"radiance_version"`
		Builds          []ktqBuildJSON `json:"builds"`
		Note            string         `json:"note,omitempty"`
	}{offer.Version, []ktqBuildJSON{}, offer.Note}
	for _, b := range offer.Builds {
		out.Builds = append(out.Builds, b.JSON())
	}
	respondJSON(w, out)
}

// handleKTQDownload starts the download of a build: {"tag": "..."}.
func (s *Server) handleKTQDownload(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	var req struct {
		Tag string `json:"tag"`
	}
	if isHTMX(r) {
		if !parseForm(w, r) {
			return
		}
		req.Tag = r.FormValue("tag")
	} else if !decodeJSONBody(w, r, &req) {
		return
	}
	b, ok := ktqTagFrom(w, r, req.Tag)
	if !ok {
		return
	}
	if err := s.startKTQDownload(r.Context(), b.Tag); err != nil {
		code := http.StatusBadGateway
		switch {
		case errors.Is(err, radiance.ErrKTQUnknown):
			code = http.StatusNotFound
		case errors.As(err, new(*radianceConflict)):
			code = http.StatusConflict
		case errors.As(err, new(noSpaceError)):
			code = http.StatusInsufficientStorage
		}
		answerError(w, r, code, err)
		return
	}
	w.Header().Set("HX-Trigger", "dlPanelRefresh")
	s.writeKTQState(w, r, http.StatusAccepted, b)
}

// handleKTQStatus is the state of a build (?tag=).
func (s *Server) handleKTQStatus(w http.ResponseWriter, r *http.Request) {
	if !s.radianceAPIReady(w, r) {
		return
	}
	if b, ok := ktqTagFrom(w, r, r.URL.Query().Get("tag")); ok {
		s.writeKTQState(w, r, http.StatusOK, b)
	}
}

// ktqTagFrom reads the tag of a request, and refuses what is not one.
func ktqTagFrom(w http.ResponseWriter, r *http.Request, tag string) (radiance.KTQBuild, bool) {
	b, ok := radiance.ParseKTQTag(tag)
	if !ok {
		answerError(w, r, http.StatusBadRequest, fmt.Errorf("%q is not the tag of a radiance-ktq build, such as ktq-2.14.0-r0.7.19", tag))
	}
	return b, ok
}

// writeKTQState answers with the state of a build. In the API, code is the
// status while the set is not there.
func (s *Server) writeKTQState(w http.ResponseWriter, r *http.Request, code int, b radiance.KTQBuild) {
	v := s.ktqDownloadView(b)
	if v.State == downloadDone {
		code = http.StatusOK
	}
	if !isHTMX(r) {
		respondJSONStatus(w, code, v.JSON())
		return
	}
	if v.State == downloadDone {
		// The dialog offers the set and picks it (server.html).
		ev, _ := json.Marshal(map[string]any{"radiancePluginsReady": map[string]string{
			"name": b.SetName(), "label": radiance.PluginSetLabel(b.SetName()),
		}})
		w.Header().Set("HX-Trigger", string(ev))
	}
	respondHTML(w)
	s.renderPartial(w, "model_download", v.Download())
}
