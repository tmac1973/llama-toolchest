package generation

import (
	"fmt"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/builder"
)

// hunyuanConcatFixBuild is the first stable-diffusion.cpp master build
// (commit count) that can make long 720p HunyuanVideo 1.5 videos: 9750dbd,
// "sync: update ggml", brought in ggml-org/llama.cpp#33006. Before it,
// ggml's CONCAT kernel asked for one GPU thread block per video token in a
// direction that takes at most 65,535, and sd-server crashed above that
// ("CONCAT failed", "invalid configuration argument"). On an R9700
// (2026-12-25) 73 frames at 1280×720 crashed master-1163, and 121 frames
// ran on a build of count 1323.
const hunyuanConcatFixBuild = 1322

// hunyuanConcatFixRelease is the first release with that fix, for the
// messages people read.
const hunyuanConcatFixRelease = "master-1338"

// hunyuanConcatTokens is the most video tokens a build without the fix
// takes.
const hunyuanConcatTokens = 65535

// SetForBuild returns set with the limits it has on build: a HunyuanVideo
// 1.5 set makes shorter videos on a stable-diffusion.cpp build without the
// CONCAT fix. 1280×720 is 80×45 latent pixels and every 4 frames after the
// first are one latent frame, so 69 frames are 18 × 3,600 = 64,800 tokens
// and 73 are too many. The 480p sets stay below the limit at 121 frames.
// build is nil when the instance's build is not known; that, and a build
// with no recorded commit count, get the older builds' limit. A set with no
// max frames or max size (a custom set) is returned as it is.
func SetForBuild(set ModelSet, build *builder.BuildResult) ModelSet {
	if !strings.HasPrefix(set.Recipe, "hunyuan-video-15-") || set.MaxFrames == 0 || set.MaxWidth == 0 || set.MaxHeight == 0 {
		return set
	}
	if build != nil && build.CommitCount >= hunyuanConcatFixBuild {
		return set
	}
	perFrame := ((set.MaxWidth + 15) / 16) * ((set.MaxHeight + 15) / 16)
	latent := max(hunyuanConcatTokens/perFrame, 1)
	set.MaxFrames = min(set.MaxFrames, (latent-1)*4+1)
	return set
}

// BuildFramesNote says that build makes shorter videos of set than newer
// builds do, or "" when it does not.
func BuildFramesNote(set ModelSet, build builder.BuildResult) string {
	limited := SetForBuild(set, &build)
	if limited.MaxFrames == set.MaxFrames {
		return ""
	}
	return fmt.Sprintf("Build %s makes at most %d frames at %d×%d. Build stable-diffusion.cpp %s or newer for %d frames.",
		build.ID, limited.MaxFrames, set.MaxWidth, set.MaxHeight, hunyuanConcatFixRelease, set.MaxFrames)
}
