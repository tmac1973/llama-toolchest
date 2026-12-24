package radconvert

import (
	"strings"
	"testing"
)

func TestStarterAndCustomAndBlendedCorpora(t *testing.T) {
	starter := StarterCorpusEntry()
	if starter.Lines < 16 || starter.Bytes <= 0 {
		t.Fatalf("unexpected starter corpus: %+v", starter)
	}

	dir := t.TempDir()
	store := LoadStore(dir)

	if _, err := ValidateCorpusJSONL(strings.NewReader(`{"not_prompt":"hi"}`)); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Errorf("missing prompt err = %v", err)
	}
	if _, err := ValidateCorpusJSONL(strings.NewReader("{\"prompt\":\"ok\"}\n{bad json\n")); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("bad json err = %v", err)
	}

	custom, err := SaveCustomCorpus(dir, store, "c-go", "Go prompts", CorpusCustom, []byte("{\"prompt\":\"Write a Go HTTP server.\"}\n{\"prompt\":\"Explain Go channels.\"}\n"))
	if err != nil || custom.Lines != 2 {
		t.Fatalf("SaveCustomCorpus = %+v, %v", custom, err)
	}

	blended, err := BlendCorpora(dir, store, StarterCorpusID, []byte("{\"prompt\":\"Custom Rust trait prompt.\"}\n"), "c-blend", "Starter + Rust")
	if err != nil || blended.Lines != starter.Lines+1 || blended.Kind != CorpusBlended {
		t.Fatalf("BlendCorpora = %+v, %v", blended, err)
	}

	p, name, err := ResolveCorpusPath(dir, store, StarterCorpusID)
	if err != nil || p == "" || name == "" {
		t.Fatalf("ResolveCorpusPath starter = %q, %q, %v", p, name, err)
	}
}
