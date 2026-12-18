package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// aceMusicEngineNeeded is the refusal when no engine socket answers.
const aceMusicEngineNeeded = "ACE Music instances run in a container, and no container engine answered. On a host install, start Docker or Podman. On a container install, run setup.sh again and allow llama-toolchest to start containers (--radiance-socket)."

// genBaseURL is where toolchest reaches an instance's server. An ACE
// Music instance in a container install is reached by its container's
// name on the shared network; everything else on its port of 127.0.0.1.
func (s *Server) genBaseURL(inst generation.Instance) string {
	if inst.Image != "" {
		return generation.AceMusicBaseURL(inst, s.inContainer())
	}
	return inst.BaseURL()
}

// launchAceMusic starts an ACE Music instance's container: the image is
// pulled the first time, which the instance's log shows.
func (s *Server) launchAceMusic(inst generation.Instance, set generation.ModelSet) error {
	if s.engine == nil {
		return conflictf("%s", aceMusicEngineNeeded)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := s.radiancePlacement(ctx)
	if err != nil {
		return err
	}
	place := generation.AceMusicPlace{Access: p.GPUAccess}
	if p.Mode == radiance.PlaceContainer {
		if err := s.radianceMgr.PrepareNetwork(ctx, p.SelfName); err != nil {
			return err
		}
		place.Network = p.Network
	}
	modelDir := generation.AceMusicModelDir(set)
	if modelDir == "" {
		return fmt.Errorf("the files of %s are not all in one folder, so ACE Music cannot load them; delete the set and download it again", set.Name)
	}
	dataDir := generation.AceMusicDataDir(s.cfgCopy().DataDir, inst.ID)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if place.Models, err = p.MountAt(modelDir, "/models", true); err != nil {
		return err
	}
	if place.Data, err = p.MountAt(dataDir, "/data", false); err != nil {
		return err
	}
	gpu, ok := s.gpuInfo(inst.GPU)
	if !ok {
		return fmt.Errorf("GPU %d not found", inst.GPU)
	}
	spec, err := generation.AceMusicSpec(inst, place, gpu)
	if err != nil {
		return err
	}
	base := generation.AceMusicBaseURL(inst, p.Mode == radiance.PlaceContainer)
	cfg := containerrun.Config{
		Spec:          spec,
		HealthURL:     base + "/api/info",
		HealthReady:   generation.AceMusicReady,
		HealthTimeout: generation.AceMusicHealthTimeout,
		StopTimeout:   generation.AceMusicStopTimeout,
	}
	cfg.OnReady, cfg.OnExit = s.genNotesHooks(inst, set.Kind, imageShortName(spec.Image))
	eng := s.engine
	return process.StartWith(s.genMgr.Instances, inst.ID, func() process.Starter[containerrun.Config] {
		return containerrun.New("ACE Music", eng, s.genMgr.History())
	}, cfg)
}

// gpuInfo is the latest reading of one GPU.
func (s *Server) gpuInfo(index int) (monitor.GPUInfo, bool) {
	for _, g := range s.monitor.Current().GPU {
		if g.Index == index {
			return g, true
		}
	}
	return monitor.GPUInfo{}, false
}

// removeAceMusicLeftovers removes the ACE Music containers an earlier
// run of toolchest left, for example after a crash: none of this run's
// instances has started yet, so every one is a leftover.
func (s *Server) removeAceMusicLeftovers() {
	if s.engine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := s.engine.List(ctx, generation.LabelGenInstance)
	if err != nil {
		slog.Warn("list leftover ACE Music containers", "error", err)
		return
	}
	for _, c := range list {
		if err := s.engine.Remove(ctx, c.ID, true); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("remove a leftover ACE Music container", "name", c.Name, "error", err)
			continue
		}
		slog.Info("removed a leftover ACE Music container", "name", c.Name)
	}
}

// --- Songs through the ACE Music session API ------------------------------

// aceMusicPoll is how often a song's events are read. A variable so tests
// can make it short.
var aceMusicPoll = time.Second

// aceMusicStopWait bounds the wait for a stopped song to end before its
// library entry is deleted.
const aceMusicStopWait = 15 * time.Second

// isAceMusic reports whether the instance runs the ACE Music service: only
// those instances have an image.
func isAceMusic(inst generation.Instance) bool { return inst.Image != "" }

