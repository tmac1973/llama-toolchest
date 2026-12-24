package radconvert

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

func TestGenerateModelCardRoundTripsThroughRadianceFromCard(t *testing.T) {
	temp := 0.7
	job := Job{
		Image:              "stilldeadcode/radiance:2.4.1",
		Source:             SourceSpec{Kind: SourceHFRepo, Repo: "google/gemma-4-31b-it"},
		Target:             TargetSpec{TP: 2, TargetContextTokens: 65536, KVCacheDType: "i8"},
		PlannedHostPoolMiB: 16384,
		RecipeName:         "gemma4-31b-iq4r.recipe",
		RecipeText:         "blk.*.attn_q.weight rtn codes=i4 group=128 scale=f16\n",
		OutputSlug:         "gemma4-31b",
		OutputFilename:     "gemma4-31b-iq4r.rad",
		OutputSizeBytes:    20 << 30,
		KLD:                &KLDReport{MeanKLD: 0.0184, MedianKLD: 0.0072, P99KLD: 0.1421, Top1Agreement: 0.9642, ScoredPositions: 16384},
		ServeHints:         &ServeHints{Temperature: &temp},
	}

	readme := GenerateModelCard(job, "alice/gemma4-31b-rad")
	if !strings.Contains(readme, "tags:\n  - radiance\n  - tp2") {
		t.Errorf("frontmatter missing radiance/tp2 tags:\n%s", readme)
	}
	if !strings.Contains(readme, "0.0184") || !strings.Contains(readme, "96.42%") {
		t.Errorf("README missing KLD numbers:\n%s", readme)
	}

	// Verify toolchest's own card parser extracts the exact serve settings!
	cs, ok := radiance.FromCard(readme, job.OutputFilename)
	if !ok {
		t.Fatalf("radiance.FromCard failed to parse generated README:\n%s", readme)
	}
	if cs.TP != 2 || cs.MaxModelLen != 65536 {
		t.Errorf("FromCard TP=%d MaxModelLen=%d; want 2, 65536", cs.TP, cs.MaxModelLen)
	}
	if !strings.Contains(cs.ExtraYAML, "host-pool-mib: 16384") || !strings.Contains(cs.ExtraYAML, "kv-cache-dtype: i8") {
		t.Errorf("FromCard ExtraYAML = %q", cs.ExtraYAML)
	}

	// PolishModelCard accepts valid polished markdown and rejects broken output.
	goodResp, _ := json.Marshal(map[string]string{"markdown": readme})
	polished, err := PolishModelCard(context.Background(), newTestLLM(t, string(goodResp)), "default", readme)
	if err != nil || !strings.Contains(polished, "models:\n") {
		t.Errorf("PolishModelCard good: %v", err)
	}
	badResp, _ := json.Marshal(map[string]string{"markdown": "# Oops stripped YAML"})
	if _, err := PolishModelCard(context.Background(), newTestLLM(t, string(badResp)), "default", readme); err == nil {
		t.Errorf("PolishModelCard should reject output that stripped frontmatter/models YAML")
	}
}
