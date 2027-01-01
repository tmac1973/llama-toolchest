package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

func setupConvertTestServer(t *testing.T) *Server {
	t.Helper()
	s, _, _ := radianceServer(t)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	s.router = s.buildRouter()
	return s
}

func TestConvertTabVisibilityAndGating(t *testing.T) {
	s := setupConvertTestServer(t)

	// Radiance ON: sidebar shows Convert after Download Models, and /convert renders 200.
	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/convert", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Radiance Model Converter") {
		t.Fatalf("GET /convert when on: code=%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `href="/convert"`) {
		t.Errorf("sidebar missing /convert link when Radiance is on")
	}

	// Radiance OFF: GET /convert returns 404, API returns 409, sidebar hides /convert.
	s.cfg.RadianceEnabled = false
	recOff := httptest.NewRecorder()
	s.Router().ServeHTTP(recOff, httptest.NewRequest(http.MethodGet, "/convert", nil))
	if recOff.Code != http.StatusNotFound {
		t.Errorf("GET /convert when off: code=%d, want 404", recOff.Code)
	}
	recAPI := httptest.NewRecorder()
	s.Router().ServeHTTP(recAPI, httptest.NewRequest(http.MethodGet, "/api/radiance/convert/jobs", nil))
	if recAPI.Code != http.StatusConflict {
		t.Errorf("GET /api/radiance/convert/jobs when off: code=%d, want 409", recAPI.Code)
	}
	recModels := httptest.NewRecorder()
	s.Router().ServeHTTP(recModels, httptest.NewRequest(http.MethodGet, "/models", nil))
	if strings.Contains(recModels.Body.String(), `href="/convert"`) {
		t.Errorf("sidebar still renders /convert when Radiance is off")
	}
}

// The model browser lists what the recipes of the image name.
func TestConvertDiscover(t *testing.T) {
	s := setupConvertTestServer(t)
	s.hfClient = nil // no search
	const image = "stilldeadcode/radiance:2.4.1"
	eng := s.engine.(*radiancetest.FakeEngine)
	eng.Images[image] = true
	eng.OnStart = func(spec containerapi.CreateSpec) (bool, int, []string) {
		if spec.Labels[radconvert.LabelProbe] != "1" {
			return false, 0, nil
		}
		return true, 0, []string{
			"===RADCONVERT_ARCHS_START===", "lfm3_bf16.so", "flux2.so", "===RADCONVERT_ARCHS_END===",
			"===RADCONVERT_RECIPE_START:/opt/radiance/share/radiance/recipes/lfm3-1.7b-iq8r.recipe===",
			"# rad-convert LiquidAI/LFM3-1.7B", "blk.*.attn_q.weight rtn codes=i8", "===RADCONVERT_RECIPE_END===",
		}
	}
	discover := func(query string) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		s.Router().ServeHTTP(rec, httptest.NewRequest("GET", "/api/radiance/convert/discover?"+query, nil))
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("discover: %d %s", rec.Code, rec.Body)
		}
		if _, old := got["curated"]; old {
			t.Error("the answer still has the curated list")
		}
		return got
	}
	got := discover("image=" + image)
	models, _ := got["recipe_models"].([]any)
	if len(models) != 1 || got["probe_warning"] != "" {
		t.Fatalf("answer = %v", got)
	}
	want := map[string]any{"repo": "LiquidAI/LFM3-1.7B", "name": "LiquidAI/LFM3-1.7B", "summary": "rad-convert LiquidAI/LFM3-1.7B", "arch_family": "lfm3",
		"needs_calib": false, "suggested_recipe": "lfm3-1.7b-iq8r.recipe", "supported": true, "source": "image_recipe"}
	if !reflect.DeepEqual(models[0], want) {
		t.Errorf("model = %v, want %v", models[0], want)
	}
	if got := discover("q=gemma&image=" + image); got["recipe_models"] != nil {
		t.Errorf("models of another search = %v", got["recipe_models"])
	}
	// No image, no recipes, no models.
	if got := discover(""); got["recipe_models"] != nil {
		t.Errorf("models without an image = %v", got["recipe_models"])
	}
}

