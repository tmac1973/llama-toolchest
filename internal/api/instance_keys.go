package api

import "github.com/tmac1973/llama-toolchest/internal/enginekey"

// Engine instances share some ID spaces with registry models: GPU map
// entries, traffic viewer targets, endpoint probe IDs and model-name
// owners. A kind prefix (package enginekey) keeps their IDs apart.

// forkKey is a fork instance's ID in those places, and also in a
// default-model pin: "fork:<id>".
func forkKey(id string) string { return enginekey.Fork + id }

// radianceKey is a Radiance instance's ID in those places: "radiance:<id>".
func radianceKey(id string) string { return enginekey.Radiance + id }

// basaltKey is a Basalt instance's ID in those places: "basalt:<id>".
func basaltKey(id string) string { return enginekey.Basalt + id }

// endpointKey is an external endpoint's ID in those places: "endpoint:<id>".
func endpointKey(id string) string { return enginekey.Endpoint + id }

// genTarget is a generation instance's ID in those places: "gen:<id>".
func genTarget(id string) string { return enginekey.Gen + id }

// radianceOff is the answer to a Radiance request while Radiance is off.
const radianceOff = "Radiance is switched off; switch it on in Settings"

// basaltOff is the answer to a Basalt request while Basalt is off.
const basaltOff = "Basalt is switched off; switch it on in Settings"

// Kinds of upstream (an endpoint, a Radiance or a Basalt instance) a
// model name can go to past the router: upstream.Kind and
// endpointModel.Kind.
const (
	upstreamEndpoint = "endpoint"
	upstreamRadiance = "radiance"
	upstreamBasalt   = "basalt"
)
