package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

func TestVRAMOverWarning(t *testing.T) {
	cfg := &models.ModelConfig{MmprojPath: "/m/mmproj.gguf"}
	if got := vramOverWarning(nil, cfg); got != "" {
		t.Errorf("no card over, but got %q", got)
	}
	over := []models.CardOver{{GPU: 0, NeedMiB: 32973, BudgetMiB: 31600}}
	got := vramOverWarning(over, cfg)
	for _, want := range []string{"about 32.2 GiB on GPU 0", "30.9 GiB for models", "first request", "projector in RAM"} {
		if !strings.Contains(got, want) {
			t.Errorf("warning %q lacks %q", got, want)
		}
	}
	cfg.MmprojInRAM = true
	if got := vramOverWarning(over, cfg); strings.Contains(got, "projector") {
		t.Errorf("projector already in RAM, but the warning names it: %q", got)
	}
}

func oomResponse(status int, ct, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {ct}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// llama-server's out-of-memory error on a request becomes one that says
// what to change; other errors pass through as they were (#866).
func TestExplainOutOfMemory(t *testing.T) {
	const oom = `{"error":{"code":500,"message":"decode() failed: failed to allocate compute pp buffers","type":"server_error"}}`
	resp := oomResponse(500, "application/json; charset=utf-8", oom)
	explainOutOfMemory(resp)
	body, _ := io.ReadAll(resp.Body)
	var e struct {
		Error struct{ Message, Type, Code string } `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("not JSON: %s", body)
	}
	if e.Error.Code != "out_of_gpu_memory" || e.Error.Type != "server_error" ||
		!strings.Contains(e.Error.Message, "ran out of GPU memory") ||
		!strings.Contains(e.Error.Message, "failed to allocate compute pp buffers") {
		t.Errorf("not explained: %s", body)
	}
	if resp.ContentLength != int64(len(body)) || resp.Header.Get("Content-Length") == "" {
		t.Errorf("length not updated: %d, %q for %d bytes", resp.ContentLength, resp.Header.Get("Content-Length"), len(body))
	}

	for _, r := range []*http.Response{
		oomResponse(500, "application/json", `{"error":{"code":500,"message":"something else"}}`),
		oomResponse(400, "application/json", oom),
		oomResponse(500, "text/plain", "failed to allocate compute pp buffers"),
	} {
		before, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(before))
		explainOutOfMemory(r)
		if after, _ := io.ReadAll(r.Body); !bytes.Equal(before, after) {
			t.Errorf("rewrote %d %s: %s", r.StatusCode, r.Header.Get("Content-Type"), after)
		}
	}
}
