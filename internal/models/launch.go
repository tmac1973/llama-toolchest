package models

// Target is the llama-server build that launch options are written for.
//
// Most options mean the same thing in every build, but a few have been
// renamed or removed upstream, and llama-server does not skip an option it
// does not know. The router reads every model's section of the preset
// file when it starts and stops at the first unknown option, so one model
// with an option its build lacks leaves every model unable to load. The
// options that depend on the build are written only in the spelling that
// build accepts.
type Target struct {
	// Backend is the build's backend ("cuda", "rocm", ...). It selects
	// the device names in a GPU restriction; "" writes the padded
	// tensor split instead.
	Backend string
	// Version is the build's place in llama.cpp's history: the master
	// commit count, which is the N of its bN release tag. 0 means
	// unknown, and is written for as the newest llama.cpp, since a build
	// made today is the likeliest one to be running.
	Version int
	// GPUMiB is each GPU's total memory, by index. It lets a config that
	// keeps experts in system memory be given a split balanced by size
	// (MoESplitConfig); without it llama.cpp's own split by count is used.
	GPUMiB []int
	// WholeGPUMiB is GPUMiB with the reservations auto-evict may take back
	// given to the model (CardRoom.Whole); nil when it may take none.
	WholeGPUMiB []int
	// NgramCacheDir is where models using the N-gram Cache method keep
	// what they learned between loads (lookup-cache-dynamic), one file per
	// model. Set only for the user's preset: a benchmark preset leaves it
	// "", so measurements start from an empty cache and do not add their
	// prompts to it.
	NgramCacheDir string
}

// Room is t's CardRoom.
func (t Target) Room() CardRoom { return CardRoom{Shared: t.GPUMiB, Whole: t.WholeGPUMiB} }

// Where the options below changed upstream, as the first release tag
// with each change. Checked against llama.cpp's own history.
const (
	// versionNoDraftContext is b9109 (#22838, parallel drafting), which
	// removed --ctx-size-draft. A draft context has had the size of the
	// model's own context since.
	versionNoDraftContext = 9109
	// versionLoadMode is b10105 (#20834), which added --load-mode and
	// turned --direct-io, --mmap and --mlock into deprecated aliases of
	// it.
	versionLoadMode = 10105
	// versionNoDirectIO is b10875 (#28334), which removed those aliases.
	// From here --load-mode dio is the only way to ask for Direct I/O,
	// and a preset with "direct-io" stops the router at startup.
	versionNoDirectIO = 10875
	// versionLazyRead is b10653 (#27794), which added
	// --tensor-read-lazy for on-demand reading of per-layer embeddings.
	versionLazyRead = 10653
	// versionLazyMode is b10700 (#27969), which renamed
	// --tensor-read-lazy to --lazy-mode and kept no alias.
	versionLazyMode = 10700
	// versionImageCap is b13013 (#33377): mtmd reserves its largest
	// encoder graph at warmup, and most vision projectors cap an image
	// below what the model takes; --image-max-tokens raises the cap.
	versionImageCap = 13013
	// versionReasoningPreserve is b9837 (#25105), which added
	// --reasoning-preserve / --no-reasoning-preserve.
	versionReasoningPreserve = 9837
	// versionReasoningPreservedByDefault is b10763 (#28174), from which
	// llama.cpp keeps earlier reasoning when the option is not set.
	versionReasoningPreservedByDefault = 10763
	// versionContextPerSlot is b10662 (#24124), which added
	// --kv-unified-per-slot.
	versionContextPerSlot = 10662
	// versionMoECache is b11507 (#30112). --moe-cache-mib arrived at
	// b11480 (#29887) caching on one GPU only; from b11507 it is split
	// over the GPUs that hold the cached layers, which is what the memory
	// estimate assumes, so it is written from there.
	versionMoECache = 11507
	// versionGDNReplay is b12676 (#31669), from which hybrid models
	// replay accepted draft tokens instead of keeping a recurrent state
	// copy per draft token; see draftRecurrentGiB.
	versionGDNReplay = 12676
	// versionTTSOptions is b12260 (#31982), from which llama-server
	// takes --tts-voice and --tts-lang as a speech model's defaults.
	versionTTSOptions = 12260
	// versionUIAgent is b12724 (#33004), which added --ui-agent: agent
	// mode in the built-in Llama Chat without server tools.
	versionUIAgent = 12724
	// versionUIAgentIgnored is b13110 (#34107), from which llama-server
	// ignores --ui-agent: Llama Chat offers the browser's tools and MCP
	// servers on any llama-server, once Enable MCP is on in its settings
	// (b13226, #34475).
	versionUIAgentIgnored = 13110
	// versionMoECacheCPUShare is b12191 (#30966), which added
	// --moe-cache-cpu-share.
	versionMoECacheCPUShare = 12191
	// versionDraftSampling is b11368 (#27694), which added
	// --spec-draft-sampling.
	versionDraftSampling = 11368
	// versionDraftUBatch is b11630 (#30459), which added
	// --spec-draft-n-ubatch.
	versionDraftUBatch = 11630
	// versionNgramCacheSave is b11758 (#22055): from it llama-server
	// writes --lookup-cache-dynamic when the model is unloaded. Before, a
	// path that did not exist stopped the load, and the file was never
	// written.
	versionNgramCacheSave = 11758
	// versionRouterMemory is b11930 (#21231), which added
	// --models-memory-margin to the router.
	versionRouterMemory = 11930
	// versionF8KVCache is b12274 (#28392), which added the f8_e4m3 KV
	// cache type. An older llama-server refuses to start with it.
	versionF8KVCache = 12274
)

