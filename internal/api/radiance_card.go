package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// A Radiance model downloaded from a search result comes with files but
// no serve settings (#894). The instance dialog reads them, in code,
// from what the publisher wrote: a YAML block or a radiance command line
// in the model card, else a Radiance config file in the repo. When none
// gives tp, it is estimated from the file size. The user applies them
// with a button, so nothing changes without being seen.

// radianceCardMaxFiles bounds how many config files of a repo are read.
const radianceCardMaxFiles = 3

// radianceWeightsShare is the share of a GPU the weights may take in the
// tp estimate; the rest is for the KV cache and Radiance's own buffers.
const radianceWeightsShare = 0.8

// radianceCardView is what the radiance_card_settings partial shows for
// a model row.
type radianceCardView struct {
	radiance.CardSettings
	// Found: the card or a repo file has serve settings.
	Found bool
	Repo  string
	// TPEstimated: tp comes from the file size, not from the publisher.
	TPEstimated bool
	// SizeTP is the tp by the file's size, 0 when that is not known. It can
	// be more than MaxTP.
	SizeTP int
	// MaxTP is the number of GPUs; TP above it cannot be used here.
	MaxTP int
	// Err is a failed read of the card.
	Err string
	// FilesMissing are the Files that are not on the disk yet: a model
	// downloaded before toolchest fetched them, or a file the publisher
	// added since.
	FilesMissing []string
	// PluginNote is the plugin set that the card mentions, when the file on
	// the disk does not say itself that it needs one.
	PluginNote string
	// ImageProblem says why a pull of Image will probably fail.
	ImageProblem string
}

// ContextK is the context for the row's field, in K tokens.
func (v radianceCardView) ContextK() string { return contextK(int64(v.MaxModelLen)) }

// ContextShort is the context for reading: "128K".
func (v radianceCardView) ContextShort() string { return contextKShort(int64(v.MaxModelLen)) }

// TooManyGPUs reports a tp this host cannot give.
func (v radianceCardView) TooManyGPUs() bool { return v.TP > v.MaxTP }

// Usable reports whether the Use button has anything to set.
func (v radianceCardView) Usable() bool { return !v.Empty() }

// radianceRepoOf returns the Hugging Face repo a model file was
// downloaded from: downloads put it in <Owner>--<repo>/. "" when the
// file is not in such a folder.
func radianceRepoOf(file string) string {
	first, _, ok := strings.Cut(file, "/")
	if !ok || !filepath.IsLocal(file) {
		return ""
	}
	repo := models.ModelIDFromSafe(first)
	if !validHubRepo(repo) {
		return ""
	}
	return repo
}

// radianceCardGet reads a Hugging Face URL through the docs cache (one
// day), with the token for gated repos.
func (s *Server) radianceCardGet(ctx context.Context, url string) ([]byte, error) {
	if s.radianceCardFake != nil {
		return s.radianceCardFake(ctx, url)
	}
	if s.presets == nil {
		return nil, errors.New("no model card reader")
	}
	return s.presets.CachedGet(ctx, url, true)
}

// radianceRepoText reads a text file of a Hugging Face repo.
func (s *Server) radianceRepoText(ctx context.Context, repo, name string) ([]byte, error) {
	return s.radianceCardGet(ctx, strings.TrimRight(s.hfSiteBase(), "/")+"/"+repo+"/raw/main/"+name)
}

// radianceCardSettings reads the serve settings for file from its repo:
// the model card first, then the repo's Radiance config files. found is
// false when neither has any.
//
// Path keys that name a file of the repo (a chat template, an expert
// profile) are set to that file's copy beside the model, and listed in
// Files: a download of the model fetches them too (radianceCompanions).
// Files also lists repo files named by keys that toolchest does not know.
func (s *Server) radianceCardSettings(ctx context.Context, repo, file string) (c radiance.CardSettings, found bool, err error) {
	c, found, err = s.radianceCardSource(ctx, repo, file)
	if !found {
		return c, found, err
	}
	if files, err := s.repoFiles(ctx, repo, "main"); err == nil {
		files, _ = radiance.JoinParts(files)
		paths := make([]string, 0, len(files))
		for _, f := range files {
			paths = append(paths, f.Path)
		}
		c.UseRepoFiles(file, paths, filepath.Join(s.radModelsDir(), models.SafeModelID(repo)))
	}
	return c, true, nil
}

