package api

import (
	"strings"
	"testing"
)

func TestEngineLabel(t *testing.T) {
	s := newTestServer(t)
	for target, want := range map[string]string{
		routerTarget:        "llama.cpp",
		"":                  "llama.cpp",
		"radiance:rad-main": "Radiance · rad-main",
		"endpoint:vllm":     "Endpoint · vllm",
		"gen:flux":          "Generation · flux",
		"fork:gone":         "Fork · gone",
		"something":         "something",
	} {
		if got := s.engineLabel(target); got != want {
			t.Errorf("engineLabel(%q) = %q, want %q", target, got, want)
		}
	}
}

// A fork instance is named by its fork, and the traffic viewer gets the
// same label with each request.
func TestEngineLabelForkAndTraffic(t *testing.T) {
	s, _ := runningFork(t)
	got := s.engineLabel(forkKey("qwen-next"))
	if !strings.HasSuffix(got, " · qwen-next") || strings.HasPrefix(got, "Fork ·") {
		t.Errorf("fork label = %q, want the fork's name and the instance", got)
	}
	x := &trafficExchange{label: s.engineLabel}
	if l := x.targetLabel(routerTarget); l != "llama.cpp" {
		t.Errorf("traffic label = %q", l)
	}
	if l := (&trafficExchange{}).targetLabel(routerTarget); l != "" {
		t.Errorf("no label function: %q, want empty", l)
	}
}
