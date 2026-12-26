package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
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
	gpu, ok := s.gpuInfo(inst.GPU)
	if !ok {
		return fmt.Errorf("GPU %d not found", inst.GPU)
	}
	vendor := s.monitor.GPUVendor()
	place := generation.AceMusicPlace{Access: p.GPUAccess, Vendor: vendor}
	if vendor == "nvidia" {
		if err := p.CheckNVIDIA(); err != nil {
			return conflictf("%v.", err)
		}
		place.Access = p.NVIDIAAccess(gpu.CDIDevice())
	}
	if image := generation.AceMusicInstanceImage(inst.Image, vendor); image != inst.Image {
		slog.Info("ACE Music instance runs the image for this machine's GPUs", "instance", inst.ID, "stored", inst.Image, "image", image)
	}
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
		ErrorHint:     containerrun.CDIHint("ACE Music"),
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

// removeLeftoverContainers removes the containers of what ("ACE Music")
// with the given label that an earlier run of toolchest left, for example
// after a crash. It runs before any of this run's instances has started,
// so every one is a leftover.
func (s *Server) removeLeftoverContainers(what, label string) {
	if s.engine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list, err := s.engine.List(ctx, label)
	if err != nil {
		slog.Warn("failed to list leftover "+what+" containers", "error", err)
		return
	}
	for _, c := range list {
		if err := s.engine.Remove(ctx, c.ID, true); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("failed to remove a leftover "+what+" container", "name", c.Name, "error", err)
			continue
		}
		slog.Info("removed a leftover "+what+" container", "name", c.Name)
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
	if task != taskText2Music && task != taskCover && task != taskRetake {
		return "task_not_supported", "ACE Music does not support " + task + "; it makes songs from text (text2music), covers from a score (cover) and retakes (retake)"
	}
	if q.source != nil || q.ref != nil {
		return "task_not_supported", "ACE Music takes no audio: a cover follows a score, from source_job or score. For a cover of an uploaded song, use an ACE-Step model"
	}
	if task == taskText2Music && (q.SourceJob != "" || q.Score != "") {
		return bad("source_job and score are used by task_type cover and retake")
	}
	if task != taskRetake && q.RetakeFrom != nil {
		return bad("retake_from is used by task_type retake")
	}
	if task == taskRetake {
		// resolveMusicSource checked the rest.
		if q.retakeSong == "" {
			return bad("a retake needs source_job: an earlier ACE Music job")
		}
		return "", ""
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

// aceMusicStart is where a request's song starts on the service, and the
// body to send there: POST /api/sessions for a new song or a cover, and
// the source song's retake route for a retake.
func aceMusicStart(q musicRequest) (path string, body map[string]any, err error) {
	if q.task() != taskRetake {
		body, err = aceMusicBody(q)
		return "/api/sessions", body, err
	}
	seed := rand.Int64N(1 << 31)
	if q.Seed != nil {
		seed = *q.Seed
	}
	return "/api/sessions/" + q.retakeSong + "/retake", map[string]any{"seconds": *q.RetakeFrom, "seed": seed}, nil
}

// sourceMusicJob returns the finished job source_job names, for a cover
// or a retake.
func (s *Server) sourceMusicJob(id, task string) (musicJob, string) {
	src, ok := s.genMusic.view(id)
	if !ok {
		return src, "source_job " + id + " is not a music job here (finished jobs are kept for 24 hours)"
	}
	if src.Status != musicSucceeded {
		return src, "source_job " + id + " is " + src.Status + "; a " + task + " needs a song that succeeded"
	}
	return src, ""
}

// resolveMusicSource readies a cover or a retake for ACE Music on inst.
// A cover takes the score to follow from score, or from the file of the
// earlier job source_job names; from a job, an empty duration and lyrics
// also come from it, so the cover is as long as the original and sings
// its words. A retake starts from source_job's song in the instance's
// library, and keeps its caption, lyrics and plan.
func (s *Server) resolveMusicSource(q *musicRequest, inst generation.Instance) (code, msg string) {
	bad := func(m string) (string, string) { return "bad_request", m }
	switch q.task() {
	case taskRetake:
		return s.resolveRetake(q, inst)
	case taskCover:
	default:
		return "", ""
	}
	if q.SourceJob == "" {
		q.coverScore = q.Score
		return "", ""
	}
	if q.Score != "" {
		return bad("a cover needs one of source_job or score, not both")
	}
	src, m := s.sourceMusicJob(q.SourceJob, "cover")
	if m != "" {
		return bad(m)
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

func (s *Server) resolveRetake(q *musicRequest, inst generation.Instance) (code, msg string) {
	bad := func(m string) (string, string) { return "bad_request", m }
	if q.SourceJob == "" {
		return bad("a retake needs source_job: the earlier ACE Music job to start from")
	}
	if q.RetakeFrom == nil {
		return bad("a retake needs retake_from: how many seconds of the source to keep")
	}
	for name, set := range map[string]bool{
		"caption": q.Caption != "", "lyrics": q.Lyrics != "", "score": q.Score != "", "duration": q.Duration != 0,
		"bpm": q.BPM != 0, "keyscale": q.KeyScale != "", "timesignature": q.TimeSignature != "",
	} {
		if set {
			return bad(name + " is not used by a retake, which keeps the source's caption, lyrics and plan; leave it out")
		}
	}
	src, m := s.sourceMusicJob(q.SourceJob, "retake")
	if m != "" {
		return bad(m)
	}
	if src.serviceSong == "" {
		return bad("source_job " + q.SourceJob + " cannot be retaken: only ACE Music songs that are still kept on the instance can be")
	}
	if src.InstanceID != inst.ID {
		return bad("source_job " + q.SourceJob + " was made on " + src.InstanceID + ", and a retake runs there: send that model, or leave model out")
	}
	length, _ := src.Result["duration"].(float64)
	if *q.RetakeFrom <= 0 || (length > 0 && *q.RetakeFrom >= length) {
		return bad(fmt.Sprintf("retake_from must be more than 0 and less than the source's length, %.2f seconds", length))
	}
	q.retakeSong = src.serviceSong
	q.Lyrics = src.Request.Lyrics
	return "", ""
}

// isAceMusicNotFound reports whether the service answered that a song
// does not exist.
func isAceMusicNotFound(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "http 404") || strings.Contains(m, "not found")
}

// dropAceMusicSong deletes a removed job's song from the service's
// library, when its instance runs; cleanAceMusicLibrary catches the rest
// at the instance's next run.
func (s *Server) dropAceMusicSong(j musicJob) {
	if j.serviceSong == "" {
		return
	}
	go func() {
		inst, err := s.gen.Instance(j.InstanceID)
		if err != nil || !isAceMusic(inst) || !s.genMgr.IsRunning(inst.ID) {
			return
		}
		deleteAceMusicSong(context.Background(), s.genBaseURL(inst), j.serviceSong)
	}()
}

// aceMusicFinal are the song statuses that can be deleted: a song in any
// other state is being made.
var aceMusicFinal = []string{"complete", "failed", "stopped", "paused"}

// aceMusicListPages bounds how much of a library is read: 100 pages of 20.
const aceMusicListPages = 100

// cleanAceMusicLibrary deletes from the instance's library every finished
// song that no music job holds: songs of jobs pruned or deleted while the
// instance was stopped, and songs left by a crash. It runs once per run of
// the instance, before its first job.
func (s *Server) cleanAceMusicLibrary(ctx context.Context, inst generation.Instance, base string) {
	started := s.genMgr.Status(inst.ID).StartedAt
	s.aceMusicCleanedMu.Lock()
	if s.aceMusicCleaned == nil {
		s.aceMusicCleaned = map[string]time.Time{}
	}
	done := s.aceMusicCleaned[inst.ID].Equal(started)
	s.aceMusicCleaned[inst.ID] = started
	s.aceMusicCleanedMu.Unlock()
	if done {
		return
	}
	keep := map[string]bool{}
	for _, j := range s.genMusic.list(nil) {
		if j.InstanceID == inst.ID && j.serviceSong != "" {
			keep[j.serviceSong] = true
		}
	}
	var drop []string
	for page := range aceMusicListPages {
		raw, _, err := getBody(ctx, fmt.Sprintf("%s/api/sessions?sort=oldest&offset=%d", base, page*20))
		if err != nil {
			slog.Warn("failed to list an ACE Music library", "instance", inst.ID, "error", err)
			return
		}
		var list struct {
			Sessions []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"sessions"`
			More bool `json:"more"`
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			slog.Warn("failed to read an ACE Music library", "instance", inst.ID, "error", err)
			return
		}
		for _, song := range list.Sessions {
			if !keep[song.ID] && slices.Contains(aceMusicFinal, song.Status) {
				drop = append(drop, song.ID)
			}
		}
		if !list.More {
			break
		}
	}
	for _, id := range drop {
		deleteAceMusicSong(ctx, base, id)
	}
	if len(drop) > 0 {
		slog.Info("removed ACE Music songs that no job holds", "instance", inst.ID, "songs", len(drop), "kept", len(keep))
	}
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
	// Seconds is, on a fork event, where a retake really cut its source.
	Seconds *float64 `json:"seconds"`
}

// aceMusicSong is what the service reported about a finished song.
type aceMusicSong struct {
	// id is the song's ID in the service's library.
	id    string
	audio []byte
	// score is the song's ABC score, or empty when the service gave none.
	score string
	// plan holds the tempo, key, metre, length, language and caption the
	// service planned, and the seed it used.
	plan map[string]any
}

// runAceMusicSong makes one song on the ACE Music service at base,
// started by posting body to path (aceMusicStart), and returns its audio
// as format ("mp3" or "wav"). onPhase hears musicPhaseSynthesizing when
// the music stage starts; until then the service plans the song. A
// cancelled ctx stops the song. A song that fails or is cancelled is
// deleted from the service's library; one that completes is kept there
// when keep is set, so it can be retaken, and deleted otherwise.
func runAceMusicSong(ctx context.Context, base, path string, body map[string]any, format string, onPhase func(string), keep bool) (song aceMusicSong, err error) {
	out, _, err := postJSON(ctx, base+path, body)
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
	defer func() {
		if err != nil || !keep {
			deleteAceMusicSong(bg, base, id)
		}
	}()

	song = aceMusicSong{id: id, plan: map[string]any{}}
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
			case "fork":
				if ev.Seconds != nil {
					song.plan["retake_from"] = *ev.Seconds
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
		slog.Warn("failed to get an ACE Music song's score", "song", id, "error", err)
		return ""
	}
	var sc struct {
		ABC string `json:"abc"`
	}
	if err := json.Unmarshal(raw, &sc); err != nil {
		slog.Warn("failed to read an ACE Music song's score", "song", id, "error", err)
	}
	return sc.ABC
}

// stopAceMusicSong ends a song early and waits a short time for it to
// end, so its library entry can be deleted.
func stopAceMusicSong(ctx context.Context, base, id string) {
	ctx, cancel := context.WithTimeout(ctx, aceMusicStopWait)
	defer cancel()
	if _, _, err := postJSON(ctx, base+"/api/sessions/"+id+"/stop", map[string]any{}); err != nil {
		slog.Warn("failed to stop an ACE Music song", "song", id, "error", err)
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
		slog.Warn("failed to delete an ACE Music song from the service's library", "song", id, "error", err)
	}
}

// aceMusicResult is a finished job's result: the plan the service made,
// with the request's lyrics, in the names /v1/music/jobs uses.
func aceMusicResult(q musicRequest, plan map[string]any) map[string]any {
	result := map[string]any{"caption": q.Caption}
	if q.Lyrics != "" {
		result["lyrics"] = q.Lyrics
	}
	for _, k := range []string{"caption", "bpm", "duration", "keyscale", "timesignature", "seed", "retake_from"} {
		if v, ok := plan[k]; ok {
			result[k] = v
		}
	}
	if v, ok := plan["language"]; ok {
		result["vocal_language"] = v
	}
	return result
}
