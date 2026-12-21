package models

import (
	"fmt"
	"strings"
)

// Speculative decoding has two independent slots. llama.cpp accepts a
// comma-separated --spec-type list and its docs sanction exactly one
// shape of combination:
//
//	An implementation with draft model can be mixed with an
//	implementation without draft model.
//
// So SpecType holds the draft method and SpecAssist the draftless one,
// each with its own draft-length flags. Two draft methods in one list
// crash llama-server at startup (upstream issue #27897), which the two
// separate lists below make unreachable rather than something to
// validate against.
//
// Ordering inside the list is not exposed because it does not exist:
// common_speculative_init turns the names into a bitmask and walks a
// fixed priority order, so "draft-mtp,ngram-mod" and "ngram-mod,draft-mtp"
// behave identically.

// The speculative decoding mode names. Model configs store them, and
// the templates and JS compare against the same strings, so the values
// must never change. SpecDraft is the stored name for llama.cpp's
// "draft-simple" (see draftModes); the others are llama.cpp's own.
const (
	SpecDraft       = "draft"
	SpecDraftMTP    = "draft-mtp"
	SpecDraftEagle3 = "draft-eagle3"
	SpecDraftDFlash = "draft-dflash"
	SpecDraftDSpark = "draft-dspark"

	SpecNgramMod    = "ngram-mod"
	SpecNgramSimple = "ngram-simple"
	SpecNgramCache  = "ngram-cache"
	SpecNgramMapK   = "ngram-map-k"
	SpecNgramMapK4V = "ngram-map-k4v"
)

// isDFlashLike reports whether the mode loads a DFlash-family drafter:
// DFlash itself or DSpark, which is a DFlash file with a Markov head.
func isDFlashLike(mode string) bool { return mode == SpecDraftDFlash || mode == SpecDraftDSpark }

// SpecMode is one speculative decoding mode and the label every surface
// shows for it. Sharing the labels is what stops the model config form,
// the benchmark job form and the sweep choices from drifting apart.
//
// There is deliberately no entry for "no mode selected": it reads
// differently in each place ("Disabled" in the draft picker, "None" in
// the assist picker, "Off (no speculative decoding)" in the sweep
// choices), so each surface writes its own.
type SpecMode struct {
	Name  string
	Label string
}

// draftModes are the modes that speculate with a drafter — a smaller
// model of the same family, or a trained head loaded through
// --model-draft, or one baked into the main GGUF. At most one can run.
//
// "draft" is the internal name for llama.cpp's "draft-simple"; the
// rename happened after configs were already saved with the old value,
// so the config keeps it and specDecodingParams translates on the way
// out.
var draftModes = []SpecMode{
	{SpecDraft, "Draft Model"},
	{SpecDraftMTP, "MTP (self-speculation)"},
	{SpecDraftEagle3, "EAGLE-3"},
	{SpecDraftDFlash, "DFlash / DFlash2 / LiliCorr"},
	{SpecDraftDSpark, "DSpark"},
}

// assistModes are the draftless n-gram methods. They propose tokens by
// matching text already in the prompt and the generation so far, so they
// load no extra file and cost no extra memory.
var assistModes = []SpecMode{
	{SpecNgramMod, "N-gram Mod"},
	{SpecNgramSimple, "N-gram Simple"},
	{SpecNgramCache, "N-gram Cache"},
	{SpecNgramMapK, "N-gram Map-K"},
	{SpecNgramMapK4V, "N-gram Map-K4V"},
}

// headBasedDraftModes are the draft methods whose --model-draft target is
// a converted head rather than a smaller model of the same family. It
// matters for the draft-model picker: a head matches neither the
// architecture nor the size filter that makes the picker safe for
// "draft".
var headBasedDraftModes = map[string]bool{
	SpecDraftEagle3: true,
	SpecDraftDFlash: true,
	SpecDraftDSpark: true,
}

// DraftModes returns the draft methods in display order.
func DraftModes() []SpecMode { return draftModes }

// AssistModes returns the draftless n-gram methods in display order.
func AssistModes() []SpecMode { return assistModes }

// IsDraftMode reports whether name is a draft method, so belongs in
// ModelConfig.SpecType.
func IsDraftMode(name string) bool { return specModeIn(draftModes, name) }

// IsAssistMode reports whether name is a draftless n-gram method, so
// belongs in ModelConfig.SpecAssist.
func IsAssistMode(name string) bool { return specModeIn(assistModes, name) }

