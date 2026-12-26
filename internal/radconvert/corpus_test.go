package radconvert

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type corpusDoc struct{ Prompt, Source string }

func builtinDocs(t *testing.T, id string) (docs []corpusDoc) {
	t.Helper()
	_, text, ok := builtinCorpus(id)
	if !ok {
		t.Fatalf("no built-in corpus %q", id)
	}
	for line := range bytes.Lines(text) {
		var d corpusDoc
		if err := json.Unmarshal(line, &d); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		docs = append(docs, d)
	}
	return docs
}

func TestBuiltinCorpora(t *testing.T) {
	var ids []string
	for _, c := range BuiltinCorpora() {
		ids = append(ids, c.ID)
		if c.Kind != CorpusBundled || c.Name == "" || c.Lines != len(builtinDocs(t, c.ID)) || c.Bytes == 0 {
			t.Errorf("%+v", c)
		}
	}
	if !slices.Equal(ids, []string{GeneralCorpusID, ScoreCorpusID, StarterCorpusID}) {
		t.Errorf("built-in corpora = %q", ids)
	}
}

// Old calibrations name the starter corpus, and a score must be able to say
// what text they were made with.
func TestStarterCorpusStaysTheSame(t *testing.T) {
	_, text, _ := builtinCorpus(StarterCorpusID)
	sum := sha256.Sum256(text)
	if got := hex.EncodeToString(sum[:]); got != "58daf48ffd84bc78b4ceb70457e3ea643cc2d02f1fe4c5d4080c895f591e2915" {
		t.Errorf("the text of the starter corpus changed: %s", got)
	}
}

func TestBuiltinCorporaAreLargeEnough(t *testing.T) {
	// No tokenizer makes fewer tokens than one for five bytes of this mix, and
	// none makes more tokens than bytes.
	for id, wantTokens := range map[string]int{GeneralCorpusID: enoughCorpusTokens, ScoreCorpusID: 10000} {
		size, sources := 0, map[string]bool{}
		for i, d := range builtinDocs(t, id) {
			size += len(d.Prompt)
			sources[strings.Split(d.Source, "/")[0]] = true
			// WriteCalibConfig gives Radiance room for 8192 tokens, and it
			// refuses a longer document.
			if len(d.Prompt) > 8192 {
				t.Errorf("%s: document %d has %d bytes", id, i, len(d.Prompt))
			}
		}
		if size/5 < wantTokens {
			t.Errorf("%s has %d bytes; want text for %d tokens", id, size, wantTokens)
		}
		if len(sources) < 8 {
			t.Errorf("%s has only the kinds %v", id, sources)
		}
	}
}

// A score on text that the model was calibrated with is too good.
func TestScoreTextIsNotInTheGeneralCorpus(t *testing.T) {
	// Headers of commands and the keys of tool calls are shorter than this.
	const passage = 12 // words
	seen := map[string]bool{}
	for _, d := range builtinDocs(t, GeneralCorpusID) {
		words := strings.Fields(d.Prompt)
		for i := range len(words) - passage + 1 {
			seen[strings.Join(words[i:i+passage], " ")] = true
		}
	}
	for i, d := range builtinDocs(t, ScoreCorpusID) {
		words := strings.Fields(d.Prompt)
		for j := range len(words) - passage + 1 {
			if p := strings.Join(words[j:j+passage], " "); seen[p] && regexp.MustCompile(`\pL{3}.*\pL{3}.*\pL{3}`).MatchString(p) {
				t.Errorf("score document %d has a passage of the general corpus: %q", i, p)
				break
			}
		}
	}
}

func TestBuiltinCorporaHaveNoAddresses(t *testing.T) {
	email := regexp.MustCompile(`[\w.+-]+@([\w-]+\.)+[a-z]{2,}`)
	for _, id := range []string{GeneralCorpusID, ScoreCorpusID} {
		for i, d := range builtinDocs(t, id) {
			for _, m := range email.FindAllString(d.Prompt, -1) {
				if !regexp.MustCompile(`[@.]example\.(com|org|net)$`).MatchString(m) {
					t.Errorf("%s: document %d has the address %q", id, i, m)
				}
			}
		}
	}
}

func TestBuiltinCorpusFileFollowsTheProgram(t *testing.T) {
	dir := t.TempDir()
	path, name, err := ResolveCorpusPath(dir, nil, GeneralCorpusID)
	if err != nil || name == "" {
		t.Fatalf("ResolveCorpusPath = %q, %q, %v", path, name, err)
	}
	_, want, _ := builtinCorpus(GeneralCorpusID)
	// An older toolchest can leave another text of the same size.
	writeFile(t, path, strings.Repeat("x", len(want)))
	if _, _, err := ResolveCorpusPath(dir, nil, GeneralCorpusID); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
		t.Errorf("the file was not replaced: %d bytes, %v", len(got), err)
	}
}

func TestCustomAndBlendedCorpora(t *testing.T) {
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

	extra := []byte("{\"prompt\":\"Custom Rust trait prompt.\"}\n")
	for i, base := range []struct {
		id    string
		lines int
	}{
		{"", len(builtinDocs(t, GeneralCorpusID))},
		{StarterCorpusID, len(builtinDocs(t, StarterCorpusID))},
		{"c-go", 2},
	} {
		blended, err := BlendCorpora(dir, store, base.id, extra, "c-blend-"+string(rune('a'+i)), "With Rust")
		if err != nil || blended.Lines != base.lines+1 || blended.Kind != CorpusBlended {
			t.Errorf("BlendCorpora on %q = %+v, %v", base.id, blended, err)
		}
	}

	// A job that an older toolchest saved without a corpus used the starter.
	for _, id := range []string{"", StarterCorpusID} {
		if p, name, err := ResolveCorpusPath(dir, store, id); err != nil || !strings.HasSuffix(p, "/starter.jsonl") || name == "" {
			t.Errorf("ResolveCorpusPath(%q) = %q, %q, %v", id, p, name, err)
		}
	}
}
