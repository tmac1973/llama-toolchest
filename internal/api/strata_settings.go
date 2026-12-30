package api

import (
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// Strata (#1046) is an inference server for NVIDIA RTX 20 to 50 and AMD
// RX 7000 and RX 9000 GPUs. Toolchest runs it in containers without internet
// access, each on one GPU, while the Strata switch is on.

// strataEngineNeeded says that no engine socket answered at startup.
const strataEngineNeeded = "Strata" + engineNeeded

// strataSupported returns nil when this host can run Strata, else the
// reason.
func (s *Server) strataSupported() error { return strata.Supported(s.gpuReadings()) }

// strataOn reports whether Strata is switched on in Settings and this host
// can run it.
func (s *Server) strataOn() bool {
	s.cfgMu.Lock()
	on := s.cfg != nil && s.cfg.StrataEnabled
	s.cfgMu.Unlock()
	return on && s.strataSupported() == nil
}

// strataCard is the Strata card on the Settings page.
type strataCard struct {
	managedCard
	// Untested is true when the image for the GPUs of this host was never
	// tested with toolchest.
	Untested bool
}

// strataCardInfo is the Settings card for the switch's saved state.
func (s *Server) strataCardInfo(enabled bool) strataCard {
	noGPU := ""
	err := s.strataSupported()
	if err != nil {
		noGPU = err.Error() + " You can turn it off."
	}
	return strataCard{
		managedCard: s.managedCardFor(enabled, err == nil, noGPU, strataEngineNeeded),
		Untested:    strataUntested(s.gpuReadings()),
	}
}

// strataUntested reports whether the only GPUs that can run Strata are of
// the RX 7000 series.
func strataUntested(gpus []monitor.GPUInfo) bool {
	found := false
	for _, gpu := range gpus {
		switch flavor, err := strata.FlavorFor(gpu); {
		case err != nil:
		case flavor == strata.FlavorRDNA3:
			found = true
		default:
			return false
		}
	}
	return found
}
