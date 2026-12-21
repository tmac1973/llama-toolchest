package models

import (
	"os"
	"path/filepath"
	"testing"
)

// nemoChonkNano is NemoChonk-Nano-95B-A7B-Preview UD-Q4_K_XL as parser
// version 20 records it: 8 attention layers of 40, a QSA indexer on
// each, and the MTP head in a file of its own.
var nemoChonkNano = Model{Arch: "nemochonk", SizeBytes: 53382844864, TokenEmbdBytes: 855638016, OutputBytes: 855638016,
	NLayers: 40, AttnLayers: 8, KVLayers: []int{3, 7, 12, 17, 22, 27, 32, 36}, NEmbd: 3072, NHead: 16, NKVHead: 1,
	KVFullPerTok: 4096, ContextLength: 1048576, ExpertCount: 512, ExpertUsedCount: 10, ExpertBytes: 47915728896,
	ExpertLayerFirst: 3, ExpertLayers: 35, IndexerKeyLength: 128, RecurrentStateBytes: 56819712,
	RecurrentReplayTokenBytes: 4540416, VocabSize: 262144}

// NemoChonk-Nano on two R9700s (asmodean, b13560-rocm, 2026-12-21),
// split 17,17 by layer with a q8_0 cache and the experts of 16 layers in
// system memory. compute is what llama.cpp reserved for the model's
// context on both cards (sched_reserve), draft for the MTP context:
// four pipeline copies at 131,072, and at 524,288 the four it tried
// before it fell back to one. idxKeys is the indexer key cache, the MTP
// layer's included.
func TestNemoChonkAgainstTheBufferReport(t *testing.T) {
	const k131, k524, k1m = 131072, 524288, 1048576
	mib := func(v ...float64) float64 {
		var s float64
		for _, x := range v {
			s += x
		}
		return s / 1024
	}
	points := []struct {
		ctx, ub         int
		mtp             bool
		compute, idxKey float64
	}{
		{k131, 256, false, mib(1097.03, 287.00), mib(68, 68)},
		{k131, 512, false, mib(1250.03, 446.01), mib(68, 68)},
		{k131, 1024, false, mib(1556.04, 876.02), mib(68, 68)},
		{k524, 256, false, mib(1865.03, 1055.00), mib(272, 272)},
		{k524, 512, false, mib(2402.03, 1598.01), mib(272, 272)},
		{k524, 1024, false, mib(3156.04, 3180.02), mib(272, 272)},
		{k1m, 256, false, mib(2889.03, 2079.00), mib(544, 544)},
		{k1m, 512, false, mib(3122.03, 3134.01), mib(544, 544)},
		{k131, 512, true, mib(1285.60, 459.22, 843.06), mib(68, 68, 32)},
		{k524, 512, true, mib(2437.60, 1611.22, 3147.06), mib(272, 272, 128)},
	}
	for _, p := range points {
		cfg := ModelConfig{ContextSize: p.ctx, UBatchSize: p.ub, BatchSize: 2048, KVCacheQuant: "q8_0", CPUMoE: 16,
			GPUAssign: "custom", TensorSplit: "17,17", SplitMode: "layer", GPULayers: 999}
		if p.mtp {
			cfg.SpecType, cfg.DraftMax, cfg.MtpPath = "draft-mtp", 2, "/m/mtp.gguf"
		}
		b := vramBreakdownOn(&rocmCoefficients, &nemoChonkNano, &cfg, 2, 32624.0/1024, 13560)
		got := b.Compute + b.IndexerScratch
		if got < p.compute || got > p.compute+1.5 {
			t.Errorf("ctx %d ub %d mtp %v: compute estimated %.2f GiB, llama.cpp reserved %.2f", p.ctx, p.ub, p.mtp, got, p.compute)
		}
		if d := b.IndexerCache - p.idxKey; d < -0.01 || d > 0.05 {
			t.Errorf("ctx %d ub %d mtp %v: indexer keys estimated %.3f GiB, llama.cpp held %.3f", p.ctx, p.ub, p.mtp, b.IndexerCache, p.idxKey)
		}
	}
}

// A separate MTP head keeps its context's four pipeline copies while the
// model has experts in system memory; the same head with no file of its
// own follows the model's context, which has one.
func TestSeparateMTPHeadKeepsItsPipeline(t *testing.T) {
	cfg := ModelConfig{ContextSize: 131072, UBatchSize: 512, KVCacheQuant: "q8_0", CPUMoE: 16,
		GPUAssign: "custom", TensorSplit: "17,17", SplitMode: "layer", SpecType: "draft-mtp", MtpPath: "/m/mtp.gguf"}
	sep := vramBreakdownOn(&rocmCoefficients, &nemoChonkNano, &cfg, 2, 32624.0/1024, 13560)
	cfg.MtpPath = ""
	inFile := nemoChonkNano
	inFile.NextNLayers = 1
	own := vramBreakdownOn(&rocmCoefficients, &inFile, &cfg, 2, 32624.0/1024, 13560)
	// Three more copies: masks of 131,072 by 512 in f16 (0.375 GiB) and
	// the graph's other inputs (0.1).
	if d := sep.Draft - own.Draft; d < 0.47 || d > 0.48 {
		t.Errorf("separate head's draft context %.3f GiB above the in-file head's, want 0.475 (three copies)", d)
	}
}

