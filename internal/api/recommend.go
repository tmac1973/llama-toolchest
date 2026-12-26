package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/recommend"
)

// recommendHub gives the recommendation engine HuggingFace through the
// server's own client and header cache, so a header read for the feed is
// one the Download Models table does not repeat.
type recommendHub struct {
	s      *Server
	client *huggingface.Client
}

func (h recommendHub) ListGGUF(ctx context.Context, q huggingface.ListQuery) ([]huggingface.ListedModel, error) {
	return h.client.ListGGUF(ctx, q)
}

// Files lists a repo's files with the same per-layer embedding probe the
// file table runs. Some models keep tens of GiB in such a table, which
// llama.cpp always holds in system memory; planned without it, a model
// looks that much larger on the GPU. Qwen3.8-Flash-Next's 26.8 GiB table
// was planned as GPU memory, and 46 layers of experts were moved to
// system memory to make room for it.
func (h recommendHub) Files(ctx context.Context, repo string) ([]modelsource.File, error) {
	d, err := h.client.GetModel(ctx, repo)
	if err != nil {
		return nil, err
	}
	h.s.probeStreamedBytes(ctx, modelsource.SourceHuggingFace, d)
	return d.Files, nil
}

func (h recommendHub) Meta(ctx context.Context, repo string, f modelsource.File) (*models.GGUFMeta, error) {
	meta := h.s.repoMeta(ctx, modelsource.SourceHuggingFace, repo, f, true)
	if meta == nil {
		return nil, errors.New("no model description")
	}
	return meta, nil
}

// newRecommendEngine wires the engine to this server.
func (s *Server) newRecommendEngine(dir string) *recommend.Engine {
	return &recommend.Engine{
		Hub: func() recommend.Hub {
			if s.hfClient == nil {
				return nil
			}
			return recommendHub{s: s, client: s.hfClient}
		},
		Dir: dir,
	}
}

// recommendProfile is the machine the recommendations are worked out for:
// its GPUs less what programs outside toolchest hold on them. What
// toolchest's own engines hold or reserve (loaded router models,
// generation reservations, Radiance and fork instances) is left out: they
// can be stopped or evicted, and they should not keep a model from being
// downloaded for later. recommendEnginesNote says what they hold now.
func (s *Server) recommendProfile() recommend.Profile {
	hw := s.idleHardware()
	for i := range hw.GPUs {
		hw.GPUs[i].ReservedMiB, hw.GPUs[i].EvictableMiB = 0, 0
	}
	p := recommend.Profile{Hardware: hw}
	if b := s.resolveActiveBuild(); b != nil {
		p.BuildID = b.ID
	}
	p.Archs, p.ArchsKnown = s.supportedArchs()
	return p
}

// recommendClasses maps the feed's context choices to the planner's
// classes.
var recommendClasses = map[string]models.ContextClass{
	"8k": models.ContextShort, "32k": models.ContextMedium, "128k": models.ContextLong, "max": models.ContextMax,
}

func recommendQuery(r *http.Request) (recommend.Intent, string, models.ContextClass) {
	intent := recommend.Intent(r.URL.Query().Get("intent"))
	switch intent {
	case recommend.IntentQuality, recommend.IntentFastest, recommend.IntentContext, recommend.IntentNewest:
	default:
		intent = recommend.IntentQuality
	}
	ctxName := r.URL.Query().Get("ctx")
	class, ok := recommendClasses[ctxName]
	if !ok {
		ctxName, class = "32k", models.ContextMedium
	}
	return intent, ctxName, class
}

// recommendCard is one model in the JSON answer.
type recommendCard struct {
	Name      string          `json:"name"`
	BaseRepo  string          `json:"base_repo,omitempty"`
	Repo      string          `json:"repo"`
	Alts      []string        `json:"alts,omitempty"`
	Gated     bool            `json:"gated,omitempty"`
	Vision    bool            `json:"vision,omitempty"`
	Params    int64           `json:"params"`
	Arch      string          `json:"arch"`
	Released  time.Time       `json:"released"`
	Downloads int             `json:"downloads"`
	Pick      *recommend.Pick `json:"pick"`
}

type recommendAnswer struct {
	Intent      recommend.Intent       `json:"intent"`
	Context     string                 `json:"ctx"`
	BuiltAt     time.Time              `json:"built_at"`
	Stale       bool                   `json:"stale"`
	Unavailable string                 `json:"unavailable,omitempty"`
	Cards       []recommendCard        `json:"cards"`
	Hidden      int                    `json:"hidden"`
	Unverified  []recommend.Unverified `json:"unverified,omitempty"`
}

