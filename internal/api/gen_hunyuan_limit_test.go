package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// A 720p HunyuanVideo instance takes at most 69 frames on an older
// stable-diffusion.cpp build and 121 on a newer one, in /v1/models, in
// requests, in Measure and on the Server page.
func TestHunyuanFramesFollowBuild(t *testing.T) {
	for _, tc := range []struct {
		name      string
		count     int
		frames    int
		tooLong   string // the error code of a 121-frame request
		buildNote bool
	}{
		// 121 frames are more than the instance is measured for, so on
		// the new build the request gets past the model's limit and is
		// refused for that.
		{"old build", 1163, 69, "over_limit", true},
		{"new build", 1352, 121, "over_measured_size", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := instanceServer(t)
			records := fmt.Sprintf(`[{"id":"sd-test-rocm","project":"stable-diffusion.cpp","profile":"rocm","git_ref":"x","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","commit_count":%d}]`, tc.count)
			if err := os.MkdirAll(filepath.Join(s.cfg.DataDir, "config"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "config", "builds.json"), []byte(records), 0o644); err != nil {
				t.Fatal(err)
			}
			s.builder = builder.NewBuilder(s.cfg.DataDir)

			e, _ := generation.LookupCatalog("hunyuan15-t2v-720p")
			if err := s.gen.AddModelSet(generation.ModelSet{ID: e.ID, Name: e.Name, Kind: e.Kind, CatalogID: e.ID, Recipe: e.Recipe, Capabilities: e.Capabilities, Complete: true,
				DefaultWidth: e.DefaultWidth, DefaultHeight: e.DefaultHeight, DefaultFrames: e.DefaultFrames, DefaultFPS: e.DefaultFPS,
				MaxFrames: e.MaxFrames, MaxWidth: e.MaxWidth, MaxHeight: e.MaxHeight}); err != nil {
				t.Fatal(err)
			}
			inst := generation.Instance{ID: "hy", ModelSetID: e.ID, Enabled: true, ReservedMiB: 16384,
				MeasuredSuggestedMiB: 16384, MeasuredFrames: 65, MeasuredWidth: 1280, MeasuredHeight: 720}
			addInstance(t, s, inst)

			video := s.genV1Model(inst)["meta"].(map[string]any)["video"].(map[string]any)
			if video["max_frames"] != tc.frames {
				t.Errorf("max_frames = %v, want %d", video["max_frames"], tc.frames)
			}

			rec := serve(s, videoReq("/v1/videos/jobs", `{"model":"hy","prompt":"p","frames":121}`))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.tooLong) {
				t.Errorf("121-frame request = %d %s, want %s", rec.Code, rec.Body, tc.tooLong)
			}

			r := httptest.NewRequest("POST", "/api/gen/instances/hy/measure",
				strings.NewReader(url.Values{"frames": {fmt.Sprint(tc.frames + 4)}, "width": {"1280"}, "height": {"720"}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec = serve(s, r)
			if want := fmt.Sprintf("at most %d frames", tc.frames); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
				t.Errorf("measuring a longer video = %d %s, want %q", rec.Code, rec.Body, want)
			}

			rows := s.genInstanceRows(s.gen)
			if len(rows) != 1 {
				t.Fatalf("%d rows, want 1", len(rows))
			}
			if want := fmt.Sprintf(`"maxFrames":%d`, tc.frames); !strings.Contains(rows[0].VideoJSON, want) {
				t.Errorf("Measure dialog data %s lacks %s", rows[0].VideoJSON, want)
			}
			if got := strings.Contains(rows[0].BuildNote, "at most 69 frames"); got != tc.buildNote {
				t.Errorf("build note = %q, want one: %v", rows[0].BuildNote, tc.buildNote)
			}
		})
	}
}