// nemoChonkExpertLayers is NemoChonk-Nano's experts by layer: 28 layers
// of 1.594 GiB between layers 3 and 37, none on its attention layers.
func nemoChonkExpertLayers() []int64 {
	const g = 1711154000
	return []int64{0, 0, 0, g, g, g, 0, g, g, g, g, 0, g, g, g, g, 0, g, g, g, g, 0, g, g, g, g, 0, g, g, g, g, 0, g, g, g, 0, g, g}
}

// sizedFile is an empty file of n bytes, for the estimate's file sizes.
func sizedFile(t *testing.T, name string, n int64) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(n); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}

// NemoChonk-Nano at 131,072 tokens, every expert on the GPUs, on two
// R9700s (30.8 GiB each after the margin): llama.cpp's even split put 15
// of the 28 expert layers and the 3.1 GiB projector on the first card,
// which peaked at 31.80 GiB of 31.86 while the second held 28.25 (b13560,
// 2026-12-21). The per-card estimate sees it, and the split is balanced.
func TestEvenSplitOverflowIsBalanced(t *testing.T) {
	SetVRAMBuild(Target{Backend: "rocm", Version: 13560})
	SetVRAMCardMiB(32624)
	t.Cleanup(func() { SetVRAMBuild(Target{}); SetVRAMCardMiB(0) })

	m := nemoChonkNano
	m.ExpertLayerBytes = nemoChonkExpertLayers()
	cfg := ModelConfig{ContextSize: 131072, GPULayers: 999, GPUAssign: "all", SplitMode: "layer",
		SpecType: "draft-mtp", DraftMax: 2, DraftUBatchSize: 128,
		MtpPath: sizedFile(t, "mtp.gguf", 3530492736), MmprojPath: sizedFile(t, "mmproj.gguf", 3339516384)}
	gpu := []int{31539, 31539}

	layers, budgets, fixed := moeSplitInputs(&m, &cfg, gpu, []int{0, 1})
	even := cardLoads(layers, []int{1, 1}, fixed)
	if even[0] < 31.3 || even[0] > 32.2 || even[1] < 28.1 || even[1] > 29.5 {
		t.Errorf("even split estimated %.2f and %.2f GiB; the cards held about 31.7 and 28.2", even[0], even[1])
	}
	if !evenSplitOverflows(&cfg, &m, gpu) {
		t.Fatal("the even split's first card is over its budget, but it was not found")
	}
	out := MoESplitConfig(&cfg, &m, gpu)
	if out == &cfg || out.TensorSplit != "19,21" {
		t.Fatalf("split %q, want 19,21", out.TensorSplit)
	}
	loads, _, ok := PlanCardLoads(&m, &cfg, gpu)
	if !ok || loads[0] > budgets[0] || loads[1] > budgets[1] {
		t.Errorf("balanced loads %v against budgets %v", loads, budgets)
	}
}

// A model whose even split fits keeps llama.cpp's own: the same plan at
// 32,768 tokens with no projector.
func TestEvenSplitThatFitsIsLeftAlone(t *testing.T) {
	m := nemoChonkNano
	m.ExpertLayerBytes = nemoChonkExpertLayers()
	cfg := ModelConfig{ContextSize: 32768, GPULayers: 999, GPUAssign: "all", SplitMode: "layer"}
	if out := MoESplitConfig(&cfg, &m, []int{31539, 31539}); out != &cfg {
		t.Errorf("changed to %q", out.TensorSplit)
	}
}

// A separate MTP file keeps its token table in system memory, as the
// model does: the GPU holds the rest.
func TestSeparateMTPFileTokenTableOnTheCPU(t *testing.T) {
	cfg := ModelConfig{SpecType: "draft-mtp", MtpPath: sizedFile(t, "mtp.gguf", 3530492736)}
	if got := mtpGPUGiB(&nemoChonkNano, &cfg); got < 2.48 || got > 2.50 {
		t.Errorf("MTP file on the GPU: %.3f GiB, want 2.49 (3.29 less the 0.80 token table)", got)
	}
	cfg.MtpDisabled = true
	if got := mtpGPUGiB(&nemoChonkNano, &cfg); got != 0 {
		t.Errorf("disabled MTP: %.3f GiB, want 0", got)
	}
}
