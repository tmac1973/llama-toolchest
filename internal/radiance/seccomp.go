package radiance

import (
	"bytes"
	_ "embed"
	"encoding/json"
)

// seccompProfile is upstream's deploy/compose/seccomp-radiance.json at
// radiance fe12b49 (Apache-2.0): Docker's default profile plus the calls
// Radiance needs beyond it (io_uring for the n-gram table, and the NUMA
// calls mbind and set_mempolicy that ROCm makes for host memory).
//
//go:embed seccomp-radiance.json
var seccompProfile []byte

// seccompOpt is the SecurityOpt entry that applies the profile: the
// engine takes the profile's JSON text, not a file path.
var seccompOpt = func() string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, seccompProfile); err != nil {
		panic("radiance: bad embedded seccomp profile: " + err.Error())
	}
	return "seccomp=" + buf.String()
}()
