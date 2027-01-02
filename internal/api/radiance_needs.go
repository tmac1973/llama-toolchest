package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// What a model on Hugging Face needs, said before the download (#1076).
// Radiance loads a .rad file only with a plugin for it. What that plugin
// must do is in the file's header, so a few kilobytes of it are enough.

const (
	// radianceNeedWait bounds the read of one header, and the look at the
	// plugins of an image.
	radianceNeedWait = 15 * time.Second
	// radianceNeedReads is how many headers are read at the same time.
	radianceNeedReads = 4
)

var radianceNeedTurns = make(chan struct{}, radianceNeedReads)

// Whether the stock Radiance image on this machine loads a file.
const (
	servedYes     = "yes"
	servedNo      = "no"
	servedUnknown = "unknown"
)

// radianceNeedView is what a file needs: its JSON answer, and the data of
// the radiance_need partial.
type radianceNeedView struct {
	Arch   string `json:"arch"`
	Quant  string `json:"quant"`
	Served string `json:"served"`
	// Plugins is the plugin set that loads the file, "" when none is known.
	Plugins string `json:"plugins"`
	// FormatVersion is the format version of a file that Radiance 2 does not
	// read because of it. Nothing else is known of such a file.
	FormatVersion int `json:"format_version,omitempty"`
	// Problem says why the parts of a file do not make a model, as in a
	// partsError. Nothing else is known of such a file.
	Problem string `json:"problem,omitempty"`
}

// Label is the note beside the file, "" when there is nothing to say.
func (v radianceNeedView) Label() string {
	switch {
	case v.Problem != "":
		return "the parts are not complete"
	case v.FormatVersion != 0:
		return fmt.Sprintf("format %d: Radiance 2 does not load it", v.FormatVersion)
	case v.Plugins != "":
		return "needs " + v.Plugins
	case v.Served == servedNo:
		return "needs a plugin for " + radiance.RadNeed{Arch: v.Arch, Quant: v.Quant}.String()
	}
	return ""
}

// Tip explains Label.
func (v radianceNeedView) Tip() string {
	switch {
	case v.Problem != "":
		return v.Problem
	case v.FormatVersion != 0:
		advice := "Look for a newer file of this model."
		if v.FormatVersion > 2 {
			advice = "This file may need a newer Radiance."
		}
		return fmt.Sprintf("The header of this file has format version %d. Radiance 2 reads only version 2. %s", v.FormatVersion, advice)
	case v.Plugins != "":
		return "Radiance loads this file only with the " + v.Plugins + " plugin set. Choose or download the set under Advanced, Plugins, in the dialog of an instance."
	}
	return "The Radiance image on this machine has no plugin for this model. Its model card may say where to get one."
}

// radianceHeader is what the header of a .rad file says: what the file
// needs, or as err the format version that Radiance 2 does not read, or that
// the file's parts are not complete.
type radianceHeader struct {
	need radiance.RadNeed
	err  error
}

// radianceRemoteNeed reads what a file of a Hugging Face repo needs. An
// answer is kept by the file's SHA-256, and so are a RadVersionError and a
// partsError, since the file says it. Other errors are not kept.
func (s *Server) radianceRemoteNeed(ctx context.Context, repo string, f modelsource.RepoFile) (radiance.RadNeed, error) {
	key := radianceContentKey(f)
	if h, ok := s.radianceNeeds.Get(key); ok {
		return h.need, h.err
	}
	select {
	case radianceNeedTurns <- struct{}{}:
		defer func() { <-radianceNeedTurns }()
	case <-ctx.Done():
		return radiance.RadNeed{}, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, radianceNeedWait)
	defer cancel()
	r := s.radianceRemoteFile(ctx, repo, f)
	var n radiance.RadNeed
	err := partsComplete(r, f)
	if err == nil {
		n, err = radiance.ReadRadNeed(r)
	}
	if (err == nil || errors.As(err, new(*radiance.RadVersionError)) || errors.As(err, new(partsError))) && key != "" {
		s.radianceNeeds.Set(key, radianceHeader{n, err})
	}
	return n, err
}

