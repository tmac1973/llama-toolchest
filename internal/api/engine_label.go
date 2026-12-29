package api

import (
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/enginekey"
)

// routerTarget is llama-server's router in the places that name the
// engine a request went to: the traffic viewer and Live Performance.
const routerTarget = "router"

// engineLabel names an engine target for people: "llama.cpp" for the
// router, "<fork name> · <instance>" for a fork instance,
// "Radiance · <instance>", "Basalt · <instance>", "Endpoint · <id>" and
// "Generation · <instance>". A target it does not know comes back as it is.
func (s *Server) engineLabel(target string) string {
	if target == routerTarget || target == "" {
		return "llama.cpp"
	}
	if id, ok := strings.CutPrefix(target, enginekey.Fork); ok {
		name := "Fork"
		if _, f, ok := s.instanceFork(id); ok {
			name = f.Name
		}
		return name + " · " + id
	}
	if info, id, ok := managedInfoOf(target); ok {
		return info.Name + " · " + id
	}
	for _, k := range []struct{ prefix, label string }{
		{enginekey.Radiance, "Radiance"},
		{enginekey.Endpoint, "Endpoint"}, {enginekey.Gen, "Generation"},
	} {
		if id, ok := strings.CutPrefix(target, k.prefix); ok {
			return k.label + " · " + id
		}
	}
	return target
}
