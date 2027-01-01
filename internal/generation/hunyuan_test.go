package generation

import (
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
)

func hunyuanSet(t *testing.T, id string) ModelSet {
	t.Helper()
	e, ok := LookupCatalog(id)
	if !ok {
		t.Fatalf("no catalog set %s", id)
	}
	return ModelSet{ID: e.ID, Kind: e.Kind, CatalogID: e.ID, Recipe: e.Recipe, DefaultFrames: e.DefaultFrames,
		DefaultWidth: e.DefaultWidth, DefaultHeight: e.DefaultHeight, MaxFrames: e.MaxFrames, MaxWidth: e.MaxWidth, MaxHeight: e.MaxHeight}
}

func TestSetForBuild(t *testing.T) {
	build := func(n int) *builder.BuildResult { return &builder.BuildResult{ID: "sd-x", CommitCount: n} }
	for _, tc := range []struct {
		id    string
		build *builder.BuildResult
		want  int
	}{
		{"hunyuan15-i2v-720p", build(1321), 69},
		{"hunyuan15-i2v-720p", build(1322), 121},
		{"hunyuan15-i2v-720p-cfg-distilled", build(1163), 69},
		{"hunyuan15-i2v-720p", build(0), 69}, // no recorded count
		{"hunyuan15-i2v-720p", nil, 69},
		{"hunyuan15-i2v-480p", build(1163), 121},
		{"wan22-ti2v-5b", build(1163), 121},
	} {
		set := hunyuanSet(t, tc.id)
		if got := SetForBuild(set, tc.build); got.MaxFrames != tc.want {
			t.Errorf("%s on %+v: max frames = %d, want %d", tc.id, tc.build, got.MaxFrames, tc.want)
		}
	}

	// A custom copy has the same limit; one with no ceiling is left alone.
	custom := hunyuanSet(t, "hunyuan15-i2v-720p")
	custom.CatalogID = ""
	if got := SetForBuild(custom, build(1163)); got.MaxFrames != 69 {
		t.Errorf("custom copy: max frames = %d, want 69", got.MaxFrames)
	}
	custom.MaxFrames = 0
	if got := SetForBuild(custom, build(1163)); got.MaxFrames != 0 {
		t.Errorf("no ceiling: max frames = %d, want 0", got.MaxFrames)
	}

	set := hunyuanSet(t, "hunyuan15-i2v-720p")
	if n := BuildFramesNote(set, *build(1163)); !strings.Contains(n, "at most 69 frames") || !strings.Contains(n, "master-1338") {
		t.Errorf("note on an old build = %q", n)
	}
	if n := BuildFramesNote(set, *build(1352)); n != "" {
		t.Errorf("note on a new build = %q", n)
	}
}

// The Measure sizes and the measured limit follow the build: an instance
// measured at 121 frames may run on an older build later.
func TestVideoSizesFollowBuild(t *testing.T) {
	set := hunyuanSet(t, "hunyuan15-i2v-720p")
	old := SetForBuild(set, &builder.BuildResult{CommitCount: 1163})
	if p := VideoPresets(old); len(p) != 3 || p[2] != (VideoSize{Label: "Full", Frames: 69, Width: 1280, Height: 720}) {
		t.Errorf("presets on an old build = %+v", p)
	}
	if p := VideoPresets(set); len(p) != 3 || p[2].Frames != 121 {
		t.Errorf("presets on a new build = %+v", p)
	}
	set.MaxFrames = 33
	if p := VideoPresets(set); len(p) != 1 || p[0].Label != "Short" {
		t.Errorf("presets cut to 33 frames = %+v, want only Short", p)
	}

	inst := Instance{MeasuredFrames: 121, MeasuredWidth: 1280, MeasuredHeight: 720, MeasuredSuggestedMiB: 1000, ReservedMiB: 1000}
	if got, measured := VideoLimit(inst, old); !measured || got.Frames != 69 || got.Label != "Full" {
		t.Errorf("limit on an old build = %+v, %v; want Full, 69 frames", got, measured)
	}
}

// Only the 720p sets decode in tiles: without --vae-tiling sd.cpp cuts
// their decode in time, which puts a grid pattern on the video.
func TestHunyuanTiles720p(t *testing.T) {
	n := 0
	for _, e := range Catalog() {
		if !strings.HasPrefix(e.Recipe, "hunyuan-video-15-") {
			continue
		}
		n++
		if got, want := slices.Contains(e.LaunchArgs, "--vae-tiling"), e.MaxHeight == 720; got != want {
			t.Errorf("%s: --vae-tiling = %v, want %v", e.ID, got, want)
		}
	}
	if n == 0 {
		t.Error("no HunyuanVideo sets in the catalog")
	}
}