// newest reports whether the target is to be written for as current
// llama.cpp: a build at or past v, or one whose version is unknown.
func (t Target) newest(v int) bool { return t.Version == 0 || t.Version >= v }

// draftContextOption reports whether the build takes --ctx-size-draft.
// Only builds known to predate its removal do; an unknown build is
// taken to be current.
func (t Target) draftContextOption() bool {
	return t.Version > 0 && t.Version < versionNoDraftContext
}

// directIOParam returns the option, with its value, that loads the model
// with Direct I/O: --load-mode dio from b10105, --direct-io before it.
// Builds between b10105 and versionNoDirectIO accept both, so the new
// spelling is written wherever it exists.
func (t Target) directIOParam() specParam {
	if t.newest(versionLoadMode) {
		return specParam{"load-mode", "dio"}
	}
	return specParam{"direct-io", "true"}
}

// DirectIOFlags returns directIOParam as command-line flags, for the
// tools that take flags rather than a preset (llama-perplexity).
func (t Target) DirectIOFlags() []string {
	p := t.directIOParam()
	if p.Name == "direct-io" {
		return []string{"--direct-io"}
	}
	return []string{"--" + p.Name, p.Value}
}

// contextPerSlotOption reports whether the build takes
// --kv-unified-per-slot.
func (t Target) contextPerSlotOption() bool { return t.newest(versionContextPerSlot) }

// moeCacheOption reports whether the build takes --moe-cache-mib.
func (t Target) moeCacheOption() bool { return t.newest(versionMoECache) }

// moeCacheCPUShareOption reports whether the build takes
// --moe-cache-cpu-share.
func (t Target) moeCacheCPUShareOption() bool { return t.newest(versionMoECacheCPUShare) }

// DraftSamplingOption reports whether the build takes
// --spec-draft-sampling.
func (t Target) DraftSamplingOption() bool { return t.newest(versionDraftSampling) }

// DraftUBatchOption reports whether the build takes --spec-draft-n-ubatch.
func (t Target) DraftUBatchOption() bool { return t.newest(versionDraftUBatch) }

// F8KVCacheOption reports whether the build takes the f8_e4m3 KV cache
// type.
func (t Target) F8KVCacheOption() bool { return t.newest(versionF8KVCache) }

// kvCacheType is the cache type to write for q: q itself, or "" (f16,
// llama.cpp's default) for f8_e4m3 on a build too old for it.
func (t Target) kvCacheType(q string) string {
	if q == KVCacheF8 && !t.F8KVCacheOption() {
		return ""
	}
	return q
}

