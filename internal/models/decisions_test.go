package models

import (
	"strings"
	"testing"
)

func TestCuratedDecisionModelsComplete(t *testing.T) {
	repos := map[string]bool{}
	withProjector, without := 0, 0
	for _, p := range CuratedDecisionModels() {
		if p.Name == "" || p.Repo == "" || p.Filename == "" || p.DecisionType == "" || p.SizeMB <= 0 ||
			p.MinBuild <= 0 || p.VRAMMiB <= 0 || p.Reads == "" || p.License == "" || p.Desc == "" {
			t.Errorf("curated %q has an empty field: %+v", p.Name, p)
		}
		for _, f := range p.Files() {
			if !strings.HasSuffix(strings.ToLower(f), ".gguf") {
				t.Errorf("curated %s: filename %q is not a GGUF file", p.Name, f)
			}
		}
		// The projector is told from the model by its name, both when it
		// lands and when the folder is scanned.
		if IsMMProjFile(p.Filename) || (p.MmprojFilename != "" && !IsMMProjFile(p.MmprojFilename)) {
			t.Errorf("curated %s: %q and %q are not a model and a projector by name", p.Name, p.Filename, p.MmprojFilename)
		}
		// A model that reads images or audio reads them through its projector.
		if (p.MmprojFilename != "") != (p.Reads != "text") {
			t.Errorf("curated %s: reads %q with projector %q", p.Name, p.Reads, p.MmprojFilename)
		}
		if p.MmprojFilename != "" {
			withProjector++
		} else {
			without++
		}
		if repos[p.Repo] {
			t.Errorf("curated repo %s is listed twice", p.Repo)
		}
		repos[p.Repo] = true
		// A download is classified by its name until the file is read:
		// a decision model is of the chat kind.
		if KindFromName(p.Repo) != KindChat || KindFromName(p.Filename) != KindChat {
			t.Errorf("curated %s: %q looks like an embedding or reranking model by name", p.Name, p.Repo)
		}
	}
	if withProjector == 0 || without == 0 {
		t.Errorf("want models with and without a projector, got %d and %d", withProjector, without)
	}
}

func TestDecisionPresetFiles(t *testing.T) {
	if got := (DecisionModelPreset{Filename: "a.gguf"}).Files(); len(got) != 1 || got[0] != "a.gguf" {
		t.Errorf("no projector: %v", got)
	}
	got := DecisionModelPreset{Filename: "a.gguf", MmprojFilename: "mmproj-a.gguf"}.Files()
	if len(got) != 2 || got[0] != "a.gguf" || got[1] != "mmproj-a.gguf" {
		t.Errorf("with projector: %v", got)
	}
}

func TestDecisionPresetVRAMLabel(t *testing.T) {
	if got := (DecisionModelPreset{VRAMMiB: 2889}).VRAMLabel(); got != "2.8 GiB" {
		t.Errorf("got %q", got)
	}
}

// A decision model that reads its whole request in one micro-batch starts
// with room for an image; every other model starts with llama.cpp's
// defaults.
func TestDefaultConfigForOneBatchDecision(t *testing.T) {
	for _, c := range []struct {
		decision string
		want     int
	}{
		{"clef", OneBatchDecisionUBatch},
		{"lfm3-d1-omni", OneBatchDecisionUBatch},
		{"nvidia-nemotron-decision", 0},
		{"pplx-decider", 0},
		{"", 0},
	} {
		cfg := DefaultConfigFor(&Model{DecisionType: c.decision})
		if cfg.UBatchSize != c.want || cfg.BatchSize != c.want {
			t.Errorf("%q: batch %d, micro-batch %d; want %d", c.decision, cfg.BatchSize, cfg.UBatchSize, c.want)
		}
		if err := cfg.ValidateBatchSizes(); err != nil {
			t.Errorf("%q: %v", c.decision, err)
		}
	}
	// Every curated one-batch model gets it.
	for _, p := range CuratedDecisionModels() {
		m := &Model{DecisionType: p.DecisionType}
		if m.ReadsInOneBatch() != (p.DecisionType == "clef" || p.DecisionType == "lfm3-d1" || p.DecisionType == "lfm3-d1-omni") {
			t.Errorf("%s: ReadsInOneBatch %v", p.Name, m.ReadsInOneBatch())
		}
	}
	if DefaultConfigFor(nil).UBatchSize != 0 {
		t.Error("nil model")
	}
}

// A new one-batch decision model is registered with that config, and a
// recommendation may still seed it, as it may any untouched config.
func TestRegistryAddOneBatchDecision(t *testing.T) {
	r := NewRegistry(t.TempDir(), t.TempDir())
	m := &Model{ID: "clef", ModelID: "ggml-org/Clef-Flash-GGUF", DecisionType: "clef"}
	if err := r.Add(m); err != nil {
		t.Fatal(err)
	}
	cfg, err := r.GetConfig("clef")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UBatchSize != OneBatchDecisionUBatch || cfg.BatchSize != OneBatchDecisionUBatch {
		t.Errorf("registered with batch %d, micro-batch %d", cfg.BatchSize, cfg.UBatchSize)
	}
	seeded, err := r.SeedConfig("clef", DefaultConfigFor(m), SeedNote{})
	if err != nil || !seeded {
		t.Errorf("SeedConfig on the start config: %v, %v", seeded, err)
	}
}
