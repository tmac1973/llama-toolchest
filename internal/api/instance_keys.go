package api

import "github.com/tmac1973/llama-toolchest/internal/config"

// Fork and Radiance instances share some ID spaces with registry models
// and endpoints: GPU map entries, traffic viewer targets, endpoint probe
// IDs and model-name owners. A kind prefix keeps their IDs apart.

// forkKey is a fork instance's ID in those places, and also in a
// default-model pin: "fork:<id>".
func forkKey(id string) string { return config.DefaultModelForkPrefix + id }

// radianceKey is a Radiance instance's ID in those places: "radiance:<id>".
func radianceKey(id string) string { return "radiance:" + id }