// radianceCardSource reads the serve settings for file as the publisher
// wrote them, from the model card or a config file of the repo. The image
// and the plugin set come from the card in every case, also without settings.
func (s *Server) radianceCardSource(ctx context.Context, repo, file string) (c radiance.CardSettings, found bool, err error) {
	card, cardErr := s.radianceRepoText(ctx, repo, "README.md")
	defer func() { c.ReadCard(string(card)) }()
	if cardErr == nil {
		if c, ok := radiance.FromCard(string(card), file); ok {
			return c, true, nil
		}
	}
	files, err := s.repoFiles(ctx, repo, "main")
	if err != nil {
		return c, false, err
	}
	var names []string
	for _, f := range files {
		if radianceConfigFileName(f.Path) {
			names = append(names, f.Path)
		}
	}
	// Files named *.radiance.yaml first: they are serve configs by name.
	slices.SortStableFunc(names, func(a, b string) int {
		return boolRank(strings.Contains(b, "radiance")) - boolRank(strings.Contains(a, "radiance"))
	})
	var first *radiance.CardSettings
	for _, name := range names[:min(len(names), radianceCardMaxFiles)] {
		body, err := s.radianceRepoText(ctx, repo, name)
		if err != nil {
			slog.Debug("radiance config file not read", "repo", repo, "file", name, "error", err)
			continue
		}
		c, ok := radiance.FromConfigFile(name, string(body), file)
		if !ok {
			continue
		}
		if strings.Contains(c.Quote, path.Base(file)) {
			return c, true, nil
		}
		if first == nil {
			first = &c
		}
	}
	if first != nil {
		return *first, true, nil
	}
	if cardErr != nil {
		return c, false, cardErr
	}
	return c, false, nil
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// radianceConfigFileName reports whether a repo file may be a Radiance
// config: YAML, and not in the folders of recipes and tools.
func radianceConfigFileName(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	return (ext == ".yaml" || ext == ".yml") && radianceRepoFileWanted(p) && !strings.HasPrefix(path.Base(p), ".")
}

// radianceEstimateTP is the smallest tp whose share of the model's file
// fits in radianceWeightsShare of the smallest GPU. It may be more than
// the GPUs there are: then the model does not fit this machine. 0 when
// the size or the GPUs are not known.
func radianceEstimateTP(sizeBytes int64, vramMiB []int) int {
	if sizeBytes <= 0 || len(vramMiB) == 0 {
		return 0
	}
	smallest := slices.Min(vramMiB)
	if smallest <= 0 {
		return 0
	}
	room := float64(smallest) * 1024 * 1024 * radianceWeightsShare
	return max(1, int(math.Ceil(float64(sizeBytes)/room)))
}

// localRadianceCardSettings reads serve settings for a locally converted
// <models>/rad/local--<slug>/ model from its sibling README.md, falling back
// to generating one from the matching completed conversion job if needed.
func (s *Server) localRadianceCardSettings(file string) (radiance.CardSettings, bool) {
	first, _, ok := strings.Cut(file, "/")
	if !ok || !filepath.IsLocal(file) {
		return radiance.CardSettings{}, false
	}
	readmePath := filepath.Join(s.radModelsDir(), first, "README.md")
	if raw, err := os.ReadFile(readmePath); err == nil {
		if c, ok := radiance.FromCard(string(raw), file); ok {
			return localRadianceCard(c, string(raw)), true
		}
	}
	if s.radConvert != nil {
		for _, job := range s.radConvert.Jobs() {
			if job.OutputRelPath == file {
				md := radconvert.GenerateModelCard(job, "")
				_ = atomicfile.WriteMode(readmePath, []byte(md), 0o644)
				if c, ok := radiance.FromCard(md, file); ok {
					return localRadianceCard(c, md), true
				}
				break
			}
		}
	}
	return radiance.CardSettings{}, false
}

// localRadianceCard is the settings of a model that was converted here. The
// image that converted it is on this machine, also a local build.
func localRadianceCard(c radiance.CardSettings, card string) radiance.CardSettings {
	c.ReadCard(card)
	c.Source, c.ImageLocal = "local conversion", false
	return c
}

// radianceImageView is the image that a repo's model card names, for the
// radiance_repo_image partial and as JSON.
type radianceImageView struct {
	Repo  string `json:"-"`
	Image string `json:"image"`
	Local bool   `json:"local"`
	// ImageProblem says why a pull of Image will probably fail, "" when
	// nothing is known against it.
	ImageProblem string `json:"problem,omitempty"`
}

// cardImageWait is how long the page waits for the registry of an image
// that a model card names. An answer that comes later shows the next time.
const cardImageWait = 2 * time.Second

// cardImageProblem says why a pull of an image that a model card names will
// probably fail, "" when its registry gives it, when it is on the disk, or
// when that is not known.
func (s *Server) cardImageProblem(ctx context.Context, image string, local bool) string {
	if image == "" || local {
		return ""
	}
	if s.engine != nil {
		if ok, err := s.engine.ImageExists(ctx, image); err == nil && ok {
			return ""
		}
	}
	_, err := s.cardDigests.get(ctx, image, cardImageWait)
	var refused *containerapi.RegistryError
	switch {
	case !errors.As(err, &refused):
		return ""
	case refused.NoAccess():
		return "Its registry does not give it without a login: the image is private, or it does not exist any more. A download will probably fail."
	case refused.Status == http.StatusNotFound:
		return "Its registry does not have it any more, so a download will fail."
	}
	return ""
}

// handleRadianceModelImage says which image the model card of a Hugging Face
// repo runs its model with: ?repo=<Owner/name>. A card that cannot be read
// is no error: nothing is known then, and the page shows no line.
func (s *Server) handleRadianceModelImage(w http.ResponseWriter, r *http.Request) {
	if !s.radianceModelsReady(w) {
		return
	}
	v := radianceImageView{Repo: r.URL.Query().Get("repo")}
	if !validHubRepo(v.Repo) {
		answerError(w, r, http.StatusBadRequest, fmt.Errorf("%q is not a Hugging Face repo. Type it as Owner/name.", v.Repo))
		return
	}
	if card, err := s.radianceRepoText(r.Context(), v.Repo, "README.md"); err != nil {
		slog.Debug("the model card of a Radiance model is not read", "repo", v.Repo, "error", err)
	} else {
		v.Image, v.Local = radiance.CardImage(string(card))
		v.ImageProblem = s.cardImageProblem(r.Context(), v.Image, v.Local)
	}
	if !isHTMX(r) {
		respondJSON(w, v)
		return
	}
	respondHTML(w)
	s.renderPartial(w, "radiance_repo_image", v)
}

// handleRadianceModelCard renders a model row's serve settings line. It
// takes the row's fields: model_file, or model_file_other when that is
// "other".
func (s *Server) handleRadianceModelCard(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	file := strings.TrimSpace(r.Form.Get("model_file"))
	if file == "other" {
		file = strings.TrimSpace(r.Form.Get("model_file_other"))
	}
	respondHTML(w)
	gpus := radianceGPUChoices(s.gpuReadings())
	var v radianceCardView
	if strings.HasPrefix(file, "local--") {
		c, found := s.localRadianceCardSettings(file)
		v = radianceCardView{Repo: file, MaxTP: len(gpus), CardSettings: c, Found: found}
	} else {
		repo := radianceRepoOf(file)
		if repo == "" {
			return // not a download: nothing to read
		}
		v = radianceCardView{Repo: repo, MaxTP: len(gpus)}
		c, found, err := s.radianceCardSettings(r.Context(), repo, file)
		if err != nil && !found {
			v.Err = err.Error()
		}
		v.CardSettings, v.Found = c, found
		v.PluginNote = s.radiancePluginNote(c.Plugins, file)
		for _, f := range c.Files {
			if _, err := os.Stat(huggingface.FilePath(s.radModelsDir(), repo, f)); err != nil {
				v.FilesMissing = append(v.FilesMissing, f)
			}
		}
	}
	v.ImageProblem = s.cardImageProblem(r.Context(), v.Image, v.ImageLocal)
	v.SizeTP = s.radianceSizeTP(file, gpus)
	if v.TP == 0 && v.SizeTP > 0 {
		v.TP, v.TPEstimated = v.SizeTP, true
	}
	if !v.Found && v.TP == 0 && v.Err == "" && v.PluginNote == "" && v.Image == "" {
		return
	}
	if v.Name == "" {
		v.Name = radianceNameFromFile(file)
	}
	s.renderPartial(w, "radiance_card_settings", v)
}

// radianceSizeTP is radianceEstimateTP for a model file on the disk.
func (s *Server) radianceSizeTP(file string, gpus []monitor.GPUInfo) int {
	var vram []int
	for _, g := range gpus {
		vram = append(vram, g.VRAMTotalMiB)
	}
	cfg := s.cfgCopy()
	for _, f := range radiance.ListModelFiles(cfg.ModelsPath()) {
		if f.Path == file {
			return radianceEstimateTP(f.SizeBytes, vram)
		}
	}
	return 0
}

// radiancePluginNote is the plugin set that a model's card mentions when the
// user should read that: the model is on the disk, and its header does not
// name a format of the set. When it does, the check of the plugins says so
// when the instance is saved.
func (s *Server) radiancePluginNote(mentioned, file string) string {
	if mentioned == "" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(s.radModelsDir(), filepath.FromSlash(file))); err != nil {
		return ""
	}
	cfg := s.cfgCopy()
	if n, ok := radiance.ModelNeed(cfg.ModelsPath(), file); ok && n.PluginSet() == mentioned {
		return ""
	}
	return mentioned
}

// radianceNameFromFile is a model name from a file's name: lowercase,
// without .rad, with spaces and commas made dashes.
func radianceNameFromFile(file string) string {
	name := strings.ToLower(strings.TrimSuffix(path.Base(strings.TrimSuffix(file, "/")), ".rad"))
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == ',' {
			return '-'
		}
		return r
	}, name)
}

// SkippedLines are the keys not applied, one line each.
func (v radianceCardView) SkippedLines() []string {
	var out []string
	for _, k := range v.NotUsed() {
		if k.Value == "" {
			out = append(out, fmt.Sprintf("%s: %s", k.Key, k.Why))
			continue
		}
		out = append(out, fmt.Sprintf("%s: %s — %s", k.Key, k.Value, k.Why))
	}
	return out
}