// checkAceMusicRequest refuses what ACE Music cannot do: it makes songs
// from text, and covers that follow a score (resolveMusicSource reads a
// source job's score first). It takes no audio: its other tasks need
// source audio, and its covers of uploaded songs need SheetSage2, which
// the image does not have.
func checkAceMusicRequest(q musicRequest, captionField string) (code, msg string) {
	bad := func(m string) (string, string) { return "bad_request", m }
	task := q.task()
	if task != taskText2Music && task != taskCover {
		return "task_not_supported", "ACE Music does not support " + task + "; it makes songs from text (text2music) and covers from a score (cover)"
	}
	if q.source != nil || q.ref != nil {
		return "task_not_supported", "ACE Music takes no audio: a cover follows a score, from source_job or score. For a cover of an uploaded song, use an ACE-Step model"
	}
	if task == taskText2Music && (q.SourceJob != "" || q.Score != "") {
		return bad("source_job and score are used by task_type cover")
	}
	if task == taskCover {
		if (q.SourceJob == "") == (q.Score == "") {
			return bad("a cover needs one of source_job (an earlier ACE Music job) or score (an ABC score), not both")
		}
		if strings.TrimSpace(q.coverScore) == "" {
			return bad("the score to follow is empty")
		}
	}
	for name, v := range map[string]*float64{"audio_cover_strength": q.AudioCoverStrength, "cover_noise_strength": q.CoverNoiseStrength} {
		if v != nil {
			return bad(name + " is for ACE-Step covers; an ACE Music cover follows the score")
		}
	}
	if q.Track != "" {
		return "task_not_supported", "ACE Music does not make single stems yet; leave track out"
	}
	if strings.TrimSpace(q.Caption) == "" {
		return bad(captionField + " is required: a short description of the music")
	}
	if _, err := aceMusicBody(q); err != nil {
		return bad(err.Error())
	}
	return "", ""
}

// aceMusicBatchMaxSeconds is the longest song made in batch mode
// (streaming false), where the DiT and the decoder run over the whole
// song at once after the language model is done. That step's memory grows
// with the song, and under the 4 GiB audio cap it fits up to about 3
// minutes: on an R9700 (2026-12-17) a 180-second song took 80 s, and 300,
// 420 and 600 seconds ran out of memory. Longer songs, and songs whose
// length the model picks, use streaming mode, which works in 30-second
// windows and stays under the cap for 600 s, more slowly (a 180-second
// song took 111 s).
const aceMusicBatchMaxSeconds = 180

// aceMusicMaxSeconds is the longest song the service makes; it cuts a
// longer duration to this without a word, so toolchest refuses one.
const aceMusicMaxSeconds = 600

// aceMusicBodyLimit is the largest request body the service reads
// (64,000 bytes, daemon/api.rs); a long score with long lyrics can pass it.
const aceMusicBodyLimit = 64_000

// aceMusicBody is the POST /api/sessions body for a request. The service
// finds the vocal language itself, and its sampling defaults are its own
// tested recipe, so vocal_language, inference_steps, guidance_scale and
// rewrite_caption are not passed on. Toolchest saves only the finished
// song either way; the mode decides only how the service gets there
// (aceMusicBatchMaxSeconds).
func aceMusicBody(q musicRequest) (map[string]any, error) {
	if q.Duration > aceMusicMaxSeconds {
		return nil, fmt.Errorf("duration %g is more than ACE Music makes; the longest song is %d seconds", q.Duration, aceMusicMaxSeconds)
	}
	batch := q.Duration > 0 && q.Duration <= aceMusicBatchMaxSeconds
	body := map[string]any{"caption": q.Caption, "streaming": !batch}
	if q.Lyrics != "" {
		body["lyrics"] = q.Lyrics
	}
	if q.Duration > 0 {
		body["duration"] = q.Duration
	}
	if q.BPM > 0 {
		body["bpm"] = q.BPM
	}
	if q.KeyScale != "" {
		body["keyscale"] = q.KeyScale
	}
	if q.TimeSignature != "" {
		beats, err := beatsPerBar(q.TimeSignature)
		if err != nil {
			return nil, err
		}
		body["timesignature"] = beats
	}
	if q.Seed != nil {
		body["seed"] = *q.Seed
	}
	if q.task() == taskCover {
		body["score"] = q.coverScore
	}
	if raw, err := json.Marshal(body); err == nil && len(raw) > aceMusicBodyLimit {
		return nil, fmt.Errorf("the request is %d bytes with its score and lyrics; ACE Music takes at most %d", len(raw), aceMusicBodyLimit)
	}
	return body, nil
}