// IsHeadBasedDraftMode reports whether the mode loads a converted head
// through --model-draft.
func IsHeadBasedDraftMode(name string) bool { return headBasedDraftModes[name] }

// headModes maps the kind of head a file's metadata says it is (see
// GGUFMeta.DraftHeadKind) onto the draft method that loads it. DFlash2
// and LiliCorr go to draft-dflash: llama.cpp runs every DFlash variant
// under it, recognised from the head's file. Their own names,
// draft-dflash2 and draft-lilicorr, exist only from v1.1.0
// (ggml-org/llama.cpp#32016), so draft-dflash works on more builds.
var headModes = map[string]string{
	"eagle3":   SpecDraftEagle3,
	"dflash":   SpecDraftDFlash,
	"dflash2":  SpecDraftDFlash,
	"lilicorr": SpecDraftDFlash,
	"dspark":   SpecDraftDSpark,
}

// DraftHeadMode returns the draft method that loads a head of the given
// kind, or "" for a file that is not a head.
func DraftHeadMode(kind string) string { return headModes[kind] }

// headMarkers are the words a converted draft head carries in its name,
// by method. Publishers name these files after the method that made
// them ("…-EAGLE3-GGUF", "…-DFlash.gguf"). They are the fallback for a
// file whose metadata has not been read for its head kind.
var headMarkers = map[string][]string{
	SpecDraftEagle3: {"eagle3", "eagle-3", "eagle"},
	SpecDraftDFlash: {"dflash", "d-flash", "lilicorr", "lili-corr"},
	SpecDraftDSpark: {"dspark", "d-spark"},
}

