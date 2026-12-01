package api

// Kept and continued videos (issue #740). A video job sent with
// keep_latent runs toolchest's own LTX script (generation.RenderContinue)
// instead of sd-server's video route and keeps its final latent. A job
// sent with continue_from holds the source's last frames and its sound for
// the same time, makes the rest, and returns the joined video so far.
//
// Each such job keeps three files in the video folder: <id>.clip.avi (its
// own clip, held part included; the next continuation cuts its tail from
// here), <id>.npy (its latent) and <id>.avi (the joined video so far; for a
// first job a link to its clip). A continuation also keeps
// <id>.segment.avi, its new part alone. When it is accepted, a
// continuation links the source's files as <id>.src-*, so deleting the
// source does not break it; they are removed when it ends.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/videofile"
)

// continueFade is the sound crossfade at each join. 20 ms removed the
// click in the #740 tests.
const continueFade = 20 * time.Millisecond

// videoContinue is what a kept or continuing job needs to run. It is
// dropped when the job ends.
type videoContinue struct {
	// StartImage is a first job's start image, base64, or "".
	StartImage string `json:"-"`

	// A continuation's links to the source's files, its own frame count
	// (which its latent covers) and the joined video's frame count.
	SourceClip, SourceLatent, SourceJoined string
	SourceFrames, SourceJoinedFrames       int
	Overlap                                int
}

// continuing says whether the job continues another (rather than being a
// kept first job).
func (c *videoContinue) continuing() bool { return c != nil && c.SourceLatent != "" }

// files are the source links, which the job owns while it waits and runs.
func (c *videoContinue) files() []string {
	if c == nil {
		return nil
	}
	return nonEmpty(c.SourceClip, c.SourceLatent, c.SourceJoined)
}