// resolveMusicSource readies a cover for ACE Music: it takes the score to
// follow from score, or from the file of the earlier job source_job names.
// From a job, an empty duration and lyrics also come from it, so the cover
// is as long as the original and sings its words.
func (s *Server) resolveMusicSource(q *musicRequest) (code, msg string) {
	if q.task() != taskCover {
		return "", ""
	}
	if q.SourceJob == "" {
		q.coverScore = q.Score
		return "", ""
	}
	bad := func(m string) (string, string) { return "bad_request", m }
	if q.Score != "" {
		return bad("a cover needs one of source_job or score, not both")
	}
	src, ok := s.genMusic.view(q.SourceJob)
	if !ok {
		return bad("source_job " + q.SourceJob + " is not a music job here (finished jobs are kept for 24 hours)")
	}
	if src.Status != musicSucceeded {
		return bad("source_job " + q.SourceJob + " is " + src.Status + "; a cover needs a song that succeeded")
	}
	if src.scorePath == "" {
		return bad("source_job " + q.SourceJob + " has no score; only songs that ACE Music made have one")
	}
	score, err := os.ReadFile(src.scorePath)
	if err != nil {
		return bad("reading the score of source_job " + q.SourceJob + ": " + err.Error())
	}
	q.coverScore = string(score)
	if q.Duration == 0 {
		if d, ok := src.Result["duration"].(float64); ok && d > 0 {
			q.Duration = math.Min(math.Round(d*100)/100, aceMusicMaxSeconds)
		}
	}
	if q.Lyrics == "" {
		q.Lyrics = src.Request.Lyrics
	}
	return "", ""
}

// beatsPerBar reads a time signature as ACE Music takes it, the beats per
// bar: "4" or "4/4" is 4.
func beatsPerBar(ts string) (int, error) {
	top, _, _ := strings.Cut(strings.TrimSpace(ts), "/")
	n, err := strconv.Atoi(strings.TrimSpace(top))
	if err != nil || n < 1 || n > 16 {
		return 0, fmt.Errorf("timesignature %q is not a time signature such as 4 or 3/4", ts)
	}
	return n, nil
}

// aceMusicEvent is one event of a song, as GET /api/sessions/{id}/events
// gives it. Only the fields toolchest reads.
type aceMusicEvent struct {
	Seq      int            `json:"seq"`
	Event    string         `json:"event"`
	Status   string         `json:"status"`
	Stage    string         `json:"stage"`
	Message  string         `json:"message"`
	Seed     *int64         `json:"seed"`
	Metadata map[string]any `json:"metadata"`
}

// aceMusicSong is what the service reported about a finished song.
type aceMusicSong struct {
	audio []byte
	// score is the song's ABC score, or empty when the service gave none.
	score string
	// plan holds the tempo, key, metre, length, language and caption the
	// service planned, and the seed it used.
	plan map[string]any
}

