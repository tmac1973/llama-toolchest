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
			p.MinBuild <= 0 || p.Reads == "" || p.License == "" || p.Desc == "" {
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