func (s *Server) recommendAnswer(pool *recommend.Pool, intent recommend.Intent, ctxName string, class models.ContextClass) recommendAnswer {
	a := recommendAnswer{Intent: intent, Context: ctxName, Cards: []recommendCard{}}
	if pool == nil {
		a.Unavailable = "The list is still being built. Try again in a moment."
		return a
	}
	a.BuiltAt, a.Stale, a.Unavailable = pool.Built, pool.Stale(time.Now()), pool.Unavailable
	a.Unverified = pool.Unverified
	if pool.Unavailable != "" {
		return a
	}
	a.Hidden = pool.Hidden(class)
	for _, g := range pool.Order(intent, class) {
		a.Cards = append(a.Cards, recommendCard{
			Name: g.Name, BaseRepo: g.BaseRepo, Repo: g.Repo().ID, Alts: g.Alts(), Gated: g.Gated, Vision: g.Vision,
			Params: g.Params, Arch: g.Arch, Released: g.Released, Downloads: g.Downloads, Pick: g.Picks[class],
		})
	}
	return a
}

// handleRecommend serves the recommendations: GET
// /api/hf/recommend?intent=quality|fastest|context|newest&ctx=8k|32k|128k|max.
// The first request builds the list; later ones read it. htmx requests
// get the feed, others JSON. Always 200: a failure is a sentence in the
// answer, so the page can show it.
func (s *Server) handleRecommend(w http.ResponseWriter, r *http.Request) {
	s.serveRecommend(w, r, false)
}

// handleRecommendRefresh rebuilds the list from HuggingFace.
func (s *Server) handleRecommendRefresh(w http.ResponseWriter, r *http.Request) {
	s.serveRecommend(w, r, true)
}

func (s *Server) serveRecommend(w http.ResponseWriter, r *http.Request, refresh bool) {
	intent, ctxName, class := recommendQuery(r)
	pool := s.recommend.Get(r.Context(), s.recommendProfile(), refresh)
	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "recommend_feed", s.recommendFeed(pool, intent, ctxName, class, time.Now()))
		return
	}
	respondJSON(w, s.recommendAnswer(pool, intent, ctxName, class))
}

// recommendEnginesNote says what toolchest's own engines hold or reserve
// on the GPUs now, which the recommendations leave out
// (recommendProfile), so a list that fits the cards is not read as fitting
// beside them. Empty when they hold nothing.
func (s *Server) recommendEnginesNote() string {
	var parts []string
	if s.process != nil && s.process.IsRunning() {
		loaded := 0
		if list, err := s.process.ListModels(); err == nil {
			for _, m := range list {
				if m.Status.Value == "loaded" || m.Status.Value == "loading" {
					loaded++
				}
			}
		}
		if loaded > 0 {
			parts = append(parts, count(loaded, "llama.cpp model loaded", "llama.cpp models loaded"))
		}
	}
	if s.radianceEnabled() {
		for _, inst := range s.radiance.Instances() {
			if s.radianceActive(inst.ID) {
				parts = append(parts, "Radiance "+inst.ID+" on "+gpuListText(inst.GPUs))
			}
		}
	}
	if s.basaltEnabled() {
		for _, inst := range s.basalt.Instances() {
			if s.basaltActive(inst.ID) {
				parts = append(parts, "Basalt "+inst.ID+" on "+gpuListText([]int{inst.GPU}))
			}
		}
	}
	if s.forksEnabled() {
		for _, inst := range s.forks.Instances() {
			if s.forkMgr.IsActive(inst.ID) {
				parts = append(parts, forkName(inst.ForkID)+" "+inst.ID+" on "+gpuListText(inst.GPUs()))
			}
		}
	}
	if s.genEnabled() {
		reserved := 0
		for _, inst := range s.gen.Instances() {
			if genServed(inst) {
				reserved++
			}
		}
		if reserved > 0 {
			parts = append(parts, count(reserved, "generation instance reserves memory", "generation instances reserve memory"))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "Toolchest's own engines use or reserve GPU memory now (" + strings.Join(parts, "; ") +
		"). The list plans on the GPUs without them, so a model can be downloaded for later. To load one, stop or unload what is in its way."
}

// gpuListText names GPUs for people: "GPU 1", "GPUs 0 and 1".
func gpuListText(gpus []int) string {
	if len(gpus) == 1 {
		return fmt.Sprintf("GPU %d", gpus[0])
	}
	names := make([]string, len(gpus))
	for i, g := range gpus {
		names[i] = strconv.Itoa(g)
	}
	if len(names) == 2 {
		return "GPUs " + names[0] + " and " + names[1]
	}
	return "GPUs " + strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
