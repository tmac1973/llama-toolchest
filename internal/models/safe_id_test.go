package models

import "testing"

func TestSafeModelIDRoundTrip(t *testing.T) {
	for _, id := range []string{"unsloth/Qwen3.5-27B-GGUF", "local-model", "a/b.c_d"} {
		safe := SafeModelID(id)
		if got := ModelIDFromSafe(safe); got != id {
			t.Errorf("%q → %q → %q", id, safe, got)
		}
	}
	if got := SafeModelID("unsloth/Qwen3.5-27B-GGUF"); got != "unsloth--Qwen3.5-27B-GGUF" {
		t.Errorf("SafeModelID = %q", got)
	}
}
