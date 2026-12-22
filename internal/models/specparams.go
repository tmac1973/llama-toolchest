package models

import "strconv"

// SpecModeParam is one tunable parameter of a speculative decoding mode,
// with the recommended default the model config form applies when the
// mode is selected. The benchmark job form shows the same parameters
// with the same defaults under each mode, so the two surfaces cannot
// disagree about what a mode's settings are.
type SpecModeParam struct {
	Key     string // form key: draft_max, draft_min, draft_p_min, assist_n_max, …
	Label   string
	Default string // recommended default as entered in a form field; "" = leave llama.cpp's default
}

// SpecDraftParams returns the tunable parameters of a draft method, in
// display order. An unknown or empty mode has none.
//
// The keys are all draft_*, and the assist keys are all assist_*, so a
// caller handed one list can never mistake a key for a field it doesn't
// have. That separation is the whole reason these are two functions.
func SpecDraftParams(mode string) []SpecModeParam {
	draftMax := func(d string) SpecModeParam { return SpecModeParam{"draft_max", "Draft tokens max", d} }
	draftMin := func(d string) SpecModeParam { return SpecModeParam{"draft_min", "Draft tokens min", d} }
	pMin := func(d string) SpecModeParam { return SpecModeParam{"draft_p_min", "Draft probability min", d} }
	// Blank: llama.cpp's greedy default. Whether probabilistic drafting
	// pays depends on the temperature the model is used at, which is the
	// client's choice, so Autotune measures it rather than this table
	// guessing.
	sampling := func(d string) SpecModeParam { return SpecModeParam{"draft_sampling", "Draft sampling", d} }

	if IsHeadBasedDraftMode(mode) {
		// Deliberately blank: llama.cpp's own defaults (n-max 3, n-min 0)
		// apply, and there is no measured guidance for the heads to
		// present as a recommendation. The benchmark sweep is where good
		// values come from, not a guess in this table.
		return []SpecModeParam{draftMax(""), draftMin(""), pMin("")}
	}
	switch mode {
	case SpecDraft:
		return []SpecModeParam{draftMax("16"), draftMin("0"), pMin("0.75"), sampling("")}
	case SpecDraftMTP:
		// Two tokens: an MTP head guesses the next one or two well and
		// gets worse quickly after that. Unsloth's Qwen4 guide measured
		// 2 as the best default and 3-4 as slower; on asmodean 3 drafts
		// were no faster than none at 128K (#864). Autotune still tries
		// 1 and 3. p-min is left at llama.cpp's default — MTP heads have
		// their own acceptance logic.
		return []SpecModeParam{draftMax("2"), draftMin("0"), pMin(""), sampling("")}
	default:
		return nil
	}
}

// SpecAssistParams returns the tunable parameters of a draftless n-gram
// method, in display order. An unknown or empty mode has none, and so
// does ngram-cache, which takes no settings.
func SpecAssistParams(mode string) []SpecModeParam {
	nMax := func(d string) SpecModeParam { return SpecModeParam{"assist_n_max", "Draft tokens max", d} }
	nMin := func(d string) SpecModeParam { return SpecModeParam{"assist_n_min", "Draft tokens min", d} }
	nMatch := func(d string) SpecModeParam { return SpecModeParam{"assist_n_match", "Match length", d} }
	sizeN := func(d string) SpecModeParam { return SpecModeParam{"assist_size_n", "Lookup size", d} }
	sizeM := func(d string) SpecModeParam { return SpecModeParam{"assist_size_m", "Draft size", d} }
	minHits := func(d string) SpecModeParam { return SpecModeParam{"assist_min_hits", "Minimum hits", d} }

	switch mode {
	case SpecNgramMod:
		// ngram-mod has no m-gram size — the old table offered one, and
		// it meant nothing for this mode.
		return []SpecModeParam{nMax("64"), nMin("48"), nMatch("24")}
	case SpecNgramSimple, SpecNgramMapK, SpecNgramMapK4V:
		return []SpecModeParam{sizeN("12"), sizeM("48"), minHits("1")}
	default:
		// ngram-cache takes no settings.
		return nil
	}
}

// ApplyDraftDefaults resets the draft-method parameters to the recommended
// values for the selected draft mode. Call this only on a mode *change* —
// calling it on every save would clobber user-tuned values within an
// existing mode (the form parser already loaded them from the request
// into the config).
//
// It touches only the draft slot, and ApplyAssistDefaults only the assist
// slot: with two independent slots, one function resetting everything
// would wipe a tuned draft depth the moment the user changed the n-gram
// assist.
func (c *ModelConfig) ApplyDraftDefaults() {
	// Zero everything in the slot, then apply the mode's recommended
	// defaults from the shared table — the same one the benchmark job
	// form renders, so the two surfaces cannot disagree.
	c.DraftMax = 0
	c.DraftMin = 0
	c.DraftPMin = ""
	c.DraftSampling = ""
	for _, p := range SpecDraftParams(c.SpecType) {
		switch p.Key {
		case "draft_max":
			c.DraftMax, _ = strconv.Atoi(p.Default)
		case "draft_min":
			c.DraftMin, _ = strconv.Atoi(p.Default)
		case "draft_p_min":
			c.DraftPMin = p.Default
		case "draft_sampling":
			c.DraftSampling = p.Default
		}
	}
}

// ApplyAssistDefaults resets the n-gram assist parameters to the
// recommended values for the selected assist mode. Same rule as
// ApplyDraftDefaults: only on a mode change.
func (c *ModelConfig) ApplyAssistDefaults() {
	c.AssistNMax = 0
	c.AssistNMin = 0
	c.AssistNMatch = 0
	c.AssistSizeN = 0
	c.AssistSizeM = 0
	c.AssistMinHits = 0
	for _, p := range SpecAssistParams(c.SpecAssist) {
		switch p.Key {
		case "assist_n_max":
			c.AssistNMax, _ = strconv.Atoi(p.Default)
		case "assist_n_min":
			c.AssistNMin, _ = strconv.Atoi(p.Default)
		case "assist_n_match":
			c.AssistNMatch, _ = strconv.Atoi(p.Default)
		case "assist_size_n":
			c.AssistSizeN, _ = strconv.Atoi(p.Default)
		case "assist_size_m":
			c.AssistSizeM, _ = strconv.Atoi(p.Default)
		case "assist_min_hits":
			c.AssistMinHits, _ = strconv.Atoi(p.Default)
		}
	}
}
