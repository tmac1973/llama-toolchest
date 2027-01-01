package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

// Downloads that were running when toolchest stopped start again when it
// starts (#987). The downloader keeps the list; this file makes each
// download's completion step again from its owner note.

// The kinds of download owner. A download with no owner is an ordinary
// model download, which goes to onDownloadComplete.
const (
	// ownerGenSet: a file of a generation model set (Set).
	ownerGenSet = "gen-set"
	// ownerForkSet: a file of a fork's model set (Fork, Set).
	ownerForkSet = "fork-set"
	// ownerProjector: a projector from another repo for a model (Model).
	ownerProjector = "projector"
	// ownerRadiance: a file of a Radiance model download (Target).
	ownerRadiance = "radiance"
	// ownerRadianceUpdate: a changed file of a Radiance model update
	// (Target).
	ownerRadianceUpdate = "radiance-update"
	// ownerRadiancePlugins: a build of radiance-ktq (Tag).
	ownerRadiancePlugins = "radiance-plugins"
	// ownerBasalt: a file of a Basalt model download (Basalt).
	ownerBasalt = "basalt"
	// ownerStrata: a file of a download for Strata (Strata).
	ownerStrata = "strata"
)

// downloadOwner is the note a download keeps of who gets its file.
type downloadOwner struct {
	Kind   string          `json:"kind"`
	Set    string          `json:"set,omitempty"`
	Fork   string          `json:"fork,omitempty"`
	Model  string          `json:"model,omitempty"`
	Target *radianceTarget `json:"target,omitempty"`
	Tag    string          `json:"tag,omitempty"`
	Basalt *basaltTarget   `json:"basalt,omitempty"`
	Strata *strataTarget   `json:"strata,omitempty"`
}

func encodeDownloadOwner(o downloadOwner) string {
	b, err := json.Marshal(o)
	if err != nil {
		// A struct of strings always encodes.
		panic(err)
	}
	return string(b)
}

// decodeDownloadOwner reads an owner note made by encodeDownloadOwner.
// A note that is not JSON, or has no kind, is an error.
func decodeDownloadOwner(raw string) (downloadOwner, error) {
	var o downloadOwner
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		return downloadOwner{}, err
	}
	if o.Kind == "" {
		return downloadOwner{}, errors.New("owner has no kind")
	}
	return o, nil
}

// radianceUpdated is the completion step of a Radiance update file.
func radianceUpdated(p string, n int64) {
	slog.Info("radiance model file updated", "path", p, "bytes", n)
}

// resumeDelay is how long after start the interrupted downloads start
// again, so the network is up after a reboot and the page can load
// first. Tests shorten it.
var resumeDelay = 5 * time.Second

