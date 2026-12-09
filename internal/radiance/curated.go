package radiance

import "slices"

// Curated is a known-good model entry: the Hugging Face repo and file to
// download, and the keys to serve it with, copied from upstream's own
// configs. Kept by hand; nothing is scraped from upstream's README.
type Curated struct {
	ID    string
	Title string
	// Repo is the Hugging Face repo, "StillDeadcode/inkling-2-mini-iq4r-v4".
	Repo string
	// Files are the files to download from it, relative to the repo.
	Files []string
	// WholeRepo downloads every file (a checkpoint folder) instead.
	WholeRepo bool
	// SizeGiB is the download size, shown before a download.
	SizeGiB float64
	// MinVRAMGiB is about what one GPU needs to serve it as given; a
	// curated model with Entry.TP above 1 needs it on each of that many GPUs.
	MinVRAMGiB int
	// MinImage is the oldest Radiance release that loads the model,
	// "2.5.0"; empty when every supported release does.
	MinImage string
	// Entry is the model entry it adds; Entry.File is
	// "<Owner>--<repo>/<file>", where downloads put it.
	Entry ModelEntry
	// InstanceYAML is top-level YAML the model needs in its instance's
	// config, such as a longer scheduler.load-timeout. WriteConfig merges
	// it over the defaults, under the instance's own YAML.
	InstanceYAML string
	// Kernels is server.kernels, the kernel libraries in the order
	// Radiance picks from; empty leaves Radiance's own order. The instance
	// YAML cannot set server, so WriteConfig writes it.
	Kernels string
	// Source says where the keys come from.
	Source string
}

// upstreamSource is the radiance commit the curated model keys were copied
// from: deploy/compose/tp1.radiance.yaml and the model cards.
const upstreamSource = "radiance fe12b49 (2026-11-29): deploy/compose/tp1.radiance.yaml and the model card"

// qwen4Source is where the Qwen4-35B-A3B curated model's keys come from: the
// release that added the model, and the serve block of its model card.
const qwen4Source = "radiance e96d7d3 (2.5.0, 2026-12-04) and the model card's serve block"

// flashNextSource is where the Qwen3.8-Flash-Next entries' keys come
// from. The entries have not changed upstream since before 2.4.1, so no
// MinImage.
const flashNextSource = "radiance d6be929 (2.7.0, 2026-12-08)"

// glmSource is where the GLM-5.3-Flash entry's keys come from. Its
// entry has not changed upstream since it was added for 2.3.0.
const glmSource = "radiance d6be929 (2.7.0, 2026-12-08): deploy/compose/tp4.radiance.yaml"

