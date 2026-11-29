package generation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ltxArgs are the LTX-2.5 distilled catalog set's flags.
var ltxArgs = []string{"--steps", "8", "--cfg-scale", "1", "--sampling-method", "euler",
	"--diffusion-fa", "--temporal-tiling",
	"--backend", "te=cpu", "--tensor-type-rules", `^text_encoders\.llm\.=q8_0`}

func continueTestSet() ModelSet {
	dir := "/models/gen-models/unsloth--LTX-2.5-GGUF/"
	return ModelSet{ID: "ltx", Kind: KindVideo, Recipe: "ltx25-dev", Components: []Component{
		{Slot: "diffusion_model", Path: dir + "distilled/ltx-2.5-22b-distilled-UD-Q4_K_XL.gguf"},
		{Slot: "llm", Path: dir + "text_encoders/gemma4-12b-with-proj-ltx-2.5-bf16.safetensors"},
		{Slot: "vae", Path: dir + "vae/ltx-2.5-video-vae-conv-bf16.safetensors"},
		{Slot: "audio_vae", Path: dir + "vae/ltx-2.5-audio-vae-bf16.safetensors"},
	}}
}

func keepJob() ContinueJob {
	return ContinueJob{
		Prompt: `A man in a yellow jacket walks along a park path. He says: "I think I left the keys near the old fountain."`,
		Seed:   42, Width: 768, Height: 512, Frames: 97, FPS: 24,
		OutputPath: "output/job1.avi", LatentPath: "output/job1.npy",
	}
}

func continueJob() ContinueJob {
	j := keepJob()
	j.Prompt = `He keeps walking and says: "...before it gets dark. Maybe they fell out of my pocket."`
	j.Seed = 43
	j.TailPath, j.SourceLatentPath, j.SourceFrames, j.Overlap = "input/job2.tail.avi", "input/job2.source.npy", 97, 25
	j.OutputPath, j.LatentPath = "output/job2.avi", "output/job2.npy"
	return j
}

func TestRenderContinueGolden(t *testing.T) {
	image := keepJob()
	image.StartImagePath = "input/job1.png"
	cases := []struct {
		name string
		job  ContinueJob
	}{
		{"ltx-continue-keep-text", keepJob()},
		{"ltx-continue-keep-image", image},
		{"ltx-continue-continue", continueJob()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := RenderContinue(continueTestSet(), ltxArgs, c.job)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", "dgl", c.name+".golden.dgl")
			if *updateGolden {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run go test -run TestRenderContinueGolden ./internal/generation/ -update-dgl)", err)
			}
			if got != string(want) {
				t.Errorf("script differs from %s; rerun with -update-dgl and check the diff", path)
			}
		})
	}
}

func TestRenderContinueOptions(t *testing.T) {
	got, err := RenderContinue(continueTestSet(), ltxArgs, keepJob())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`load_dit(model_path, family = "ltxav", tensor_type_rules = "^text_encoders\\.llm\\.=q8_0", flash_attn_mode = "on")`,
		`backend = "cpu", projection_path = "/models/gen-models/unsloth--LTX-2.5-GGUF/distilled/ltx-2.5-22b-distilled-UD-Q4_K_XL.gguf")`,
		`tiling = tiling(enabled = false, temporal_tiling = true)`,
		`steps = 8`,
		`method = "euler"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("script lacks %s", want)
		}
	}

	// The text model on the GPU (an instance's choice) drops backend = "cpu";
	// no tiling flags, no tiling option.
	gpu := TextModelToGPU([]string{"--steps", "8", "--cfg-scale", "1", "--backend", "te=cpu"})
	got, err = RenderContinue(continueTestSet(), gpu, keepJob())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, `backend = "cpu"`) || strings.Contains(got, "tiling(") || strings.Contains(got, "flash_attn_mode") {
		t.Errorf("unexpected loader options:\n%s", got)
	}
}

func TestRenderContinuePrompt(t *testing.T) {
	job := keepJob()
	job.Prompt = "line one\nline \"two\" with a \\ backslash, <tags> & é"
	got, err := RenderContinue(continueTestSet(), ltxArgs, job)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(got, "\n") {
		lit, ok := strings.CutPrefix(strings.TrimSpace(line), "prompt = ")
		if !ok {
			continue
		}
		var back string
		if err := json.Unmarshal([]byte(lit), &back); err != nil {
			t.Fatalf("prompt literal %s is not JSON: %v", lit, err)
		}
		if back != job.Prompt {
			t.Errorf("prompt round trip: got %q, want %q", back, job.Prompt)
		}
		return
	}
	t.Fatal("no prompt line in the script")
}

func TestRenderContinueRefusals(t *testing.T) {
	wan := continueTestSet()
	wan.Recipe = "wan22-t2v-a14b"
	noAudio := continueTestSet()
	noAudio.Components = noAudio.Components[:3]
	cfg3 := []string{"--steps", "20", "--cfg-scale", "3"}
	cases := []struct {
		name string
		set  ModelSet
		args []string
		job  func(*ContinueJob)
	}{
		{"other recipe", wan, ltxArgs, nil},
		{"cfg 3", continueTestSet(), cfg3, nil},
		{"no steps", continueTestSet(), []string{"--cfg-scale", "1"}, nil},
		{"no audio vae", noAudio, ltxArgs, nil},
		{"webm output", continueTestSet(), ltxArgs, func(j *ContinueJob) { j.OutputPath = "output/x.webm" }},
		{"overlap not 1+8k", continueTestSet(), ltxArgs, func(j *ContinueJob) { j.Overlap = 24 }},
		{"overlap not below frames", continueTestSet(), ltxArgs, func(j *ContinueJob) { j.Overlap, j.Frames = 33, 33 }},
		{"overlap over source", continueTestSet(), ltxArgs, func(j *ContinueJob) { j.SourceFrames = 17 }},
		{"start image on continue", continueTestSet(), ltxArgs, func(j *ContinueJob) { j.StartImagePath = "input/x.png" }},
		{"no tail", continueTestSet(), ltxArgs, func(j *ContinueJob) { j.TailPath = "" }},
		{"control character in a path", continueTestSet(), ltxArgs, func(j *ContinueJob) { j.TailPath = "input/a\nb.avi" }},
		{"bad utf-8 prompt", continueTestSet(), ltxArgs, func(j *ContinueJob) { j.Prompt = "a\xffb" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			job := continueJob()
			if c.job != nil {
				c.job(&job)
			}
			if _, err := RenderContinue(c.set, c.args, job); err == nil {
				t.Error("rendered; want an error")
			}
		})
	}
}

func TestSetCanContinue(t *testing.T) {
	if !SetCanContinue(continueTestSet()) {
		t.Error("the LTX-2.5 set cannot continue")
	}
	for _, recipe := range []string{"ltx23-distilled", "wan22-s2v", "minimax-h3-fl2va"} {
		s := continueTestSet()
		s.Recipe = recipe
		if SetCanContinue(s) {
			t.Errorf("%s can continue; it has not been tested", recipe)
		}
	}
	s := continueTestSet()
	s.Kind = KindSD
	if SetCanContinue(s) {
		t.Error("an image set can continue")
	}
}

// The catalog's LTX-2.5 set must render with its own flags.
func TestRenderContinueCatalogSet(t *testing.T) {
	for _, e := range Catalog() {
		if e.ID != "ltx25-distilled" {
			continue
		}
		set := continueTestSet()
		set.CatalogID = e.ID
		if _, err := RenderContinue(set, set.RunArgs(), keepJob()); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("no ltx25-distilled catalog set")
}