// resumeInterruptedDownloads starts again the downloads that were running
// when toolchest stopped.
//
// A set's download (generation, fork, Radiance and its plugins, Basalt,
// Strata) starts again through the set's own start, once per set: it checks
// what is already in place, and the set's progress is tracked as for any
// start. A model download, a projector and a Radiance update file start
// again from what the downloader kept, with its size and SHA-256 checks.
//
// A download whose owner is gone, or whose feature is now off, is left:
// its .part files show under Incomplete downloads, as before #987. One
// that fails is also left there, with its error; nothing is tried again.
func (s *Server) resumeInterruptedDownloads(recs []huggingface.Interrupted) {
	if len(recs) == 0 {
		return
	}
	slog.Info("starting downloads that a restart stopped", "downloads", len(recs))

	var genSets []string
	type forkKey struct{ fork, set string }
	var forkSets []forkKey
	var radTargets []radianceTarget
	var ktqTags []string
	var basaltTargets []basaltTarget
	var strataTargets []strataTarget
	radUpdates := map[string]*radianceDownload{}

	for _, rec := range recs {
		var owners []string
		var dones []huggingface.FileDoneFunc
		direct := len(rec.Owners) == 0
		for _, raw := range rec.Owners {
			o, err := decodeDownloadOwner(raw)
			if err != nil {
				slog.Warn("interrupted download has an owner that cannot be read; not started again", "download", rec.ID, "error", err)
				continue
			}
			switch o.Kind {
			case ownerGenSet:
				if !slices.Contains(genSets, o.Set) {
					genSets = append(genSets, o.Set)
				}
			case ownerForkSet:
				k := forkKey{o.Fork, o.Set}
				if !slices.Contains(forkSets, k) {
					forkSets = append(forkSets, k)
				}
			case ownerRadiance:
				if o.Target != nil && !containsTarget(radTargets, *o.Target) {
					radTargets = append(radTargets, *o.Target)
				}
			case ownerRadiancePlugins:
				if !slices.Contains(ktqTags, o.Tag) {
					ktqTags = append(ktqTags, o.Tag)
				}
			case ownerBasalt:
				if o.Basalt != nil && !slices.Contains(basaltTargets, *o.Basalt) {
					basaltTargets = append(basaltTargets, *o.Basalt)
				}
			case ownerStrata:
				if o.Strata != nil && !slices.ContainsFunc(strataTargets, func(t strataTarget) bool { return t.Key() == o.Strata.Key() }) {
					strataTargets = append(strataTargets, *o.Strata)
				}
			case ownerProjector:
				model := o.Model
				owners = append(owners, raw)
				dones = append(dones, func(path string, _ int64) { s.pairDownloadedProjector(model, path) })
				direct = true
			case ownerRadianceUpdate:
				if o.Target == nil || !s.radianceOn() {
					continue
				}
				owners = append(owners, raw)
				dones = append(dones, radianceUpdated)
				direct = true
			default:
				slog.Warn("interrupted download has an unknown owner; not started again", "download", rec.ID, "kind", o.Kind)
			}
		}
		if !direct || (len(rec.Owners) > 0 && len(owners) == 0) {
			continue
		}
		rec.Owners = owners
		id, err := s.downloader.Resume(rec, dones)
		if err != nil && id == "" {
			slog.Warn("interrupted download could not start again", "download", rec.ID, "error", err)
			continue
		}
		slog.Info("download started again after a restart", "download", id, "model", rec.ModelID, "file", rec.Filename)
		for _, raw := range owners {
			if o, _ := decodeDownloadOwner(raw); o.Kind == ownerRadianceUpdate {
				key := o.Target.Key()
				dl := radUpdates[key]
				if dl == nil {
					dl = &radianceDownload{Target: *o.Target}
					radUpdates[key] = dl
				}
				f := modelsource.RepoFile{Path: rec.Filename, Size: rec.ExpectedBytes}
				if len(rec.Files) > 0 {
					f.SHA256 = rec.Files[0].SHA256
				}
				dl.Files = append(dl.Files, f)
				dl.IDs = append(dl.IDs, id)
			}
		}
	}
	for _, dl := range radUpdates {
		s.radianceDLs.set(*dl)
	}

	for _, id := range genSets {
		s.resumeGenSet(id)
	}
	for _, k := range forkSets {
		s.resumeForkSet(k.fork, k.set)
	}
	for _, t := range radTargets {
		if !s.radianceOn() {
			break
		}
		if err := s.startRadianceDownload(context.Background(), t); err != nil {
			slog.Warn("radiance model download could not start again", "repo", t.Repo, "file", t.File, "error", err)
		}
	}
	for _, tag := range ktqTags {
		if !s.radianceOn() {
			break
		}
		if err := s.startKTQDownload(context.Background(), tag); err != nil {
			slog.Warn("radiance-ktq download could not start again", "build", tag, "error", err)
		}
	}
	for _, t := range basaltTargets {
		if !s.basaltEnabled() {
			break
		}
		if err := s.startBasaltDownload(context.Background(), t); err != nil {
			slog.Warn("Basalt model download could not start again", "repo", t.Repo, "file", t.File, "error", err)
		}
	}
	for _, t := range strataTargets {
		if !s.strataEngine.enabled() {
			break
		}
		if err := s.startStrataDownload(context.Background(), t); err != nil {
			slog.Warn("Strata download could not start again", "target", t.Key(), "error", err)
		}
	}
}

// resumeGenSet starts a generation set's missing files again.
func (s *Server) resumeGenSet(setID string) {
	if !s.genEnabled() {
		return
	}
	set, err := s.gen.ModelSet(setID)
	if err != nil {
		slog.Warn("generation model set of an interrupted download is gone", "set", setID, "error", err)
		return
	}
	if !hasDownload(set) {
		return
	}
	if err := s.startSetDownloads(set); err != nil {
		slog.Warn("generation model set download could not start again", "set", setID, "error", err)
	}
}

// resumeForkSet starts a fork model set's missing files again.
func (s *Server) resumeForkSet(forkID, setID string) {
	if !s.forksEnabled() {
		return
	}
	f, spec, ok := findForkSet(forkID, setID)
	if !ok || !s.forkOn(f.ID) {
		return
	}
	if _, err := s.startForkSetDownload(s.forks, f, spec); err != nil {
		slog.Warn("fork model set download could not start again", "fork", forkID, "set", setID, "error", err)
	}
}

func containsTarget(list []radianceTarget, t radianceTarget) bool {
	for _, x := range list {
		if x.Key() == t.Key() {
			return true
		}
	}
	return false
}
