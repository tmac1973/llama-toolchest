package api

import (
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/forks"
)

// routerTarget is llama-server's router in the places that name the
// engine a request went to: the traffic viewer and Live Performance.
const routerTarget = "router"

// engineLabel names an engine target for people: "llama.cpp" for the
// router, "<fork name> · <instance>" for a fork instance,
// "Radiance · <instance>", "Endpoint · <id>" and "Generation · <instance>".
// A target it does not know comes back as it is.
func (s *Server) engineLabel(target string) string {
	switch {
	case target == routerTarget || target == "":
		return "llama.cpp"
	case strings.HasPrefix(target, config.DefaultModelForkPrefix):
		id := strings.TrimPrefix(target, config.DefaultModelForkPrefix)
		name := "Fork"
		if s.forks != nil {
			if inst, err := s.forks.Instance(id); err == nil {
				if f, ok := forks.Find(inst.ForkID); ok {
					name = f.Name
				}
			}
		}
		return name + " · " + id
	case strings.HasPrefix(target, "radiance:"):
		return "Radiance · " + strings.TrimPrefix(target, "radiance:")
	case strings.HasPrefix(target, "endpoint:"):
		return "Endpoint · " + strings.TrimPrefix(target, "endpoint:")
	case strings.HasPrefix(target, "gen:"):
		return "Generation · " + strings.TrimPrefix(target, "gen:")
	}
	return target
}
