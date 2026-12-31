package benchmark

import "testing"

func TestParseTarget(t *testing.T) {
	cases := []struct {
		id   string
		want Target
	}{
		{"unsloth/Qwen3-8B-GGUF/Qwen3-8B-Q4_K_M.gguf", Target{Kind: TargetRouter, Model: "unsloth/Qwen3-8B-GGUF/Qwen3-8B-Q4_K_M.gguf"}},
		{"fork:avalon-1", Target{Kind: TargetFork, Instance: "avalon-1"}},
		{"radiance:main/qwen4", Target{Kind: TargetRadiance, Instance: "main", Model: "qwen4"}},
		// A model name keeps its own slashes.
		{"radiance:main/org/model", Target{Kind: TargetRadiance, Instance: "main", Model: "org/model"}},
		// Malformed prefixes are registry IDs, which then fail as unknown.
		{"fork:", Target{Kind: TargetRouter, Model: "fork:"}},
		{"fork:a/b", Target{Kind: TargetRouter, Model: "fork:a/b"}},
		{"radiance:main", Target{Kind: TargetRouter, Model: "radiance:main"}},
		{"radiance:/m", Target{Kind: TargetRouter, Model: "radiance:/m"}},
		{"radiance:main/", Target{Kind: TargetRouter, Model: "radiance:main/"}},
		{"basalt:main/qwen4", Target{Kind: TargetBasalt, Instance: "main", Model: "qwen4"}},
		{"basalt:main/org/model", Target{Kind: TargetBasalt, Instance: "main", Model: "org/model"}},
		{"basalt:main", Target{Kind: TargetRouter, Model: "basalt:main"}},
		{"basalt:/m", Target{Kind: TargetRouter, Model: "basalt:/m"}},
		{"basalt:main/", Target{Kind: TargetRouter, Model: "basalt:main/"}},
		{"strata:main/qwen4", Target{Kind: TargetStrata, Instance: "main", Model: "qwen4"}},
		{"strata:main/org/model", Target{Kind: TargetStrata, Instance: "main", Model: "org/model"}},
		{"strata:main", Target{Kind: TargetRouter, Model: "strata:main"}},
		{"strata:/m", Target{Kind: TargetRouter, Model: "strata:/m"}},
		{"strata:main/", Target{Kind: TargetRouter, Model: "strata:main/"}},
	}
	for _, c := range cases {
		got := ParseTarget(c.id)
		if got != c.want {
			t.Errorf("ParseTarget(%q) = %+v, want %+v", c.id, got, c.want)
		}
		if got.ID() != c.id {
			t.Errorf("ParseTarget(%q).ID() = %q", c.id, got.ID())
		}
	}
	if !IsInstanceID("fork:x") || !IsInstanceID("radiance:a/b") || !IsInstanceID("basalt:a/b") || !IsInstanceID("strata:a/b") || IsInstanceID("model.gguf") {
		t.Error("IsInstanceID")
	}
	if ForkTargetID("f") != "fork:f" || RadianceTargetID("r", "m") != "radiance:r/m" || BasaltTargetID("b", "m") != "basalt:b/m" || StrataTargetID("s", "m") != "strata:s/m" {
		t.Error("target ID formatting")
	}
}