// curatedModels are the built-in entries. File names and sizes were checked
// against the Hugging Face file lists on 2026-11-29 (Qwen4-35B-A3B on
// 2026-12-04, Qwen3.8-Flash-Next on 2026-12-08, GLM-5.3-Flash on
// 2026-12-09).
var curatedModels = []Curated{
	{
		ID: "inkling-2-mini", Title: "Inkling 2 Mini (IQ4R-V4, DFlash2 drafter, vision)",
		Repo: "StillDeadcode/inkling-2-mini-iq4r-v4", Files: []string{"inkling-2-mini-iq4r-v4.rad"},
		SizeGiB: 14.4, MinVRAMGiB: 20,
		Entry: ModelEntry{
			Name: "inkling-2-mini", File: "StillDeadcode--inkling-2-mini-iq4r-v4/inkling-2-mini-iq4r-v4.rad",
			TP: 1, MaxModelLen: 65536,
			ExtraYAML: "kv-cache-dtype: i8\nnum-speculative-tokens: 7\ndraft-window: adaptive\n",
		},
		Source: upstreamSource,
	},
	{
		ID: "qwen3.8-27b", Title: "Qwen3.8-27B (IQ4R-L-V4, vision)",
		Repo: "StillDeadcode/qwen3.8-27b-iqr-v4", Files: []string{"qwen3.8-27b-iq4r-l-v4.rad"},
		SizeGiB: 17.4, MinVRAMGiB: 28,
		Entry: ModelEntry{
			Name: "qwen3.8-27b", File: "StillDeadcode--qwen3.8-27b-iqr-v4/qwen3.8-27b-iq4r-l-v4.rad",
			TP: 1, MaxModelLen: 200000,
			ExtraYAML: "kv-cache-dtype: i8\nmax-num-seqs: 8\n",
		},
		Source: upstreamSource,
	},
	{
		ID: "qwen4-35b-a3b", Title: "Qwen4-35B-A3B (IQ8R, DFlash2 drafter, vision, two GPUs)",
		Repo: "StillDeadcode/qwen4-35b-a3b-iq8r-rtn", Files: []string{"qwen4-35b-a3b-iq8r-df2.rad"},
		SizeGiB: 54.2, MinVRAMGiB: 30, MinImage: "2.5.0",
		Entry: ModelEntry{
			Name: "qwen4-35b-a3b", File: "StillDeadcode--qwen4-35b-a3b-iq8r-rtn/qwen4-35b-a3b-iq8r-df2.rad",
			TP: 2, MaxModelLen: 200000,
			ExtraYAML: "kv-cache-dtype: i8\nmax-num-seqs: 16\ncheckpoint-slots: 32\n",
		},
		Source: qwen4Source,
	},
	{
		ID: "qwen3.8-flash-next", Title: "Qwen3.8-Flash-Next (IQR-V4, MTP drafter, vision, one GPU, 42 GiB host pool)",
		Repo: "StillDeadcode/qwen3.8-next-flash-iqr-v4", Files: []string{"qwen3.8-next-flash-iqr-v4.rad"},
		SizeGiB: 113.3, MinVRAMGiB: 32,
		Entry: ModelEntry{
			Name: "qwen3.8-flash-next", File: "StillDeadcode--qwen3.8-next-flash-iqr-v4/qwen3.8-next-flash-iqr-v4.rad",
			TP: 1, MaxModelLen: 200000,
			ExtraYAML: "max-num-seqs: 4\nplacement: expert_tiered\nhost-pool-mib: 43000\nkv-cache-dtype: i8\nprefix-cache-mib: 1024\n" +
				"num-speculative-tokens: 3\nmax-num-batched-tokens: 4096\ncheckpoint-interval: 4096\n",
		},
		Source: flashNextSource + ": deploy/compose/tp1.radiance.yaml",
	},
	{
		ID: "qwen3.8-flash-next-tp2", Title: "Qwen3.8-Flash-Next (IQR-V4, MTP drafter, vision, two GPUs, 16 GiB host pool)",
		Repo: "StillDeadcode/qwen3.8-next-flash-iqr-v4", Files: []string{"qwen3.8-next-flash-iqr-v4.rad"},
		SizeGiB: 113.3, MinVRAMGiB: 32,
		Entry: ModelEntry{
			Name: "qwen3.8-flash-next", File: "StillDeadcode--qwen3.8-next-flash-iqr-v4/qwen3.8-next-flash-iqr-v4.rad",
			TP: 2, MaxModelLen: 200000,
			ExtraYAML: "tp-wire: wht6\nmax-num-seqs: 8\nplacement: expert_tiered\nhost-pool-mib: 16384\nkv-cache-dtype: i8\n" +
				"prefix-cache-mib: 4096\nnum-speculative-tokens: 3\nmax-num-batched-tokens: 2048\n",
		},
		Source: flashNextSource + ": deploy/compose/tp2.radiance.yaml",
	},
	{
		ID: "glm-5.3-flash", Title: "GLM-5.3-Flash (IQR-V4, int8 latent cache, four GPUs, 64 GiB host pool)",
		Repo: "animusnull/glm-5.3-flash-iqr-v4", Files: []string{"glm53-flash-iqr-v4.rad"},
		SizeGiB: 162.6, MinVRAMGiB: 32, MinImage: "2.3.0",
		Entry: ModelEntry{
			Name: "glm-5.3-flash", File: "animusnull--glm-5.3-flash-iqr-v4/glm53-flash-iqr-v4.rad",
			TP: 4, MaxModelLen: 262144,
			ExtraYAML: "placement: expert_tiered\nhost-pool-mib: 65536\nmax-num-seqs: 4\nmax-num-batched-tokens: 2048\n" +
				"kv-cache-dtype: i8\nnum-speculative-tokens: 0\nprefill-interleave: 4\nprefix-cache-mib: 32768\ncheckpoint-slots: 400\n",
		},
		// It loads in about four minutes. plugin/glm goes before libr4d,
		// whose bf16 attention kernels would also match the int8 latent
		// cache.
		InstanceYAML: "scheduler:\n  load-timeout: 1800s\n",
		Kernels:      "glm,libr4d,libavx,libref",
		Source:       glmSource,
	},
	{
		ID: "minicpm5-2b", Title: "MiniCPM5-2B (IQ8R, DSpark drafter)",
		Repo: "StillDeadcode/minicpm5-2b-iq8r", Files: []string{"minicpm5-2b-iq8r.rad"},
		SizeGiB: 3.0, MinVRAMGiB: 8,
		Entry: ModelEntry{
			Name: "minicpm5-2b", File: "StillDeadcode--minicpm5-2b-iq8r/minicpm5-2b-iq8r.rad",
			TP: 1, MaxModelLen: 131072,
			ExtraYAML: "kv-cache-dtype: i8\nmax-num-batched-tokens: 512\nmax-num-seqs: 16\n",
		},
		Source: upstreamSource,
	},
	{
		ID: "qwen-image-turbo", Title: "Qwen-Image 2.1 Turbo (IQ8R, image generation)",
		Repo: "StillDeadcode/radiance-qwen-image-2.1-turbo-iq8r", Files: []string{"qwen-image-2.1-turbo-iq8r.rad"},
		SizeGiB: 16.1, MinVRAMGiB: 24,
		Entry: ModelEntry{
			Name: "qwen-image-turbo", File: "StillDeadcode--radiance-qwen-image-2.1-turbo-iq8r/qwen-image-2.1-turbo-iq8r.rad",
			TP: 1, MaxModelLen: 8192,
		},
		Source: upstreamSource,
	},
}

// CuratedModels returns a copy of the built-in curated model entries.
func CuratedModels() []Curated {
	out := slices.Clone(curatedModels)
	for i := range out {
		out[i].Files = slices.Clone(out[i].Files)
		out[i].Entry.Curated = out[i].ID
	}
	return out
}

// FindCurated returns the curated model with the given ID.
func FindCurated(id string) (Curated, bool) {
	for _, s := range CuratedModels() {
		if s.ID == id {
			return s, true
		}
	}
	return Curated{}, false
}