// runAceMusicSong makes one song on the ACE Music service at base and
// returns its audio as format ("mp3" or "wav"). onPhase hears
// musicPhaseSynthesizing when the music stage starts; until then the
// service plans the song. A cancelled ctx stops the song. The song is
// deleted from the service's library at the end, whatever the outcome:
// toolchest keeps its own copy.
func runAceMusicSong(ctx context.Context, base string, body map[string]any, format string, onPhase func(string)) (aceMusicSong, error) {
	out, _, err := postJSON(ctx, base+"/api/sessions", body)
	if err != nil {
		return aceMusicSong{}, err
	}
	var started struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out, &started); err != nil || started.ID == "" {
		return aceMusicSong{}, errors.New("/api/sessions returned no song ID")
	}
	id := started.ID
	// Not tied to ctx, which may have ended.
	bg := context.WithoutCancel(ctx)
	defer deleteAceMusicSong(bg, base, id)

	song := aceMusicSong{plan: map[string]any{}}
	since, lastErr, synth := 0, "", false
	for {
		select {
		case <-ctx.Done():
			stopAceMusicSong(bg, base, id)
			return aceMusicSong{}, ctx.Err()
		case <-time.After(aceMusicPoll):
		}
		raw, _, err := getBody(ctx, fmt.Sprintf("%s/api/sessions/%s/events?since=%d", base, id, since))
		if err != nil {
			if ctx.Err() != nil {
				continue // cancelled while polling; handled above
			}
			return aceMusicSong{}, err
		}
		var page struct {
			Events []aceMusicEvent `json:"events"`
			Status string          `json:"status"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return aceMusicSong{}, fmt.Errorf("reading the song's events: %w", err)
		}
		for _, ev := range page.Events {
			since = max(since, ev.Seq)
			switch ev.Event {
			case "status":
				if ev.Seed != nil {
					song.plan["seed"] = *ev.Seed
				}
			case "metadata":
				for k, v := range ev.Metadata {
					song.plan[k] = v
				}
			case "lm_progress", "dit", "decoder":
				if !synth && (ev.Event != "lm_progress" || ev.Stage == "music") {
					synth = true
					onPhase(musicPhaseSynthesizing)
				}
			case "error":
				lastErr = ev.Message
			}
		}
		switch page.Status {
		case "complete":
			audio, _, err := getBody(ctx, base+"/api/sessions/"+id+"/"+format)
			if err != nil {
				return aceMusicSong{}, fmt.Errorf("downloading the song: %w", err)
			}
			song.audio = audio
			song.score = aceMusicScore(ctx, base, id)
			return song, nil
		case "failed":
			return aceMusicSong{}, errors.New(firstNonEmpty(lastErr, "the service reported the song as failed"))
		case "stopped", "paused":
			return aceMusicSong{}, errors.New("the song was " + page.Status + " on the service")
		}
	}
}

// aceMusicScore returns a finished song's ABC score. Every song the
// service makes with a score (the default) has one; for others the service
// would run SheetSage2, which the image lacks, so a failure is only
// logged.
func aceMusicScore(ctx context.Context, base, id string) string {
	raw, _, err := postJSON(ctx, base+"/api/sessions/"+id+"/score", map[string]any{})
	if err != nil {
		slog.Warn("ACE Music song has no score", "song", id, "error", err)
		return ""
	}
	var sc struct {
		ABC string `json:"abc"`
	}
	if err := json.Unmarshal(raw, &sc); err != nil {
		slog.Warn("reading an ACE Music song's score", "song", id, "error", err)
	}
	return sc.ABC
}

// stopAceMusicSong ends a song early and waits a short time for it to
// end, so its library entry can be deleted.
func stopAceMusicSong(ctx context.Context, base, id string) {
	ctx, cancel := context.WithTimeout(ctx, aceMusicStopWait)
	defer cancel()
	if _, _, err := postJSON(ctx, base+"/api/sessions/"+id+"/stop", map[string]any{}); err != nil {
		slog.Warn("stop an ACE Music song", "song", id, "error", err)
		return
	}
	for ctx.Err() == nil {
		raw, _, err := getBody(ctx, base+"/api/sessions/"+id)
		if err != nil {
			return
		}
		var st struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(raw, &st) == nil && slices.Contains([]string{"stopped", "complete", "failed", "paused"}, st.Status) {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(aceMusicPoll):
		}
	}
}

// deleteAceMusicSong removes a song from the service's library, so the
// instance's data folder does not grow with every song.
func deleteAceMusicSong(ctx context.Context, base, id string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, _, err := postJSON(ctx, base+"/api/library", map[string]any{"action": "delete_song", "id": id}); err != nil {
		slog.Warn("delete an ACE Music song from the service's library", "song", id, "error", err)
	}
}

// aceMusicResult is a finished job's result: the plan the service made,
// with the request's lyrics, in the names /v1/music/jobs uses.
func aceMusicResult(q musicRequest, plan map[string]any) map[string]any {
	result := map[string]any{"caption": q.Caption}
	if q.Lyrics != "" {
		result["lyrics"] = q.Lyrics
	}
	for _, k := range []string{"caption", "bpm", "duration", "keyscale", "timesignature", "seed"} {
		if v, ok := plan[k]; ok {
			result[k] = v
		}
	}
	if v, ok := plan["language"]; ok {
		result["vocal_language"] = v
	}
	return result
}
