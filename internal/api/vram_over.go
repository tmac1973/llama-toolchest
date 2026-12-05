package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// vramOverWarning is the config form's warning for settings that plan
// more memory on a GPU than it has for models, or "" when every card has
// room. The load goes ahead all the same, since a plan is an estimate
// (#561), but such a model can load and then fail on its first request,
// so the form says so and names what to change (#866).
func vramOverWarning(over []models.CardOver, cfg *models.ModelConfig) string {
	if len(over) == 0 {
		return ""
	}
	var cards []string
	for _, c := range over {
		cards = append(cards, fmt.Sprintf("about %.1f GiB on GPU %d, which has %.1f GiB for models after the GPU memory margin",
			float64(c.NeedMiB)/1024, c.GPU, float64(c.BudgetMiB)/1024))
	}
	fixes := "Use a shorter context or an 8-bit KV cache"
	if models.ProjectorLoaded(cfg) && !cfg.MmprojInRAM {
		fixes += ", or keep the projector in RAM"
	}
	return fmt.Sprintf("These settings need %s. The model may load and then run out of memory on the first request. %s.",
		strings.Join(cards, ", and "), fixes)
}

// computeOOMMarker is in the error llama-server answers with when it
// cannot allocate a compute buffer for a request: "decode() failed:
// failed to allocate compute pp buffers" (or "tg"). It does so when a
// model loaded with too little GPU memory left (#866).
const computeOOMMarker = "failed to allocate compute"

// outOfMemoryMessage replaces llama-server's error, which does not say
// what to do about it.
const outOfMemoryMessage = "The model ran out of GPU memory on this request: llama.cpp could not allocate its working memory (%s). " +
	"Its settings leave too little GPU memory free. In Models, open Configure for this model and use a shorter context, " +
	"an 8-bit KV cache or the projector in RAM, or raise the GPU memory margin in Settings. Then restart the model."

// explainOutOfMemory rewrites llama-server's out-of-memory error in resp
// into one that says what to change. Any other response is left as it
// was.
func explainOutOfMemory(resp *http.Response) {
	if resp.StatusCode < 500 || resp.Body == nil || !strings.Contains(resp.Header.Get("Content-Type"), "json") {
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return
	}
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || !strings.Contains(e.Error.Message, computeOOMMarker) {
		return
	}
	out, err := json.Marshal(map[string]any{"error": map[string]any{
		"message": fmt.Sprintf(outOfMemoryMessage, e.Error.Message),
		"type":    "server_error",
		"code":    "out_of_gpu_memory",
	}})
	if err != nil {
		return
	}
	resp.Body = io.NopCloser(bytes.NewReader(out))
	resp.ContentLength = int64(len(out))
	resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
}
