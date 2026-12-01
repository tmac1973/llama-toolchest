package generation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Video continuation (issue #740): a video job can keep its final latent,
// and a later job can continue it. Both run ltx-continue.dgl.tmpl on the
// instance's sd-server instead of its own video route. The continuation
// holds the source's last frames and its sound for the same time, so motion
// and sound carry over the join. See plan/video-continuation.

// continueRecipes are the recipes whose sets can keep and continue videos.
// Each needs its own test before it is added: the template's latent layout,
// audio rate and hold are LTX-2.x's, and only LTX-2.5 has been tried.
var continueRecipes = []string{"ltx25-dev"}

// ContinueSlots are the slots of the files the continuation script loads
// by path. sd-server lets a DGL script load models only from under a
// --model-dir, so an instance of a continuable set gets their folders.
var ContinueSlots = []string{"diffusion_model", "llm", "vae", "audio_vae"}

// ContinueOverlapStep is the step of a continuation's held frames: the LTX
// VAE packs 1 + 8k frames into 1 + k latents.
const ContinueOverlapStep = 8

// DefaultContinueOverlap is how many of the source's last frames a
// continuation holds when the job gives none: about 1 s at 24 fps. The
// field tests in #740 used it.
const DefaultContinueOverlap = 25

// ContinueStrength is how strongly a kept job from a start image keeps
// that image: sd.cpp's default strength (src/config.cpp), so a kept job
// matches sd-server's own route.
const ContinueStrength = 0.75

// SetCanContinue says whether jobs on the set can keep their latent and be
// continued. It checks the recipe only; RenderContinue also checks the
// set's flags.
func SetCanContinue(set ModelSet) bool {
	return set.Kind == KindVideo && slices.Contains(continueRecipes, set.Recipe)
}

// ContinueJob is what one kept or continuing video job fills into the
// script. Paths are relative to the instance folder, sd-server's working
// folder ("input/…", "output/…"), except that model paths come from the set.
type ContinueJob struct {
	Prompt                     string
	Seed                       int64
	Width, Height, Frames, FPS int

	// StartImagePath is a kept first job's start image, or "".
	StartImagePath string

	// A continuing job: TailPath is a clip of the source's last Overlap
	// frames (toolchest cuts it from the source's clip), SourceLatentPath
	// the source's kept latent, and SourceFrames the source's own frame
	// count, which its latent covers. All empty or zero for a first job.
	TailPath         string
	SourceLatentPath string
	SourceFrames     int
	Overlap          int

	// OutputPath is the clip (AVI, with its sound); LatentPath the final
	// latent (.npy).
	OutputPath string
	LatentPath string
}

// Continuing says whether the job continues another.
func (j ContinueJob) Continuing() bool { return j.SourceLatentPath != "" }

// RenderContinue fills in ltx-continue.dgl.tmpl for one job. args are the
// instance's sd-server flags (InstanceRunArgs plus its extra flags): the
// script loads the models with the same options and samples with the same
// steps and method.
func RenderContinue(set ModelSet, args []string, job ContinueJob) (string, error) {
	if !SetCanContinue(set) {
		return "", fmt.Errorf("set %s cannot keep or continue videos", set.ID)
	}
	flags, err := continueFlags(args)
	if err != nil {
		return "", fmt.Errorf("set %s: %w", set.ID, err)
	}
	if job.Width < 64 || job.Height < 64 || job.Frames < 1 || job.FPS < 1 {
		return "", fmt.Errorf("bad size %dx%d, %d frames at %d fps", job.Width, job.Height, job.Frames, job.FPS)
	}
	if !strings.HasSuffix(job.OutputPath, ".avi") {
		return "", fmt.Errorf("the clip must be an .avi file, not %q", job.OutputPath)
	}
	if !strings.HasSuffix(job.LatentPath, ".npy") {
		return "", fmt.Errorf("the latent must be an .npy file, not %q", job.LatentPath)
	}
	if job.Continuing() {
		if job.StartImagePath != "" {
			return "", errors.New("a continuing job cannot have a start image")
		}
		if err := ContinueOverlapOK(job.Overlap, job.Frames, job.SourceFrames); err != nil {
			return "", err
		}
		if job.TailPath == "" {
			return "", errors.New("a continuing job needs the source's tail clip")
		}
	}

	paths := map[string]string{}
	for _, c := range set.Components {
		paths[c.Slot] = c.Path
	}
	data := struct {
		DiT, Text, VAE, AudioVAE                             string
		DiTOptions, TextOptions, VAEOptions, AudioVAEOptions string
		VAERunOptions                                        string
		Prompt, Method                                       string
		Seed                                                 int64
		Width, Height, Frames, FPS, Steps                    int
		StartImage                                           string
		Strength                                             string
		Continue                                             bool
		Tail, SourceLatent                                   string
		SourceFrames, Overlap                                int
		Output, Latent                                       string
	}{
		Seed: job.Seed, Width: job.Width, Height: job.Height, Frames: job.Frames, FPS: job.FPS, Steps: flags.steps,
		Continue: job.Continuing(), SourceFrames: job.SourceFrames, Overlap: job.Overlap,
		Strength: strconv.FormatFloat(ContinueStrength, 'f', -1, 64),
	}
	for _, f := range []struct {
		dst   *string
		value string
		name  string
	}{
		{&data.DiT, paths["diffusion_model"], "the diffusion model"},
		{&data.Text, paths["llm"], "the text model"},
		{&data.VAE, paths["vae"], "the VAE"},
		{&data.AudioVAE, paths["audio_vae"], "the audio VAE"},
		{&data.Output, job.OutputPath, "the clip"},
		{&data.Latent, job.LatentPath, "the latent"},
	} {
		if f.value == "" {
			return "", fmt.Errorf("the script needs %s's path", f.name)
		}
		q, err := dglString(f.value)
		if err != nil {
			return "", err
		}
		*f.dst = q
	}
	for _, f := range []struct {
		dst   *string
		value string
	}{
		{&data.StartImage, job.StartImagePath},
		{&data.Tail, job.TailPath},
		{&data.SourceLatent, job.SourceLatentPath},
	} {
		if f.value == "" {
			continue
		}
		q, err := dglString(f.value)
		if err != nil {
			return "", err
		}
		*f.dst = q
	}
	if data.Prompt, err = dglText(job.Prompt); err != nil {
		return "", err
	}
	if data.Method, err = dglText(flags.method); err != nil {
		return "", err
	}
	if data.DiTOptions, err = loaderOptions(flags.ditOptions()); err != nil {
		return "", err
	}
	if data.TextOptions, err = loaderOptions(flags.textOptions(paths["diffusion_model"])); err != nil {
		return "", err
	}
	if data.VAEOptions, err = loaderOptions(flags.vaeOptions()); err != nil {
		return "", err
	}
	data.AudioVAEOptions = data.VAEOptions
	data.VAERunOptions = flags.vaeRunOptions()

	var b bytes.Buffer
	if err := dglTemplates.Lookup("ltx-continue.dgl.tmpl").Execute(&b, data); err != nil {
		return "", err
	}
	return strings.TrimLeft(b.String(), "\n"), nil
}

// ContinueSteps is the sampling step count the script uses with an
// instance's flags, or 0 when they give none.
func ContinueSteps(args []string) int {
	s, err := continueFlags(args)
	if err != nil {
		return 0
	}
	return s.steps
}

// ContinueOverlapOK checks a continuation's held frames: 1 + 8k, fewer
// than the new job's frames (it must make something new), and no more than
// the source has.
func ContinueOverlapOK(overlap, frames, sourceFrames int) error {
	switch {
	case overlap < 1 || (overlap-1)%ContinueOverlapStep != 0:
		return fmt.Errorf("overlap_frames must be 1 + 8k (1, 9, 17, 25, 33, …), not %d", overlap)
	case overlap >= frames:
		return fmt.Errorf("overlap_frames (%d) must be fewer than the job's frames (%d)", overlap, frames)
	case overlap > sourceFrames:
		return fmt.Errorf("overlap_frames (%d) is more than the source's %d frames", overlap, sourceFrames)
	}
	return nil
}

// continueSettings are the sd-server flags the script follows.
type continueSettings struct {
	steps          int
	method         string
	flashAttn      bool
	textOnCPU      bool
	tensorRules    string
	vaeTiling      bool
	temporalTiling bool
}

// continueFlags reads the flags the script must follow from an instance's
// sd-server flags. The script has no negative prompt, so only CFG 1 (the
// distilled models) is accepted.
func continueFlags(args []string) (continueSettings, error) {
	s := continueSettings{method: "euler"}
	v, ok := argValue(args, "--steps")
	if !ok {
		return s, errors.New("its flags give no --steps")
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 1000 {
		return s, fmt.Errorf("--steps %q is not a step count", v)
	}
	s.steps = n
	cfg, ok := argValue(args, "--cfg-scale")
	if !ok {
		return s, errors.New("its flags give no --cfg-scale; continuing needs --cfg-scale 1")
	}
	if f, err := strconv.ParseFloat(cfg, 64); err != nil || f != 1 {
		return s, fmt.Errorf("continuing needs --cfg-scale 1 (a distilled model), not %s", cfg)
	}
	if m, ok := argValue(args, "--sampling-method"); ok && m != "" {
		s.method = m
	}
	s.flashAttn = slices.Contains(args, "--diffusion-fa")
	if fa, ok := argValue(args, "--flash-attn"); ok && strings.Contains(fa, "diffusion=on") {
		s.flashAttn = true
	}
	s.textOnCPU = TextModelOnCPU(args)
	s.tensorRules, _ = argValue(args, "--tensor-type-rules")
	s.vaeTiling = slices.Contains(args, "--vae-tiling")
	s.temporalTiling = slices.Contains(args, "--temporal-tiling")
	return s, nil
}

// loaderOption is one keyword argument of a model loader.
type loaderOption struct {
	name  string
	value any // string or bool
}

func (s continueSettings) common() []loaderOption {
	opts := []loaderOption{{"family", "ltxav"}}
	if s.tensorRules != "" {
		opts = append(opts, loaderOption{"tensor_type_rules", s.tensorRules})
	}
	return opts
}

func (s continueSettings) ditOptions() []loaderOption {
	opts := s.common()
	if s.flashAttn {
		opts = append(opts, loaderOption{"flash_attn_mode", "on"})
	}
	return opts
}

// textOptions: the LTX text model takes its projection from the diffusion
// model's file, as sd-server loads it.
func (s continueSettings) textOptions(projection string) []loaderOption {
	opts := s.common()
	if s.textOnCPU {
		opts = append(opts, loaderOption{"backend", "cpu"})
	}
	return append(opts, loaderOption{"projection_path", projection})
}

func (s continueSettings) vaeOptions() []loaderOption { return s.common() }

// vaeRunOptions is the tiling sd-server gives each VAE run for the same
// flags (sd.cpp src/api/generation_program.cpp tiling_options).
func (s continueSettings) vaeRunOptions() string {
	if !s.vaeTiling && !s.temporalTiling {
		return ""
	}
	return fmt.Sprintf(", tiling = tiling(enabled = %t, temporal_tiling = %t)", s.vaeTiling, s.temporalTiling)
}

// loaderOptions formats options as ", name = value, …".
func loaderOptions(opts []loaderOption) (string, error) {
	var b strings.Builder
	for _, o := range opts {
		var lit string
		switch v := o.value.(type) {
		case bool:
			lit = strconv.FormatBool(v)
		case string:
			q, err := dglText(v)
			if err != nil {
				return "", err
			}
			lit = q
		default:
			return "", fmt.Errorf("loader option %s has an unknown type", o.name)
		}
		fmt.Fprintf(&b, ", %s = %s", o.name, lit)
	}
	return b.String(), nil
}

// dglText quotes any text, such as a prompt, as a DGL string: DGL strings
// are JSON string literals (sd.cpp docs/dgl.md). It refuses text that is not
// valid UTF-8, which JSON would change.
func dglText(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", errors.New("text is not valid UTF-8")
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}
