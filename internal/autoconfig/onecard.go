package autoconfig

import (
	"fmt"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// oneCardNote says what one GPU holds when the plan splits the model by
// layer over several (#865). The planner spreads a model over every GPU
// the user chose, and a long context can need them all, but a model that
// fits one card is often faster there and leaves the other cards free:
// Qwen4-35B-A3B on one R9700 decoded 10-30% faster on short prompts than
// split over two at 512K, and the same at 128K. The plan itself is not
// changed; the note names the best single GPU and the most context it
// holds with nothing on the CPU, so the user can choose.
//
// base is the config the plan was made from, fit the plan. ok is false
// when the plan uses one card, splits by tensor, or no single card holds
// the model.
func oneCardNote(m *models.Model, base models.ModelConfig, hw models.Hardware, class models.ContextClass, fit models.FitResult) (models.ProfileNote, bool) {
	if !fit.Fits || fit.Config.SplitMode == "tensor" {
		return models.ProfileNote{}, false
	}
	cards := 0
	for _, g := range models.AssignedModelGPUs(&fit.Config, len(hw.GPUs)) {
		if g >= 0 && g < len(hw.GPUs) && !hw.GPUs[g].LeftOut {
			cards++
		}
	}
	if cards < 2 {
		return models.ProfileNote{}, false
	}

	best, bestGPU := models.FitResult{}, -1
	for i, g := range hw.GPUs {
		if g.LeftOut {
			continue
		}
		one := hw.OnlyGPUs([]int{i})
		if len(models.PlanCards(one)) != 1 {
			continue
		}
		one.KeepOnGPU = true
		r := models.PlanFit(m, base, one, class)
		if r.Fits && r.Config.ContextSize > best.Config.ContextSize {
			best, bestGPU = r, g.Index
		}
	}
	if bestGPU < 0 {
		return models.ProfileNote{}, false
	}

	const why = "One GPU is often faster than a split, and it leaves the other GPUs free."
	if best.Config.ContextSize >= fit.Config.ContextSize {
		return models.ProfileNote{Origin: "hardware fit", Reason: fmt.Sprintf(
			"These settings split the model over %d GPUs, but it also fits on GPU %d alone at the same context, with nothing on the CPU. %s To plan for one GPU, run Autoconfigure again and choose only GPU %d.",
			cards, bestGPU, why, bestGPU)}, true
	}
	cache := ""
	if best.Config.KVCacheQuant != "" && best.Config.KVCacheQuant != "f16" {
		cache = " with an 8-bit KV cache"
	}
	return models.ProfileNote{Origin: "hardware fit", Reason: fmt.Sprintf(
		"These settings split the model over %d GPUs to hold %s tokens of context. On GPU %d alone, with nothing on the CPU, it fits %s tokens%s. %s To plan for one GPU, run Autoconfigure again, choose only GPU %d and a shorter context.",
		cards, models.GroupDigits(fit.Config.ContextSize), bestGPU, models.GroupDigits(best.Config.ContextSize), cache, why, bestGPU)}, true
}
