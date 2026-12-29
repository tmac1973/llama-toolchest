package api

// What the Radiance and managed instances share: the answer to a refused
// request, the port of a host install, and loading one model now.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/instancestore"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// writeInstanceError answers a refused request for an instance: 409 for a
// conflict, a name in use or a read-only store, 404 for an unknown
// instance, 400 otherwise. The page gets the text alone.
func writeInstanceError(w http.ResponseWriter, r *http.Request, err error) {
	var conflict *radianceConflict
	code := http.StatusBadRequest
	switch {
	case errors.As(err, &conflict), errors.Is(err, instancestore.ErrIDTaken), errors.Is(err, jsonstore.ErrReadOnly):
		code = http.StatusConflict
	case errors.Is(err, instancestore.ErrNotFound):
		code = http.StatusNotFound
	}
	answerError(w, r, code, err)
}

// instancePort sets the port of an instance on a host install, where each
// instance answers on its own port of 127.0.0.1: raw when it names one,
// else the port it has, else the lowest free port of the generation port
// range. taken are the ports of everything else. A container install's
// instances need none: their port is 0.
func (s *Server) instancePort(port *int, raw string, taken func() map[int]string) error {
	if s.inContainer() {
		*port = 0
		return nil
	}
	if _, err := s.pickPort(raw, port, taken()); err != nil {
		return conflictf("%s", capitalize(err.Error()))
	}
	return nil
}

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