func nonEmpty(paths ...string) []string {
	var out []string
	for _, p := range paths {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// roundContinueFrames is frames rounded down to 1 + 8k, as sd-server's
// LTX recipe rounds them (frame_rounding "floor"). The script's
// latent_shape would round up, so the job asks for the made count.
func roundContinueFrames(frames int) int {
	if frames <= 1 {
		return 1
	}
	return (frames-1)/generation.ContinueOverlapStep*generation.ContinueOverlapStep + 1
}

// prepareContinue checks a kept or continuing request and, for a
// continuation, links the source's files under the new job's ID. req is
// the request buildVideoRequest made; its frames are already rounded.
func (s *Server) prepareContinue(id string, in videoInput, inst generation.Instance, req videoJobRequest) (*videoContinue, *requestError) {
	c := &videoContinue{StartImage: in.StartImage}
	if req.ContinueFrom == "" {
		return c, nil
	}
	src, ok := s.genVideoJobs.view(req.ContinueFrom)
	switch {
	case !ok:
		return nil, &requestError{status: http.StatusNotFound, code: "source_not_found",
			msg: fmt.Sprintf("there is no video job %q to continue; it may have been deleted", req.ContinueFrom)}
	case src.Status != jobSucceeded || src.Video == nil:
		return nil, &requestError{status: http.StatusConflict, code: "source_not_ready",
			msg: fmt.Sprintf("video job %s is %s; only a finished job can be continued", src.ID, src.Status)}
	case !src.Video.Kept || src.latent == "" || src.clip == "":
		return nil, &requestError{status: http.StatusConflict, code: "source_not_kept",
			msg: fmt.Sprintf("video job %s did not keep its latent, so it cannot be continued; send the first job with keep_latent", src.ID)}
	}
	srcSet := ""
	if si, err := s.gen.Instance(src.InstanceID); err == nil {
		srcSet = si.ModelSetID
	}
	switch {
	case src.InstanceID != inst.ID && srcSet != inst.ModelSetID:
		return nil, badRequest("source_mismatch", "video job %s was made by another model; continue it with the model that made it", src.ID)
	case src.Request.Size != req.Size:
		return nil, badRequest("source_mismatch", "video job %s is %s; a continuation must be the same size, not %s", src.ID, src.Request.Size, req.Size)
	case src.Request.FPS != req.FPS:
		return nil, badRequest("source_mismatch", "video job %s is %d fps; a continuation must have the same frame rate, not %d", src.ID, src.Request.FPS, req.FPS)
	}

	clipInfo, err := probeFile(src.clip)
	if err != nil {
		return nil, &requestError{status: http.StatusConflict, code: "source_not_kept", msg: fmt.Sprintf("video job %s's clip cannot be read: %v", src.ID, err)}
	}
	joinedInfo, err := probeFile(src.path)
	if err != nil {
		return nil, &requestError{status: http.StatusConflict, code: "source_not_kept", msg: fmt.Sprintf("video job %s's video cannot be read: %v", src.ID, err)}
	}
	c.Overlap, c.SourceFrames, c.SourceJoinedFrames = req.OverlapFrames, clipInfo.Frames, joinedInfo.Frames
	if err := generation.ContinueOverlapOK(c.Overlap, req.Frames, c.SourceFrames); err != nil {
		return nil, badRequest("bad_value", "%s", err.Error())
	}

	dir := s.videoDir()
	links := []struct {
		dst  *string
		from string
		name string
	}{
		{&c.SourceClip, src.clip, id + ".src-clip.avi"},
		{&c.SourceLatent, src.latent, id + ".src-latent.npy"},
		{&c.SourceJoined, src.path, id + ".src-joined.avi"},
	}
	for _, l := range links {
		to := filepath.Join(dir, l.name)
		if err := linkOrCopy(l.from, to); err != nil {
			removeFiles(c.files()...)
			return nil, &requestError{status: http.StatusInternalServerError, code: "server_error", msg: "keeping the source's files: " + err.Error()}
		}
		*l.dst = to
	}
	return c, nil
}

// canContinue says whether the instance can keep and continue videos: its
// set's recipe can (generation.SetCanContinue) and its build has DGL. As
// for video upscalers, an instance whose build is not found is not refused
// here: it cannot start, and starting it says why.
func (s *Server) canContinue(inst generation.Instance, set generation.ModelSet) bool {
	if !generation.SetCanContinue(set) {
		return false
	}
	b := s.resolveBackendBuild(string(generation.KindVideo), inst.BuildID)
	return b == nil || generation.BuildHasDGL(*b)
}

// probeFile reads a clip's Info from a file.
func probeFile(path string) (videofile.Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return videofile.Info{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return videofile.Info{}, err
	}
	return videofile.Probe(f, st.Size())
}

// linkOrCopy makes to a hard link of from, or a copy when the two are on
// different file systems.
func linkOrCopy(from, to string) error {
	if err := os.Link(from, to); err == nil {
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(to)
		return err
	}
	return out.Close()
}

// startImageExt names a start image's file by its content, for image::load.
func startImageExt(data []byte) string {
	switch http.DetectContentType(data) {
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/bmp":
		return ".bmp"
	default:
		return ".png"
	}
}

// continueResult is a kept or continuing job's files and video.
type continueResult struct {
	clip, latent, joined, segment string
	video                         *videoJobVideo
}

// runVideoContinue runs a kept or continuing job's script on the instance
// and saves its files. It returns an error message for the job, or a
// context error when the job was cancelled.
func (s *Server) runVideoContinue(ctx context.Context, id string, inst generation.Instance, req videoJobRequest, c *videoContinue) (continueResult, error) {
	var res continueResult
	set, err := s.gen.ModelSet(inst.ModelSetID)
	if err != nil {
		return res, err
	}
	in, out, err := generation.DGLWorkDirs(s.cfg.DataDir, inst.ID)
	if err != nil {
		return res, err
	}
	var work []string
	defer func() { removeFiles(work...) }()

	w, h, _ := parseSize(req.Size)
	job := generation.ContinueJob{
		Prompt: req.Prompt, Seed: req.Seed, Width: w, Height: h, Frames: req.Frames, FPS: req.FPS,
		OutputPath: "output/" + id + ".avi", LatentPath: "output/" + id + ".npy",
	}
	work = append(work, filepath.Join(out, id+".avi"), filepath.Join(out, id+".npy"))
	if c.StartImage != "" {
		data, err := base64.StdEncoding.DecodeString(c.StartImage)
		if err != nil {
			return res, errors.New("the start image is not valid base64")
		}
		name := id + ".start" + startImageExt(data)
		work = append(work, filepath.Join(in, name))
		if err := os.WriteFile(filepath.Join(in, name), data, 0o644); err != nil {
			return res, err
		}
		job.StartImagePath = "input/" + name
	}
	if c.continuing() {
		tail, latent := id+".tail.avi", id+".source.npy"
		work = append(work, filepath.Join(in, tail), filepath.Join(in, latent))
		// The tail is a short clip: video::load reads at most 256 MiB,
		// which a whole Full clip passes.
		parts := []videofile.AVIPart{{Path: c.SourceClip, From: c.SourceFrames - c.Overlap, To: c.SourceFrames}}
		if err := videofile.WriteAVIParts(filepath.Join(in, tail), parts, false, 0); err != nil {
			return res, fmt.Errorf("cutting the source's last frames: %w", err)
		}
		if err := linkOrCopy(c.SourceLatent, filepath.Join(in, latent)); err != nil {
			return res, err
		}
		job.TailPath, job.SourceLatentPath, job.SourceFrames, job.Overlap = "input/"+tail, "input/"+latent, c.SourceFrames, c.Overlap
	}
	args := append(generation.InstanceRunArgs(set, inst), inst.ExtraArgs...)
	source, err := generation.RenderContinue(set, args, job)
	if err != nil {
		return res, err
	}
	steps := &continueSteps{split: c.continuing(), total: generation.ContinueSteps(args)}
	shape, err := runDGLJob(ctx, inst.BaseURL(), source, func(p dglProgress) {
		s.genVideoJobs.update(id, func(j *videoJob) { j.Progress = steps.next(p) })
	})
	if err != nil {
		return res, err
	}

	s.genVideoJobs.update(id, func(j *videoJob) { j.Phase, j.Progress = imagePhaseSaving, nil })
	dir := s.videoDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, err
	}
	res.clip, res.latent, res.joined = filepath.Join(dir, id+".clip.avi"), filepath.Join(dir, id+".npy"), filepath.Join(dir, id+".avi")
	keep := false
	defer func() {
		if !keep {
			removeFiles(res.clip, res.latent, res.joined, res.segment)
		}
	}()
	if err := os.Rename(filepath.Join(out, id+".avi"), res.clip); err != nil {
		return res, fmt.Errorf("sd-server's clip is missing: %w", err)
	}
	if err := os.Rename(filepath.Join(out, id+".npy"), res.latent); err != nil {
		return res, fmt.Errorf("sd-server's latent is missing: %w", err)
	}
	if c.continuing() {
		res.segment = filepath.Join(dir, id+".segment.avi")
		parts := []videofile.AVIPart{
			{Path: c.SourceJoined, From: 0, To: c.SourceJoinedFrames},
			{Path: res.clip, From: c.Overlap, To: shape.Frames},
		}
		if err := videofile.WriteAVIParts(res.joined, parts, true, continueFade); err != nil {
			return res, fmt.Errorf("joining the videos: %w", err)
		}
		if err := videofile.WriteAVIParts(res.segment, parts[1:], true, 0); err != nil {
			return res, fmt.Errorf("saving the new part: %w", err)
		}
	} else if err := linkOrCopy(res.clip, res.joined); err != nil {
		return res, err
	}
	joined, err := probeFile(res.joined)
	if err != nil {
		return res, err
	}
	st, err := os.Stat(res.joined)
	if err != nil {
		return res, err
	}
	res.video = &videoJobVideo{
		URL: "/v1/videos/jobs/" + id + "/video", MimeType: "video/x-msvideo", Format: "avi",
		Frames: joined.Frames, FPS: req.FPS, Width: shape.Width, Height: shape.Height, Bytes: st.Size(), Kept: true,
	}
	if c.continuing() {
		res.video.SegmentURL = "/v1/videos/jobs/" + id + "/segment"
		res.video.SegmentFrames = shape.Frames - c.Overlap
	}
	keep = true
	return res, nil
}

// continueSteps turns the script's progress into the job's. Only sampling
// counts steps; sd-server reports other counts too (tensors while loading).
// A continuation samples one step per call (split). sd.cpp numbers each
// sampling call as a pass and puts the pass in every report, also in the
// stages between calls, so the pass is the step that runs; the short
// sampling reports themselves are mostly missed between polls.
type continueSteps struct {
	split bool
	total int
}

func (c *continueSteps) next(p dglProgress) *vidProgress {
	vp := &vidProgress{Stage: p.Stage, Detail: p.Detail}
	if c.split {
		if p.Pass > 0 && c.total > 0 {
			vp.Step, vp.TotalSteps = min(p.Pass, c.total), c.total
		}
		return vp
	}
	if (p.Stage == "sampling" || p.Detail == "sampling") && p.Completed != nil && p.Total != nil {
		vp.Step, vp.TotalSteps = *p.Completed, *p.Total
	}
	return vp
}

// continueError is the job's error message for a failed script run.
func (s *Server) continueError(err error, inst generation.Instance) string {
	switch {
	case errors.Is(err, errDGLMemory):
		return "sd.cpp ran out of GPU memory for this video; make it shorter or smaller, or measure the instance to see what fits. Its log on the Server page says more"
	case !s.genMgr.IsRunning(inst.ID) || backendGone(err):
		return "the backend stopped while making the video; its log on the Server page says why"
	}
	return "generating: " + err.Error()
}

// parseSize reads "WIDTHxHEIGHT".
func parseSize(size string) (w, h int, err error) {
	ws, hs, ok := strings.Cut(size, "x")
	if !ok {
		return 0, 0, fmt.Errorf("size %q is not WIDTHxHEIGHT", size)
	}
	if w, err = strconv.Atoi(ws); err != nil {
		return 0, 0, err
	}
	h, err = strconv.Atoi(hs)
	return w, h, err
}