func TestConvertInspectJobsCorporaAndCleanup(t *testing.T) {
	s := setupConvertTestServer(t)

	// Seed a local checkpoint under <models>/rad/org--demo.
	ckptDir := filepath.Join(s.radModelsDir(), "org--demo")
	os.MkdirAll(ckptDir, 0o755)
	os.WriteFile(filepath.Join(ckptDir, "config.json"), []byte(`{
		"model_type": "gemma4",
		"architectures": ["Gemma4ForCausalLM"],
		"num_hidden_layers": 48,
		"hidden_size": 4608,
		"intermediate_size": 18432,
		"num_attention_heads": 32,
		"num_key_value_heads": 8,
		"vocab_size": 256000
	}`), 0o644)

	// Sources lists the checkpoint.
	recSrc := httptest.NewRecorder()
	s.Router().ServeHTTP(recSrc, httptest.NewRequest(http.MethodGet, "/api/radiance/convert/sources", nil))
	if recSrc.Code != http.StatusOK || !strings.Contains(recSrc.Body.String(), "org--demo") {
		t.Fatalf("GET /sources: code=%d body=%s", recSrc.Code, recSrc.Body.String())
	}

	// Inspect returns deterministic FitPlan + presets.
	body := `{"source":{"kind":"local_checkpoint","local_path":"org--demo"},"target":{"tp":1,"vram_per_gpu_mib":32768,"target_context_tokens":32768}}`
	recInsp := httptest.NewRecorder()
	s.Router().ServeHTTP(recInsp, httptest.NewRequest(http.MethodPost, "/api/radiance/convert/inspect", strings.NewReader(body)))
	if recInsp.Code != http.StatusOK {
		t.Fatalf("POST /inspect: code=%d body=%s", recInsp.Code, recInsp.Body.String())
	}
	var insp struct {
		FitPlan radconvert.FitPlan        `json:"fit_plan"`
		Presets []radconvert.TargetPreset `json:"presets"`
	}
	if err := json.Unmarshal(recInsp.Body.Bytes(), &insp); err != nil || !insp.FitPlan.Feasible || len(insp.Presets) == 0 {
		t.Fatalf("inspect decode = %+v, err=%v", insp, err)
	}

	// Create custom corpus and list corpora.
	corpBody := `{"name":"Go tests","jsonl":"{\"prompt\":\"Write a Go test.\"}\n"}`
	recCorp := httptest.NewRecorder()
	s.Router().ServeHTTP(recCorp, httptest.NewRequest(http.MethodPost, "/api/radiance/convert/corpora", strings.NewReader(corpBody)))
	if recCorp.Code != http.StatusCreated {
		t.Fatalf("POST /corpora: code=%d body=%s", recCorp.Code, recCorp.Body.String())
	}

	// Seed a failed job with a suspended Radiance instance -> diagnose returns 202 restoring.
	_, _ = s.radiance.Add(radiance.Instance{
		ID: "main", GPUs: []int{0}, Image: "radiance:1",
		Models: []radiance.ModelEntry{{Name: "m", File: "a.rad", TP: 1}},
	})
	_ = s.radConvert.AddJob(radconvert.Job{
		ID:                   "conv-fail-1",
		Status:               radconvert.JobStatusFailed,
		Source:               radconvert.SourceSpec{Kind: radconvert.SourceLocalCheckpoint, LocalPath: "org--demo"},
		RecipeText:           "blk.*.attn_q.weight gptq codes=i4 calib=$CALIB\n",
		OutputSlug:           "demo",
		OutputFilename:       "demo.rad",
		SuspendedRadianceIDs: []string{"main"},
	})
	diagReq := bytes.NewBufferString(`{"model":"radiance:main:m","job_id":"conv-fail-1"}`)
	recDiag := httptest.NewRecorder()
	s.Router().ServeHTTP(recDiag, httptest.NewRequest(http.MethodPost, "/api/radiance/convert/assistant/diagnose", diagReq))
	if recDiag.Code != http.StatusAccepted || !strings.Contains(recDiag.Body.String(), `"restoring"`) {
		t.Errorf("POST /assistant/diagnose restoring: code=%d body=%s", recDiag.Code, recDiag.Body.String())
	}
	waitRadianceContainer(t, s, "main")

	// Patch failed job.
	recPatch := httptest.NewRecorder()
	s.Router().ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, "/api/radiance/convert/jobs/conv-fail-1", strings.NewReader(`{"strip_calib":true}`)))
	if recPatch.Code != http.StatusOK || !strings.Contains(recPatch.Body.String(), `"strip_calib":true`) {
		t.Errorf("PATCH /jobs/conv-fail-1: code=%d body=%s", recPatch.Code, recPatch.Body.String())
	}

	// Delete source checkpoint succeeds when no running instance uses it.
	recDel := httptest.NewRecorder()
	s.Router().ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, "/api/radiance/convert/jobs/conv-fail-1/source-checkpoint", nil))
	if recDel.Code != http.StatusOK {
		t.Errorf("DELETE source-checkpoint: code=%d body=%s", recDel.Code, recDel.Body.String())
	}
	if _, err := os.Stat(ckptDir); !os.IsNotExist(err) {
		t.Errorf("source checkpoint directory was not deleted")
	}

	// README preview endpoint generates Radiance YAML for a completed job.
	_ = s.radConvert.AddJob(radconvert.Job{
		ID:             "conv-done-1",
		Status:         radconvert.JobStatusCompleted,
		Target:         radconvert.TargetSpec{TP: 2, TargetContextTokens: 65536, KVCacheDType: "i8"},
		OutputSlug:     "demo",
		OutputFilename: "demo-iq4r.rad",
		OutputRelPath:  "local--demo/demo-iq4r.rad",
		RecipeText:     "blk.*.attn_q.weight rtn codes=i4\n",
	})
	recRM := httptest.NewRecorder()
	s.Router().ServeHTTP(recRM, httptest.NewRequest(http.MethodPost, "/api/radiance/convert/jobs/conv-done-1/readme", strings.NewReader(`{"repo_id":"alice/demo-rad"}`)))
	if recRM.Code != http.StatusOK || !strings.Contains(recRM.Body.String(), "tp: 2") {
		t.Errorf("POST /readme: code=%d body=%s", recRM.Code, recRM.Body.String())
	}
}
