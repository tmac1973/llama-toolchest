// Package enginekey names an instance of an engine where several kinds
// of IDs share one space: GPU map entries, traffic viewer and Live
// Performance targets, default-model pins, benchmark job model IDs and
// model-name owners. The key is a kind prefix and the instance ID, such as
// "fork:qwen-next". A registry model ID never starts with one of the
// prefixes: registry IDs are repository paths or file names.
package enginekey

const (
	// Fork is a fork instance (Avalon, llamAmpere).
	Fork = "fork:"
	// Radiance is a Radiance instance.
	Radiance = "radiance:"
	// Basalt is a Basalt instance.
	Basalt = "basalt:"
	// Strata is a Strata instance.
	Strata = "strata:"
	// Endpoint is an external endpoint.
	Endpoint = "endpoint:"
	// Gen is a generation instance (sd.cpp, acestep.cpp).
	Gen = "gen:"
)
