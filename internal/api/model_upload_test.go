package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func uploadDo(t *testing.T, h http.Handler, method, target string, body []byte, ctype string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func uploadChunk(t *testing.T, h http.Handler, folder, path string, offset, total int, data []byte) (int, map[string]any) {
	q := url.Values{"folder": {folder}, "path": {path}, "offset": {strconv.Itoa(offset)}, "total": {strconv.Itoa(total)}}
	return uploadDo(t, h, http.MethodPut, "/api/models/uploads/file?"+q.Encode(), data, "application/octet-stream")
}

// TestUploadFlow runs a whole upload through the router: plan, chunks
// (one from a wrong offset), finish, and the scan that adds the model.
func TestUploadFlow(t *testing.T) {
	// The scan starts a sampling-preset fetch for the new model; send it
	// to a local server that has nothing.
	s, _ := presetServer(t)
	h := s.buildRouter()
	files := `{"folder":"org/Up-GGUF","files":[{"path":"Up-Q4_K_M.gguf","size":8},{"path":"mmproj-F16.gguf","size":2}]}`

	code, plan := uploadDo(t, h, http.MethodPost, "/api/models/uploads/plan", []byte(files), "application/json")
	if code != http.StatusOK || plan["folder"] != "org--Up-GGUF" || plan["to_send"].(float64) != 10 {
		t.Fatalf("plan: %d %v", code, plan)
	}

	if code, out := uploadChunk(t, h, "org--Up-GGUF", "Up-Q4_K_M.gguf", 0, 8, []byte("GGUF")); code != http.StatusOK || out["offset"].(float64) != 4 {
		t.Fatalf("chunk 1: %d %v", code, out)
	}
	if code, out := uploadChunk(t, h, "org--Up-GGUF", "Up-Q4_K_M.gguf", 6, 8, []byte("xx")); code != http.StatusConflict || out["offset"].(float64) != 4 {
		t.Fatalf("wrong offset: %d %v", code, out)
	}
	// Finish before the end is refused and moves nothing.
	if code, _ := uploadDo(t, h, http.MethodPost, "/api/models/uploads/finish", []byte(files), "application/json"); code != http.StatusBadRequest {
		t.Fatalf("early finish: %d", code)
	}
	if code, _ := uploadChunk(t, h, "org--Up-GGUF", "Up-Q4_K_M.gguf", 4, 8, []byte("abcd")); code != http.StatusOK {
		t.Fatalf("chunk 2: %d", code)
	}
	if code, _ := uploadChunk(t, h, "org--Up-GGUF", "mmproj-F16.gguf", 0, 2, []byte("pp")); code != http.StatusOK {
		t.Fatalf("projector: %d", code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/models/uploads", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"path":"Up-Q4_K_M.gguf","bytes":8`) {
		t.Fatalf("partials: %d %s", rec.Code, rec.Body.String())
	}

	code, out := uploadDo(t, h, http.MethodPost, "/api/models/uploads/finish", []byte(files), "application/json")
	if code != http.StatusOK || out["files"].(float64) != 2 || out["new_models"].(float64) != 1 {
		t.Fatalf("finish: %d %v", code, out)
	}
	list := s.registry.List()
	if len(list) != 1 || list[0].ModelID != "org/Up-GGUF" {
		t.Fatalf("registry after upload: %+v", list)
	}
	cfg, err := s.registry.GetConfig(list[0].ID)
	if err != nil || !strings.HasSuffix(cfg.MmprojPath, "mmproj-F16.gguf") {
		t.Errorf("projector not attached: %+v", cfg)
	}
}

func TestUploadRefusals(t *testing.T) {
	s := newTestServer(t)
	h := s.buildRouter()
	bad := []string{
		`{"folder":"gen-models","files":[{"path":"a.gguf","size":1}]}`,
		`{"folder":"org--m","files":[{"path":"../a.gguf","size":1}]}`,
		`{"folder":"org--m","files":[{"path":"a.bin","size":1}]}`,
		`not json`,
	}
	for _, body := range bad {
		if code, _ := uploadDo(t, h, http.MethodPost, "/api/models/uploads/plan", []byte(body), "application/json"); code != http.StatusBadRequest {
			t.Errorf("plan %s: %d; want 400", body, code)
		}
	}
	if code, _ := uploadDo(t, h, http.MethodPut, "/api/models/uploads/file?folder=org--m&path=a.gguf&offset=x&total=1", []byte("x"), ""); code != http.StatusBadRequest {
		t.Errorf("bad offset: %d", code)
	}
}
