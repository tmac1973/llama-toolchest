package api

// What the Radiance and Basalt instances share: loading one model now.

import (
	"context"
	"log/slog"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/process"
)

// wholeLoadTimeout bounds a load asked for with the load action.
// GLM-5.3-Flash takes about four minutes on Radiance, and a Basalt pack of
// 34 GB took 11 s from an NVMe disk; a slow disk takes longer.
const wholeLoadTimeout = 30 * time.Minute

// loadWhole asks a running instance to load one of its models now, as a
// request for it would, and returns at once: the load goes on in the
// background. serves says whether the instance has the model; load sends
// the request, which ends when the model is loaded. The load counts as a
// request in flight, so idle stop and room-making leave the instance alone
// while it runs.
func (s *Server) loadWhole(wi wholeInst, model string, serves bool, load func(ctx context.Context) error) error {
	if !serves {
		return conflictf("%s has no model %q", wi.name(), model)
	}
	if wi.status().State != process.StateRunning {
		return conflictf("%s is not running. Start it on the Server page", wi.name())
	}
	end, notReady, _ := s.enterWhole(context.Background(), wi)
	if notReady != "" {
		end()
		return conflictf("%s", notReady)
	}
	s.endpointProber.Forget(wi.key)
	go func() {
		defer end()
		ctx, cancel := context.WithTimeout(context.Background(), wholeLoadTimeout)
		defer cancel()
		slog.Info("loading a model", "instance", wi.name(), "model", model)
		if err := load(ctx); err != nil {
			slog.Warn("could not load a model", "instance", wi.name(), "model", model, "error", err)
		}
		s.endpointProber.Forget(wi.key)
	}()
	return nil
}