// NgramCacheFileOption reports whether the build keeps the N-gram Cache
// method's learned n-grams in a file between loads.
func (t Target) NgramCacheFileOption() bool { return t.newest(versionNgramCacheSave) }

// RouterMemoryOption reports whether the build's router takes
// --models-memory-margin.
func (t Target) RouterMemoryOption() bool { return t.newest(versionRouterMemory) }

// MoECacheOption is moeCacheOption for the config form and Autotune.
func (t Target) MoECacheOption() bool { return t.moeCacheOption() }

// MoECacheCPUShareOption is moeCacheCPUShareOption for the config form.
func (t Target) MoECacheCPUShareOption() bool { return t.moeCacheCPUShareOption() }

// ContextPerSlotOption is contextPerSlotOption for the config form.
func (t Target) ContextPerSlotOption() bool { return t.contextPerSlotOption() }

// TTSOptions reports whether the build's llama-server takes --tts-voice
// and --tts-lang. Older builds have them only for llama-tts, and an
// option the server does not know stops the router.
func (t Target) TTSOptions() bool { return t.newest(versionTTSOptions) }

// ttsParams returns the speech defaults to write: --tts-voice and
// --tts-lang when set and the build takes them.
func ttsParams(c *ModelConfig, t Target) []specParam {
	if !t.TTSOptions() {
		return nil
	}
	var out []specParam
	if c.TTSVoice != "" {
		out = append(out, specParam{"tts-voice", c.TTSVoice})
	}
	if c.TTSLang != "" {
		out = append(out, specParam{"tts-lang", c.TTSLang})
	}
	return out
}

// UIAgentOption reports whether --ui-agent does something on the build.
// An older build would refuse to start with it, and a newer one ignores
// it with a warning (UIAgentIgnored).
func (t Target) UIAgentOption() bool { return t.newest(versionUIAgent) && !t.UIAgentIgnored() }

// UIAgentIgnored reports whether the build ignores --ui-agent, because
// Llama Chat no longer needs it. A build of unknown version counts as
// current, as in newest.
func (t Target) UIAgentIgnored() bool { return t.newest(versionUIAgentIgnored) }

// ReasoningPreserveOption reports whether the build takes
// --reasoning-preserve. An older build gets nothing: an option it does
// not know stops the router.
func (t Target) ReasoningPreserveOption() bool { return t.newest(versionReasoningPreserve) }

// ImageMaxTokensOption reports whether the build caps images by default,
// so the image token limit means something (b13013).
func (t Target) ImageMaxTokensOption() bool { return t.newest(versionImageCap) }

// imageMaxTokens is the --image-max-tokens value to pass: the config's
// limit when the build uses it and the loaded projector reads images,
// else 0.
func (t Target) imageMaxTokens(c *ModelConfig) int {
	if c.ImageMaxTokens <= 0 || !t.ImageMaxTokensOption() || !ProjectorLoaded(c) {
		return 0
	}
	if !ReadProjectorCaps(c.MmprojPath).Vision {
		return 0
	}
	return c.ImageMaxTokens
}

// ReasoningPreservedByDefault reports whether the build keeps earlier
// reasoning in the conversation when --reasoning-preserve is not set.
func (t Target) ReasoningPreservedByDefault() bool {
	return t.newest(versionReasoningPreservedByDefault)
}

// reasoningPreserveValue returns the value to write for the config's
// ReasoningPreserve, or "" when nothing is written.
func (t Target) reasoningPreserveValue(c *ModelConfig) string {
	if !t.ReasoningPreserveOption() {
		return ""
	}
	switch c.ReasoningPreserve {
	case "on":
		return "true"
	case "off":
		return "false"
	}
	return ""
}

// lazyReadOption returns the name of the option that sets on-demand
// reading of per-layer embeddings, or "" when the build has none.
func (t Target) lazyReadOption() string {
	switch {
	case t.newest(versionLazyMode):
		return "lazy-mode"
	case t.Version >= versionLazyRead:
		return "tensor-read-lazy"
	default:
		return ""
	}
}