// HeadsForMode keeps the candidates that are a head for this method. A
// file whose metadata names its kind is matched on that, which is what
// llama.cpp itself goes by: a DSpark head is a DFlash file with a Markov
// head, whatever it is called. Otherwise the name has to say so. Treating
// every installed model as a head for every method is how an ordinary
// chat model came to be measured as an EAGLE3 head, and proposed by
// Autoconfigure as a DSpark drafter.
func HeadsForMode(mode string, cands []DraftCandidate) []DraftCandidate {
	markers := headMarkers[mode]
	if len(markers) == 0 {
		return nil
	}
	var out []DraftCandidate
	for _, c := range cands {
		if c.DraftHead != "" {
			if headModes[c.DraftHead] == mode {
				out = append(out, c)
			}
			continue
		}
		name := strings.ToLower(c.ID + " " + c.Filename)
		for _, m := range markers {
			if strings.Contains(name, m) {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

// HeadsMadeFor keeps the heads whose name carries the name of m, the
// model they would draft for. A converted head is trained on one model's
// hidden states, and publishers name it after that model ("MiniCPM-V-4.7-
// 35B-A3B-DSpark-gguf"). Its shape does not tell the models apart: the
// MiniCPM-V-4.7-35B-A3B head has the same size and layers as Qwen3.6-35B-
// A3B, which that model is built on, and Autotune measured it as a
// drafter for Qwen3.6, where it failed to load.
func HeadsMadeFor(m *Model, heads []DraftCandidate) []DraftCandidate {
	names := modelNames(m)
	var out []DraftCandidate
	for _, c := range heads {
		name := nameKey(c.ID + " " + c.Filename)
		for _, n := range names {
			if strings.Contains(name, n) {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

// modelNames are the names a head made for m may carry, as nameKey
// writes them: the upstream model's repository name, the GGUF
// repository's name without its "-GGUF", and the weights file's name
// without its quant ("Qwen3.6-35B-A3B" from "Qwen3.6-35B-A3B-UD-IQ4_NL
// .gguf", where the repository is "Qwen3.6-35B-A3B-MTP-GGUF").
func modelNames(m *Model) []string {
	if m == nil {
		return nil
	}
	repoBase := func(repo string) string {
		if i := strings.LastIndexByte(repo, '/'); i >= 0 {
			repo = repo[i+1:]
		}
		return repo
	}
	file := nameKey(strings.TrimSuffix(strings.TrimSuffix(m.Filename, ".gguf"), ".GGUF"))
	file = strings.TrimSuffix(file, nameKey(ParseQuant(m.Filename)))
	var out []string
	for _, n := range []string{
		nameKey(repoBase(m.BaseModelRepo)),
		strings.TrimSuffix(nameKey(repoBase(m.ModelID)), "gguf"),
		file,
	} {
		// A name this short would match the heads of unrelated models.
		if len(n) >= 6 {
			out = append(out, n)
		}
	}
	return out
}

// nameKey lowercases s and keeps only its letters and digits, so names
// written with different separators compare equal ("MiniCPM-V-4.7" and
// "MiniCPM-V-4_7").
func nameKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// UsesDraftFile reports whether the mode loads a separate file through
// --model-draft: a smaller draft model ("draft") or a converted head.
// MTP's draft layers live in the main GGUF, and the n-gram assists load
// nothing.
func UsesDraftFile(name string) bool { return name == SpecDraft || IsHeadBasedDraftMode(name) }

// SpecModeLabel returns the display label for a mode, or the raw name for
// one this build doesn't know — a config written by a newer build should
// render as something rather than as an empty cell.
func SpecModeLabel(name string) string {
	for _, m := range draftModes {
		if m.Name == name {
			return m.Label
		}
	}
	for _, m := range assistModes {
		if m.Name == name {
			return m.Label
		}
	}
	return name
}

func specModeIn(modes []SpecMode, name string) bool {
	for _, m := range modes {
		if m.Name == name {
			return true
		}
	}
	return false
}

// NormalizeSpec moves a draftless mode found in SpecType into SpecAssist,
// carrying its parameters onto the assist fields.
//
// Before the two slots existed, SpecType held whichever single mode was
// selected and DraftMax/DraftMin/NgramSizeN/NgramSizeM changed meaning
// depending on which one it was. Saved model configs, stored benchmark
// jobs and completed run records all still carry that shape, so every
// read path runs this: the launch path (specDecodingParams), the
// benchmark override merge, and the one-shot registry backfill.
//
// It is idempotent, and does nothing when SpecType is empty or already a
// draft method.
func NormalizeSpec(c *ModelConfig) {
	if c == nil || !IsAssistMode(c.SpecType) {
		return
	}
	mode := c.SpecType
	c.SpecType = ""
	c.SpecAssist = mode

	// ngram-mod's lengths are n-max/n-min, and the field the form
	// labelled "N-gram size N" was always its match length — the value
	// specDecodingParams never emitted. The other four use size-n/size-m
	// and have no match length.
	c.AssistNMax, c.AssistNMin = c.DraftMax, c.DraftMin
	if mode == SpecNgramMod {
		// ngram-mod has no m-gram size, so NgramSizeM is dropped rather
		// than migrated: the form offered it, but the mode has no such
		// parameter.
		c.AssistNMatch = c.NgramSizeN
	} else {
		c.AssistSizeN, c.AssistSizeM = c.NgramSizeN, c.NgramSizeM
	}

	c.DraftMax, c.DraftMin = 0, 0
	c.NgramSizeN, c.NgramSizeM = 0, 0
	// DraftPMin is left alone: it is a draft-method knob, and a draftless
	// config that carries one was never emitting it anyway.
	c.DraftPMin = ""
}

// EffectiveSpecType returns the comma-separated --spec-type value this
// config launches with, or "" when speculative decoding is off.
//
// The config form shows it verbatim so the list a user has built is
// visible without reading the whole flag line, and so a launch failure
// can be quoted straight off the form.
func (c *ModelConfig) EffectiveSpecType() string {
	// The spec-type value is spelled the same in every build.
	for _, p := range specDecodingParams(c, Target{}) {
		if p.Name == "spec-type" {
			return p.Value
		}
	}
	return ""
}

// ValidateSpec rejects a mode name in the wrong slot. The two-picker form
// cannot produce one, but a hand-edited registry or a crafted POST can,
// and llama-server treats an unknown --spec-type name as a fatal startup
// error whose message a user would not connect back to this form.
func (c *ModelConfig) ValidateSpec() error {
	if c.SpecType != "" && !IsDraftMode(c.SpecType) {
		if IsAssistMode(c.SpecType) {
			return fmt.Errorf("%q is an n-gram method — it belongs in the n-gram assist, not the draft method", c.SpecType)
		}
		return fmt.Errorf("%q is not a draft method", c.SpecType)
	}
	if c.SpecAssist != "" && !IsAssistMode(c.SpecAssist) {
		if IsDraftMode(c.SpecAssist) {
			return fmt.Errorf("%q is a draft method — it belongs in the draft method, not the n-gram assist", c.SpecAssist)
		}
		return fmt.Errorf("%q is not an n-gram method", c.SpecAssist)
	}
	return nil
}
