package models_test

import (
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/testutil/hwtest"
)

func eg2() *models.Model {
	return &models.Model{ID: "e", ModelID: "ggml-org/embeddinggemma-2-GGUF", Arch: "gemma-embedding2", Embedding: true,
		PoolingType: models.PoolingMean, NLayers: 24, NEmbd: 512, NHead: 4, NKVHead: 1, ContextLength: 262144,
		SizeBytes: 310 << 20}
}

func TestEmbeddingGPU(t *testing.T) {
	cfg := models.DefaultConfig()

	t.Run("most room", func(t *testing.T) {
		hw := hwtest.ThreeCards()
		hw.GPUs[0].OtherUsedMiB = 2000 // a desktop
		hw.GPUs[2].ReservedMiB = 6000  // a generation backend
		opt, ok := models.EmbeddingGPU(eg2(), cfg, hw)
		if !ok || opt.Value != "1" {
			t.Errorf("got %q, %v; want GPU 1, the one with the most room", opt.Value, ok)
		}
	})
	t.Run("ties go to the lower index", func(t *testing.T) {
		opt, ok := models.EmbeddingGPU(eg2(), cfg, hwtest.ThreeCards())
		if !ok || opt.Value != "0" {
			t.Errorf("got %q, %v; want GPU 0", opt.Value, ok)
		}
	})
	t.Run("the integrated GPU is never chosen", func(t *testing.T) {
		hw := models.Hardware{GPUs: []models.GPUSpec{
			{Index: 0, VRAMTotalMiB: 65536, IsIGPU: true}, {Index: 1, VRAMTotalMiB: 16376}, {Index: 2, VRAMTotalMiB: 8192},
		}}
		opt, ok := models.EmbeddingGPU(eg2(), cfg, hw)
		if !ok || opt.Value != "1" {
			t.Errorf("got %q, %v; want GPU 1, the larger discrete GPU", opt.Value, ok)
		}
	})
	t.Run("one discrete GPU changes nothing", func(t *testing.T) {
		hw := models.Hardware{GPUs: []models.GPUSpec{{Index: 0, VRAMTotalMiB: 16376, IsIGPU: true}, {Index: 1, VRAMTotalMiB: 16376}}}
		if opt, ok := models.EmbeddingGPU(eg2(), cfg, hw); ok {
			t.Errorf("got %q; want no placement with one discrete GPU", opt.Value)
		}
		if opt, ok := models.EmbeddingGPU(eg2(), cfg, models.Hardware{GPUs: hwtest.ThreeCards().GPUs[:1]}); ok {
			t.Errorf("got %q; want no placement with one GPU", opt.Value)
		}
	})
	t.Run("too large for one GPU", func(t *testing.T) {
		big := &models.Model{ID: "q", ModelID: "Qwen/Qwen3-Embedding-8B-GGUF", Arch: "qwen3", Embedding: true,
			PoolingType: models.PoolingLast, NLayers: 36, NEmbd: 4096, NHead: 32, NKVHead: 8, ContextLength: 40960,
			SizeBytes: 4677 << 20}
		hw := models.Hardware{GPUs: []models.GPUSpec{{Index: 0, VRAMTotalMiB: 4096}, {Index: 1, VRAMTotalMiB: 4096}}}
		if opt, ok := models.EmbeddingGPU(big, cfg, hw); ok {
			t.Errorf("got %q; want no placement when the model fits on no GPU alone", opt.Value)
		}
	})
}