// radianceRemoteFile reads a file of a Hugging Face repo, over all parts of
// one that the repo has in parts: its strings can be in the last one.
func (s *Server) radianceRemoteFile(ctx context.Context, repo string, f modelsource.RepoFile) io.ReadSeeker {
	if len(f.Parts) > 0 {
		readers := make([]io.ReadSeeker, len(f.Parts))
		for i, p := range f.Parts {
			readers[i] = s.radianceRemoteFile(ctx, repo, p)
		}
		return modelsource.NewJoinedReader(readers, partSizes(f.Parts))
	}
	p := url.URL{Path: "/" + repo + "/resolve/main/" + f.Path}
	return modelsource.NewRemoteFile(ctx, http.DefaultClient, strings.TrimRight(s.hfSiteBase(), "/")+p.EscapedPath(),
		s.sourceToken(modelsource.SourceHuggingFace), f.Size)
}

// newestStockRadiance is the stock Radiance image on the disk with the
// highest version, "" when there is none. A tag such as latest has none.
func (s *Server) newestStockRadiance(ctx context.Context) string {
	if s.engine == nil {
		return ""
	}
	images, err := s.engine.ListImages(ctx, radianceRepo)
	if err != nil {
		slog.Debug("the Radiance images are not listed", "error", err)
		return ""
	}
	var newest string
	for _, img := range images {
		for _, tag := range img.Tags {
			if _, ok := parseSemver(tag); ok && (newest == "" || radiance.CompareVersions(tag, newest) > 0) {
				newest = tag
			}
		}
	}
	if newest == "" {
		return ""
	}
	return radianceRepo + ":" + newest
}

// radianceServed says whether the newest stock image on the disk loads a
// file that needs n (the served constants).
func (s *Server) radianceServed(ctx context.Context, n radiance.RadNeed) string {
	if !n.Listed() || s.radianceMgr == nil {
		return servedUnknown
	}
	image := s.newestStockRadiance(ctx)
	if image == "" {
		return servedUnknown
	}
	ctx, cancel := context.WithTimeout(ctx, radianceNeedWait)
	defer cancel()
	p, err := s.radiancePlacement(ctx)
	if err != nil {
		slog.Debug("the plugins of the Radiance image are not read", "image", image, "error", err)
		return servedUnknown
	}
	t, err := s.radianceMgr.PluginTable(ctx, radiance.Instance{Image: image}, p)
	switch {
	case err != nil:
		slog.Debug("the plugins of the Radiance image are not read", "image", image, "error", err)
		return servedUnknown
	case t.Serves(n):
		return servedYes
	}
	return servedNo
}

// handleRadianceModelNeeds says what a .rad file of a Hugging Face repo
// needs: ?repo=<Owner/name>&file=<file>. A header that cannot be read is no
// error: nothing is known then, and the page shows no note.
func (s *Server) handleRadianceModelNeeds(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	repo, file := r.URL.Query().Get("repo"), r.URL.Query().Get("file")
	if !validHubRepo(repo) {
		answerError(w, r, http.StatusBadRequest, fmt.Errorf("%q is not a Hugging Face repo. Type it as Owner/name.", repo))
		return
	}
	files, err := s.repoFiles(r.Context(), repo, "main")
	if err != nil {
		answerError(w, r, http.StatusBadGateway, err)
		return
	}
	files, problems := radiance.JoinParts(files)
	i := slices.IndexFunc(files, func(f modelsource.RepoFile) bool { return f.Path == file })
	if i < 0 {
		answerError(w, r, http.StatusNotFound, fmt.Errorf("%s has no file %q", repo, file))
		return
	}
	v := radianceNeedView{Served: servedUnknown}
	var version *radiance.RadVersionError
	var parts partsError
	if p := problems[file]; p != "" {
		v.Problem = p
	} else if n, err := s.radianceRemoteNeed(r.Context(), repo, files[i]); errors.As(err, &parts) {
		v.Problem = parts.Error()
	} else if errors.As(err, &version) {
		v.FormatVersion = int(version.Version)
	} else if err != nil {
		slog.Debug("the header of a Radiance model is not read", "repo", repo, "file", file, "error", err)
	} else {
		v.Arch, v.Quant, v.Plugins = n.Arch, n.Quant, n.PluginSet()
		// The note of a known set does not wait for the image.
		if v.Plugins == "" || !isHTMX(r) {
			v.Served = s.radianceServed(r.Context(), n)
		}
	}
	if !isHTMX(r) {
		respondJSON(w, v)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_need", v)
}
