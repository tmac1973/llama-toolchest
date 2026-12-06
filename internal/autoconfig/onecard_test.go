package autoconfig

import (
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// qwen4 is Qwen4-35B-A3B UD-Q4_K_XL as asmodean's registry records it.
func qwen4() *models.Model {
	return &models.Model{
		ID: "qwen4", Arch: "qwen4exp", SizeBytes: 36239364384, NLayers: 41, NEmbd: 2048, NHead: 16, NKVHead: 2,
		ContextLength: 1048576, PLEBytes: 11520258048, TokenEmbdBytes: 286064640, OutputBytes: 417177600,
		IndexerKeyLength: 128, AttnLayers: 10, RecurrentStateBytes: 65863680, RecurrentReplayTokenBytes: 1728000,
		NextNLayers: 1, ExpertCount: 256, ExpertUsedCount: 8, ExpertBytes: 21944598528, ExpertLayers: 41,
		KVFullPerTok: 10240,
	}
}

func twoR9700s() models.Hardware {
	return models.Hardware{GPUs: []models.GPUSpec{
		{Index: 0, VRAMTotalMiB: 32624, MarginMiB: 1024},
		{Index: 1, VRAMTotalMiB: 32624, MarginMiB: 1024},
	}, LogicalCores: 32, RAMTotalMiB: 128 * 1024}
}

func mtpBase() models.ModelConfig {
	cfg := models.ModelConfig{GPULayers: 999, FlashAttention: true, SpecType: "draft-mtp", UBatchSize: 1024, BatchSize: 2048}
	cfg.ApplyDraftDefaults()
	return cfg
}

// The case from #865: 512K splits Qwen4 over both R9700s, and the note
// says how much one of them holds on its own.
func TestOneCardNoteShorterContext(t *testing.T) {
	m, base, hw := qwen4(), mtpBase(), twoR9700s()
	fit := models.PlanFit(m, base, hw, models.ContextXL)
	if fit.Config.ContextSize != 524288 {
		t.Fatalf("plan context = %d, want 524288", fit.Config.ContextSize)
	}
	n, ok := oneCardNote(m, base, hw, models.ContextXL, fit)
	if !ok {
		t.Fatal("no note for a plan split over two GPUs")
	}
	for _, want := range []string{"split the model over 2 GPUs", "524,288 tokens", "On GPU 0 alone", "choose only GPU 0"} {
		if !strings.Contains(n.Reason, want) {
			t.Errorf("note %q lacks %q", n.Reason, want)
		}
	}
	if strings.Contains(n.Reason, "same context") {
		t.Errorf("512K does not fit one card, but the note says it does: %q", n.Reason)
	}
}

// At 64K the model fits one card at the requested context, and the note
// says so.
func TestOneCardNoteSameContext(t *testing.T) {
	m, base, hw := qwen4(), mtpBase(), twoR9700s()
	fit := models.PlanFit(m, base, hw, models.ContextMedium)
	n, ok := oneCardNote(m, base, hw, models.ContextMedium, fit)
	if !ok || !strings.Contains(n.Reason, "same context") {
		t.Errorf("want a same-context note, got %v %q", ok, n.Reason)
	}
}

// No note for a plan on one GPU, or a tensor-parallel one.
func TestOneCardNoteOnlyForLayerSplits(t *testing.T) {
	m, base := qwen4(), mtpBase()
	one := twoR9700s().OnlyGPUs([]int{1})
	fit := models.PlanFit(m, base, one, models.ContextLong)
	if _, ok := oneCardNote(m, base, one, models.ContextLong, fit); ok {
		t.Error("note for a plan on one GPU")
	}
	hw := twoR9700s()
	fit = models.PlanFit(m, base, hw, models.ContextLong)
	fit.Config.SplitMode = "tensor"
	if _, ok := oneCardNote(m, base, hw, models.ContextLong, fit); ok {
		t.Error("note for a tensor split")
	}
}
